package modbus

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

func TestReadRequest(t *testing.T) {
	got, err := ReadRequest(150, 42)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{0x03, 0x00, 0x96, 0x00, 0x2A}; !bytes.Equal(got, want) {
		t.Errorf("ReadRequest(150, 42) = % X, want % X", got, want)
	}
	if _, err := ReadRequest(65535, 1); err != nil {
		t.Errorf("the last register must be readable: %v", err)
	}
}

func TestReadRequestRejectsBadRange(t *testing.T) {
	for _, tc := range []struct{ start, count uint16 }{
		{0, 0},
		{0, MaxRegisters + 1},
		{65535, 2},
	} {
		if _, err := ReadRequest(tc.start, tc.count); err == nil {
			t.Errorf("ReadRequest(%d, %d) succeeded, want an error", tc.start, tc.count)
		}
	}
}

func TestParseReadReply(t *testing.T) {
	got, err := ParseReadReply([]byte{0x03, 0x04, 0x00, 0x01, 0xFF, 0xFE}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint16{1, 65534}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestParseReadReplyRejects(t *testing.T) {
	for name, pdu := range map[string][]byte{
		"empty":                {},
		"function only":        {0x03},
		"other function":       {0x04, 0x04, 0, 1, 0, 2},
		"byte count too small": {0x03, 0x02, 0, 1},
		"truncated data":       {0x03, 0x04, 0, 1, 0},
		"trailing data":        {0x03, 0x04, 0, 1, 0, 2, 0},
		"exception, no code":   {0x83},
	} {
		if got, err := ParseReadReply(pdu, 2); err == nil {
			t.Errorf("%s: got %v, want an error", name, got)
		}
	}
}

func TestParseReadReplyException(t *testing.T) {
	_, err := ParseReadReply([]byte{0x83, 0x02}, 2)
	var exception *ExceptionError
	if !errors.As(err, &exception) {
		t.Fatalf("got %v, want an ExceptionError", err)
	}
	if exception.Code != 2 {
		t.Errorf("code = %d, want 2", exception.Code)
	}
	if want := "modbus exception 2: illegal data address"; err.Error() != want {
		t.Errorf("message = %q, want %q", err, want)
	}
}
