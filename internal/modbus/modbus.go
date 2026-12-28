// Package modbus encodes and decodes the one Modbus operation this exporter
// uses: read holding registers (function 0x03). It knows nothing about framing,
// so every transport shares it. Other functions are left out on purpose: no
// transport built on this package can change an inverter setting.
package modbus

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// MaxRegisters is the most registers one request may ask for.
	MaxRegisters = 125

	readHolding   = 0x03
	exceptionFlag = 0x80
)

// ExceptionError is an error reply from the device: the request arrived and was refused.
type ExceptionError struct{ Code byte }

func (e *ExceptionError) Error() string {
	return fmt.Sprintf("modbus exception %d: %s", e.Code, exceptionName(e.Code))
}

func exceptionName(code byte) string {
	switch code {
	case 1:
		return "illegal function"
	case 2:
		return "illegal data address"
	case 3:
		return "illegal data value"
	case 4:
		return "device failure"
	case 5:
		return "acknowledge"
	case 6:
		return "device busy"
	case 10:
		return "gateway path unavailable"
	case 11:
		return "gateway target did not respond"
	default:
		return "unknown code"
	}
}

// ReadRequest builds the PDU that reads count registers from start.
func ReadRequest(start, count uint16) ([]byte, error) {
	if count == 0 || count > MaxRegisters {
		return nil, fmt.Errorf("cannot read %d registers at once, the limit is %d", count, MaxRegisters)
	}
	if int(start)+int(count) > 1<<16 {
		return nil, fmt.Errorf("registers %d+%d are past the end of the address space", start, count)
	}
	pdu := []byte{readHolding}
	pdu = binary.BigEndian.AppendUint16(pdu, start)
	return binary.BigEndian.AppendUint16(pdu, count), nil
}

// ParseReadReply returns the register values in a reply to a request for count registers.
func ParseReadReply(pdu []byte, count uint16) ([]uint16, error) {
	if len(pdu) < 2 {
		return nil, errors.New("modbus reply is too short")
	}
	switch pdu[0] {
	case readHolding:
	case readHolding | exceptionFlag:
		return nil, &ExceptionError{Code: pdu[1]}
	default:
		return nil, fmt.Errorf("modbus reply has function 0x%02X, want 0x%02X", pdu[0], readHolding)
	}
	data := pdu[2:]
	if int(pdu[1]) != 2*int(count) || len(data) != 2*int(count) {
		return nil, fmt.Errorf("modbus reply declares %d and carries %d data bytes, want %d", pdu[1], len(data), 2*int(count))
	}
	values := make([]uint16, count)
	for i := range values {
		values[i] = binary.BigEndian.Uint16(data[2*i:])
	}
	return values, nil
}
