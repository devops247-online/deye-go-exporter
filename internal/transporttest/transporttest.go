// Package transporttest holds the behaviour every register transport must show,
// and the fake device it is checked against. A new transport supplies its framing
// and runs the same suite.
package transporttest

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devops247-online/deye-go-exporter/internal/modbus"
)

// Reader is the transport under test.
type Reader interface {
	ReadHolding(ctx context.Context, start, count uint16) ([]uint16, error)
	Close() error
}

// Transport describes one framing to the suite.
type Transport struct {
	New func(addr string, timeout time.Duration) Reader
	// ReadRequest reads one request frame as the device would.
	ReadRequest func(r io.Reader) (sequence uint16, pdu []byte, err error)
	// FrameReply wraps a reply PDU as the device would.
	FrameReply func(sequence uint16, pdu []byte) []byte
}

// Reply is what the fake device does with one request.
type Reply struct {
	Before      []byte // raw bytes sent ahead of the reply
	PDU         []byte // framed and sent; nil sends nothing
	Raw         []byte // sent as is, instead of PDU
	Fragment    bool   // send one byte per write
	LateReply   []byte // PDU framed as the answer to the previous request, sent first
	Hangup      bool   // close the connection instead of answering
	HangupAfter bool   // answer, then close the connection
}

// Handler answers a request for count registers from start.
type Handler func(sequence, start, count uint16) Reply

// Registers answers from a register map; registers it lacks read as 0.
func Registers(values map[uint16]uint16) Handler {
	return func(_, start, count uint16) Reply {
		return Reply{PDU: DataPDU(start, count, values)}
	}
}

// DataPDU builds a successful read reply.
func DataPDU(start, count uint16, values map[uint16]uint16) []byte {
	pdu := []byte{0x03, byte(2 * count)} //nolint:gosec // at most 125 registers
	for i := range count {
		pdu = binary.BigEndian.AppendUint16(pdu, values[start+i])
	}
	return pdu
}

// Server is a fake device listening on loopback.
type Server struct {
	Addr string

	listener net.Listener
	mu       sync.Mutex
	conns    []net.Conn
	accepted atomic.Int32
	wg       sync.WaitGroup
}

// Accepted returns the number of connections made so far.
func (s *Server) Accepted() int { return int(s.accepted.Load()) }

// Stop closes the listener and every connection.
func (s *Server) Stop() {
	_ = s.listener.Close()
	s.mu.Lock()
	for _, conn := range s.conns {
		_ = conn.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// Start runs a fake device on addr, or on a free port when addr is empty. Any
// request other than "read holding registers" fails the test.
func Start(t *testing.T, transport Transport, addr string, handler Handler) *Server {
	t.Helper()
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Addr: listener.Addr().String(), listener: listener}
	s.wg.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			s.accepted.Add(1)
			s.mu.Lock()
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
			s.wg.Go(func() { serve(t, conn, transport, handler) })
		}
	})
	t.Cleanup(s.Stop)
	return s
}

func serve(t *testing.T, conn net.Conn, transport Transport, handler Handler) {
	defer func() { _ = conn.Close() }()
	for {
		sequence, pdu, err := transport.ReadRequest(conn)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.ErrUnexpectedEOF) {
				var netErr net.Error
				if !errors.As(err, &netErr) {
					t.Errorf("fake device received a bad request: %v", err)
				}
			}
			return
		}
		if len(pdu) != 5 || pdu[0] != 0x03 {
			t.Errorf("fake device received PDU % X: only function 0x03 may ever be sent", pdu)
			return
		}
		reply := handler(sequence, binary.BigEndian.Uint16(pdu[1:]), binary.BigEndian.Uint16(pdu[3:]))
		if reply.Hangup {
			return
		}
		out := slices.Clone(reply.Before)
		if reply.LateReply != nil {
			out = append(out, transport.FrameReply(sequence-1, reply.LateReply)...)
		}
		switch {
		case reply.Raw != nil:
			out = append(out, reply.Raw...)
		case reply.PDU != nil:
			out = append(out, transport.FrameReply(sequence, reply.PDU)...)
		}
		step := len(out)
		if reply.Fragment {
			step = 1
		}
		for chunk := range slices.Chunk(out, max(step, 1)) {
			if _, err := conn.Write(chunk); err != nil {
				return
			}
			if reply.Fragment {
				time.Sleep(100 * time.Microsecond)
			}
		}
		if reply.HangupAfter {
			return
		}
	}
}

