package solarman

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	startMarker = 0xA5
	endMarker   = 0x15
	headerSize  = 11
	maxPayload  = 1024

	controlRequest = 0x4510
	controlReply   = 0x1510
)

// frame is one Solarman V5 frame. Its integers are little endian.
type frame struct {
	control  uint16
	sequence uint16
	serial   uint32
	payload  []byte
}

func (f frame) encode() []byte {
	b := make([]byte, 0, headerSize+len(f.payload)+2)
	b = append(b, startMarker)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(f.payload))) //nolint:gosec // payloads are far below 64 KiB
	b = binary.LittleEndian.AppendUint16(b, f.control)
	b = binary.LittleEndian.AppendUint16(b, f.sequence)
	b = binary.LittleEndian.AppendUint32(b, f.serial)
	b = append(b, f.payload...)
	return append(b, checksum(b[1:]), endMarker)
}

func readFrame(r io.Reader) (frame, error) {
	header := make([]byte, headerSize)
	if _, err := io.ReadFull(r, header); err != nil {
		return frame{}, err
	}
	if header[0] != startMarker {
		return frame{}, errors.New("data does not start with a V5 frame")
	}
	size := int(binary.LittleEndian.Uint16(header[1:]))
	if size > maxPayload {
		return frame{}, fmt.Errorf("V5 frame declares %d payload bytes, the limit is %d", size, maxPayload)
	}
	body := make([]byte, size+2)
	if _, err := io.ReadFull(r, body); err != nil {
		return frame{}, err
	}
	payload := body[:size]
	if body[size] != checksum(header[1:])+checksum(payload) {
		return frame{}, errors.New("V5 frame checksum mismatch")
	}
	if body[size+1] != endMarker {
		return frame{}, errors.New("V5 frame has no end marker")
	}
	return frame{
		control:  binary.LittleEndian.Uint16(header[3:]),
		sequence: binary.LittleEndian.Uint16(header[5:]),
		serial:   binary.LittleEndian.Uint32(header[7:]),
		payload:  payload,
	}, nil
}

func checksum(b []byte) byte {
	var sum byte
	for _, v := range b {
		sum += v
	}
	return sum
}

// appendCRC appends the Modbus RTU CRC16, low byte first.
func appendCRC(b []byte) []byte {
	crc := uint16(0xFFFF)
	for _, v := range b {
		crc ^= uint16(v)
		for range 8 {
			carry := crc & 1
			crc >>= 1
			if carry != 0 {
				crc ^= 0xA001
			}
		}
	}
	return binary.LittleEndian.AppendUint16(b, crc)
}
