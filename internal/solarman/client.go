// Package solarman reads inverter registers through a Solarman V5 data logger.
// The logger wraps Modbus RTU frames in its own TCP framing, usually on port 8899.
package solarman

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"syscall"
	"time"

	"github.com/devops247-online/deye-go-exporter/internal/modbus"
)

const (
	requestHeaderSize = 15 // frame type 2, then sensor type and three timestamps, all zero
	replyHeaderSize   = 14
)

// Config describes how to reach one inverter.
type Config struct {
	Addr    string
	Serial  uint32 // of the logger, not of the inverter
	Unit    byte
	Timeout time.Duration // for connecting, and for each request
}

// Client is a connection to one logger. It dials on first use and again after an
// error. It is not safe for concurrent use.
type Client struct {
	cfg      Config
	conn     net.Conn
	sequence uint16
}

// New returns a client; it does not connect yet.
func New(cfg Config) *Client { return &Client{cfg: cfg} }

// Close drops the connection. The client can still be used and will reconnect.
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	err := c.conn.Close()
	c.conn = nil
	return err
}

// ReadHolding returns count holding registers from start.
func (c *Client) ReadHolding(ctx context.Context, start, count uint16) ([]uint16, error) {
	pdu, err := modbus.ReadRequest(start, count)
	if err != nil {
		return nil, err
	}
	reused := c.conn != nil
	values, err := c.exchange(ctx, pdu, count)
	if reused && closedByPeer(err) && ctx.Err() == nil {
		// The logger drops idle connections; that says nothing about the inverter.
		_ = c.Close()
		values, err = c.exchange(ctx, pdu, count)
	}
	if err == nil {
		return values, nil
	}
	// An exception is a complete, valid answer. After anything else the stream may
	// still hold a late reply, so it cannot be trusted any more.
	var exception *modbus.ExceptionError
	if !errors.As(err, &exception) {
		_ = c.Close()
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return nil, fmt.Errorf("read registers %d+%d: %w", start, count, err)
}

func closedByPeer(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

func (c *Client) exchange(ctx context.Context, pdu []byte, count uint16) ([]uint16, error) {
	if c.conn == nil {
		dialer := net.Dialer{Timeout: c.cfg.Timeout}
		conn, err := dialer.DialContext(ctx, "tcp", c.cfg.Addr)
		if err != nil {
			return nil, err
		}
		c.conn = conn
	}
	conn := c.conn
	if err := conn.SetDeadline(time.Now().Add(c.cfg.Timeout)); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	c.sequence++
	payload := make([]byte, requestHeaderSize)
	payload[0] = 2
	payload = append(payload, appendCRC(append([]byte{c.cfg.Unit}, pdu...))...)
	request := frame{control: controlRequest, sequence: c.sequence, serial: c.cfg.Serial, payload: payload}
	if _, err := conn.Write(request.encode()); err != nil {
		return nil, err
	}
	reply, err := c.awaitReply(conn)
	if err != nil {
		return nil, err
	}
	answer, err := c.unwrap(reply)
	if err != nil {
		return nil, err
	}
	return modbus.ParseReadReply(answer, count)
}

// awaitReply skips heartbeats and late replies until the answer to the current
// request arrives. The logger echoes only the low byte of the sequence number.
func (c *Client) awaitReply(r io.Reader) (frame, error) {
	for {
		f, err := readFrame(r)
		if err != nil {
			return frame{}, err
		}
		if f.control == controlReply && (f.sequence^c.sequence)&0xFF == 0 {
			return f, nil
		}
	}
}

// unwrap returns the Modbus PDU carried by a reply.
func (c *Client) unwrap(f frame) ([]byte, error) {
	if f.serial != c.cfg.Serial {
		return nil, errors.New("the logger has another serial number than the configured one")
	}
	if len(f.payload) < replyHeaderSize+5 {
		return nil, fmt.Errorf("no answer from the inverter: the logger returned status % X without Modbus data", f.payload)
	}
	rtu := f.payload[replyHeaderSize:]
	size := 5 // unit, function, exception code, CRC
	if rtu[1]&0x80 == 0 {
		size += int(rtu[2]) // unit, function, byte count, data, CRC
	}
	if len(rtu) < size {
		return nil, fmt.Errorf("RTU frame has %d bytes, want %d", len(rtu), size)
	}
	rtu = rtu[:size] // some loggers append bytes after the frame
	body := rtu[:size-2]
	if !bytes.Equal(appendCRC(slices.Clone(body)), rtu) {
		return nil, errors.New("RTU frame CRC mismatch")
	}
	if body[0] != c.cfg.Unit {
		return nil, fmt.Errorf("reply from unit %d, want %d", body[0], c.cfg.Unit)
	}
	return body[1:], nil
}