// Run checks the behaviour shared by all transports.
func Run(t *testing.T, transport Transport) {
	const timeout = 5 * time.Second
	values := map[uint16]uint16{100: 7, 101: 65535}
	want := []uint16{7, 65535}

	read := func(t *testing.T, r Reader) {
		t.Helper()
		got, err := r.ReadHolding(t.Context(), 100, 2)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	open := func(t *testing.T, timeout time.Duration, handler Handler) (Reader, *Server) {
		t.Helper()
		server := Start(t, transport, "", handler)
		r := transport.New(server.Addr, timeout)
		t.Cleanup(func() { _ = r.Close() })
		return r, server
	}

	t.Run("reads over one connection", func(t *testing.T) {
		r, server := open(t, timeout, Registers(values))
		for range 3 {
			read(t, r)
		}
		if n := server.Accepted(); n != 1 {
			t.Errorf("%d connections for 3 reads, want 1", n)
		}
	})

	t.Run("fragmented reply", func(t *testing.T) {
		r, _ := open(t, timeout, func(_, start, count uint16) Reply {
			return Reply{PDU: DataPDU(start, count, values), Fragment: true}
		})
		read(t, r)
	})

	t.Run("late reply is not taken as the answer", func(t *testing.T) {
		stale := DataPDU(100, 2, map[uint16]uint16{100: 1, 101: 1})
		r, _ := open(t, timeout, func(_, start, count uint16) Reply {
			return Reply{LateReply: stale, PDU: DataPDU(start, count, values)}
		})
		got, err := r.ReadHolding(t.Context(), 100, 2)
		if err == nil && !slices.Equal(got, want) {
			t.Fatalf("got stale values %v", got)
		}
	})

	t.Run("exception keeps the connection", func(t *testing.T) {
		r, server := open(t, timeout, func(_, start, count uint16) Reply {
			if start == 0 {
				return Reply{PDU: []byte{0x83, 0x02}}
			}
			return Reply{PDU: DataPDU(start, count, values)}
		})
		_, err := r.ReadHolding(t.Context(), 0, 1)
		var exception *modbus.ExceptionError
		if !errors.As(err, &exception) || exception.Code != 2 {
			t.Fatalf("got %v, want modbus exception 2", err)
		}
		read(t, r)
		if n := server.Accepted(); n != 1 {
			t.Errorf("%d connections, want 1", n)
		}
	})

	t.Run("recovers after", func(t *testing.T) {
		for name, bad := range map[string]Reply{
			"a malformed reply": {PDU: []byte{0x03, 0x02, 0, 1}},
			"a hangup":          {Hangup: true},
		} {
			t.Run(name, func(t *testing.T) {
				var calls atomic.Int32
				r, server := open(t, timeout, func(_, start, count uint16) Reply {
					if calls.Add(1) == 1 {
						return bad
					}
					return Reply{PDU: DataPDU(start, count, values)}
				})
				if got, err := r.ReadHolding(t.Context(), 100, 2); err == nil {
					t.Fatalf("got %v, want an error", got)
				}
				read(t, r)
				if n := server.Accepted(); n != 2 {
					t.Errorf("%d connections, want a new one after the error", n)
				}
			})
		}
	})

	t.Run("reopens a connection the device closed while idle", func(t *testing.T) {
		r, server := open(t, timeout, func(_, start, count uint16) Reply {
			return Reply{PDU: DataPDU(start, count, values), HangupAfter: true}
		})
		for range 3 {
			read(t, r)
			time.Sleep(20 * time.Millisecond) // lets the close arrive
		}
		if n := server.Accepted(); n != 3 {
			t.Errorf("%d connections for 3 reads, want 3", n)
		}
	})

	t.Run("silent device times out", func(t *testing.T) {
		r, _ := open(t, 50*time.Millisecond, func(_, _, _ uint16) Reply { return Reply{} })
		start := time.Now()
		if _, err := r.ReadHolding(t.Context(), 100, 2); err == nil {
			t.Fatal("want a timeout error")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("gave up after %v, want about 50ms", elapsed)
		}
	})

	t.Run("cancellation interrupts a read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var cancelled atomic.Int64
		r, _ := open(t, time.Minute, func(_, _, _ uint16) Reply {
			cancelled.Store(time.Now().UnixNano())
			cancel()
			return Reply{}
		})
		_, err := r.ReadHolding(ctx, 100, 2)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		if delay := time.Since(time.Unix(0, cancelled.Load())); delay > 100*time.Millisecond {
			t.Errorf("returned %v after cancellation, want at most 100ms", delay)
		}
	})

	t.Run("nothing listening", func(t *testing.T) {
		r, server := open(t, timeout, Registers(values))
		server.Stop()
		if _, err := r.ReadHolding(t.Context(), 100, 2); err == nil {
			t.Fatal("want a connection error")
		}
	})
}
