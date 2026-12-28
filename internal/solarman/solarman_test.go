package solarman

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devops247-online/deye-go-exporter/internal/transporttest"
)

const testSerial = 1234567890

// fakeLogger frames replies the way a logger does: it echoes the low byte of the
// request sequence and puts its own counter in the high byte.
var fakeLogger = transporttest.Transport{
	New: func(addr string, timeout time.Duration) transporttest.Reader {
		return New(Config{Addr: addr, Serial: testSerial, Unit: 1, Timeout: timeout})
	},
	ReadRequest: func(r io.Reader) (uint16, []byte, error) {
		f, err := readFrame(r)
		if err != nil {
			return 0, nil, err
		}
		rtu := f.payload[15:]
		return f.sequence, rtu[1 : len(rtu)-2], nil
	},
	FrameReply: func(sequence uint16, pdu []byte) []byte {
		return replyFrame(sequence, appendCRC(append([]byte{1}, pdu...)))
	},
}

func replyFrame(sequence uint16, rtu []byte) []byte {
	payload := append(make([]byte, 14), rtu...)
	return frame{control: 0x1510, sequence: 0x5A00 | sequence&0xFF, serial: testSerial, payload: payload}.encode()
}

func TestTransport(t *testing.T) { transporttest.Run(t, fakeLogger) }

func TestCRC(t *testing.T) {
	got := appendCRC([]byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x01})
	if want := []byte{0x84, 0x0A}; !bytes.Equal(got[6:], want) {
		t.Errorf("CRC = % X, want % X", got[6:], want)
	}
}

func TestFrameEncode(t *testing.T) {
	got := frame{control: 0x4510, sequence: 0x0102, serial: 0x0A0B0C0D, payload: []byte{0xFF, 0x01}}.encode()
	// Checksum: 02+00+10+45+02+01+0D+0C+0B+0A+FF+01 = 0x188.
	want := []byte{0xA5, 0x02, 0x00, 0x10, 0x45, 0x02, 0x01, 0x0D, 0x0C, 0x0B, 0x0A, 0xFF, 0x01, 0x88, 0x15}
	if !bytes.Equal(got, want) {
		t.Errorf("got  % X\nwant % X", got, want)
	}
}

func TestFrameRoundTrip(t *testing.T) {
	want := frame{control: 0x1510, sequence: 7, serial: testSerial, payload: []byte{1, 2, 3}}
	got, err := readFrame(bytes.NewReader(want.encode()))
	if err != nil {
		t.Fatal(err)
	}
	if got.control != want.control || got.sequence != want.sequence || got.serial != want.serial || !bytes.Equal(got.payload, want.payload) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestFrameRejects(t *testing.T) {
	valid := frame{control: 0x1510, serial: testSerial, payload: []byte{1, 2, 3}}.encode()
	for name, change := range map[string]func([]byte){
		"start marker": func(b []byte) { b[0] = 0 },
		"checksum":     func(b []byte) { b[len(b)-2]++ },
		"payload byte": func(b []byte) { b[11]++ },
		"end marker":   func(b []byte) { b[len(b)-1] = 0 },
		"huge length":  func(b []byte) { binary.LittleEndian.PutUint16(b[1:], 1025) },
	} {
		b := slices.Clone(valid)
		change(b)
		// Padding keeps a wrong length from failing merely because the data ran out.
		if _, err := readFrame(bytes.NewReader(append(b, make([]byte, 2048)...))); err == nil {
			t.Errorf("%s: accepted, want an error", name)
		}
	}
}

func readOne(t *testing.T, handler transporttest.Handler) ([]uint16, error) {
	t.Helper()
	server := transporttest.Start(t, fakeLogger, "", handler)
	client := fakeLogger.New(server.Addr, 200*time.Millisecond)
	defer func() { _ = client.Close() }()
	return client.ReadHolding(t.Context(), 10, 1)
}

var one = map[uint16]uint16{10: 42}

func TestSkipsUnrelatedFrames(t *testing.T) {
	noise := frame{control: 0x4710, serial: testSerial, payload: []byte{0}}.encode()
	got, err := readOne(t, func(sequence, start, count uint16) transporttest.Reply {
		stale := replyFrame(sequence+9, appendCRC([]byte{1, 3, 2, 0, 1}))
		return transporttest.Reply{Before: append(slices.Clone(noise), stale...), PDU: transporttest.DataPDU(start, count, one)}
	})
	if err != nil || !slices.Equal(got, []uint16{42}) {
		t.Errorf("got %v, %v, want [42]", got, err)
	}
}

func TestReplyWithoutModbusPayload(t *testing.T) {
	for _, size := range []int{0, 14, 16} {
		_, err := readOne(t, func(sequence, _, _ uint16) transporttest.Reply {
			return transporttest.Reply{Raw: frame{
				control: 0x1510, sequence: sequence, serial: testSerial, payload: make([]byte, size),
			}.encode()}
		})
		if err == nil || !strings.Contains(err.Error(), "no answer from the inverter") {
			t.Errorf("payload of %d bytes: got %v, want a clear error", size, err)
		}
	}
}

func TestRejectsBadRTU(t *testing.T) {
	good := appendCRC([]byte{1, 3, 2, 0, 42})
	badCRC := slices.Clone(good)
	badCRC[len(badCRC)-1]++
	for name, rtu := range map[string][]byte{
		"CRC":        badCRC,
		"other unit": appendCRC([]byte{2, 3, 2, 0, 42}),
	} {
		_, err := readOne(t, func(sequence, _, _ uint16) transporttest.Reply {
			return transporttest.Reply{Raw: replyFrame(sequence, rtu)}
		})
		if err == nil {
			t.Errorf("%s: accepted, want an error", name)
		}
	}
}

// Some Deye loggers append a second CRC after the RTU frame.
func TestToleratesTrailingBytes(t *testing.T) {
	got, err := readOne(t, func(sequence, _, _ uint16) transporttest.Reply {
		return transporttest.Reply{Raw: replyFrame(sequence, append(appendCRC([]byte{1, 3, 2, 0, 42}), 0, 0))}
	})
	if err != nil || !slices.Equal(got, []uint16{42}) {
		t.Errorf("got %v, %v, want [42]", got, err)
	}
}

func TestWrongSerialIsReportedWithoutLeakingIt(t *testing.T) {
	_, err := readOne(t, func(sequence, _, _ uint16) transporttest.Reply {
		return transporttest.Reply{Raw: frame{
			control: 0x1510, sequence: sequence, serial: 987654321, payload: make([]byte, 21),
		}.encode()}
	})
	if err == nil || !strings.Contains(err.Error(), "serial") {
		t.Fatalf("got %v, want an error about the serial", err)
	}
	for _, secret := range []string{"1234567890", "987654321"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q contains a serial number", err)
		}
	}
}
