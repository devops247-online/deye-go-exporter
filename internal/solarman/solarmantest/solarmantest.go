// Package solarmantest is a fake Solarman V5 logger. It has its own framing code, so
// that a mistake in the client cannot hide behind the same mistake here.
package solarmantest

import (
	"encoding/binary"
	"errors"
	"io"

	"github.com/devops247-online/deye-go-exporter/internal/transporttest"
)

// FakeLogger frames replies the way a logger does: it echoes the low byte of the
// request sequence and puts its own counter in the high byte. New is left to the caller.
func FakeLogger(serial uint32) transporttest.Transport {
	return transporttest.Transport{
		ReadRequest: func(r io.Reader) (uint16, []byte, error) {
			head := make([]byte, 11)
			if _, err := io.ReadFull(r, head); err != nil {
				return 0, nil, err
			}
			body := make([]byte, int(binary.LittleEndian.Uint16(head[1:]))+2)
			if _, err := io.ReadFull(r, body); err != nil {
				return 0, nil, err
			}
			payload := body[:len(body)-2]
			switch {
			case head[0] != 0xA5 || body[len(body)-1] != 0x15:
				return 0, nil, errors.New("bad frame markers")
			case binary.LittleEndian.Uint16(head[3:]) != 0x4510:
				return 0, nil, errors.New("not a request frame")
			case binary.LittleEndian.Uint32(head[7:]) != serial:
				return 0, nil, errors.New("wrong logger serial")
			case body[len(body)-2] != sum(head[1:], payload):
				return 0, nil, errors.New("bad checksum")
			case len(payload) != 23 || payload[0] != 2:
				return 0, nil, errors.New("bad request payload")
			}
			rtu := payload[15:]
			if crc(rtu[:6]) != binary.LittleEndian.Uint16(rtu[6:]) {
				return 0, nil, errors.New("bad CRC")
			}
			return binary.LittleEndian.Uint16(head[5:]), rtu[1:6], nil
		},
		FrameReply: func(sequence uint16, pdu []byte) []byte {
			rtu := append([]byte{1}, pdu...)
			return Reply(serial, sequence, binary.LittleEndian.AppendUint16(rtu, crc(rtu)))
		},
	}
}

// Reply builds a reply frame around an RTU frame, which may be deliberately wrong.
func Reply(serial uint32, sequence uint16, rtu []byte) []byte {
	return Frame(0x1510, 0x5A00|sequence&0xFF, serial, append(make([]byte, 14), rtu...))
}

// Frame builds any V5 frame.
func Frame(control, sequence uint16, serial uint32, payload []byte) []byte {
	b := []byte{0xA5}
	b = binary.LittleEndian.AppendUint16(b, uint16(len(payload))) //nolint:gosec // test payloads are small
	b = binary.LittleEndian.AppendUint16(b, control)
	b = binary.LittleEndian.AppendUint16(b, sequence)
	b = binary.LittleEndian.AppendUint32(b, serial)
	b = append(b, payload...)
	return append(b, sum(b[1:]), 0x15)
}

func sum(parts ...[]byte) byte {
	total := 0
	for _, part := range parts {
		for _, v := range part {
			total += int(v)
		}
	}
	return byte(total & 0xFF)
}

func crc(data []byte) uint16 {
	value := uint16(0xFFFF)
	for _, v := range data {
		value ^= uint16(v)
		for range 8 {
			if value&1 == 1 {
				value = value>>1 ^ 0xA001
			} else {
				value >>= 1
			}
		}
	}
	return value
}
