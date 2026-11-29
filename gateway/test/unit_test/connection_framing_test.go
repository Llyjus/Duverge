package unittest

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"gateway/internal/service/tcp/connection"
)

type memoryConn struct {
	reader      *bytes.Reader
	writes      bytes.Buffer
	writeLimit  int
	writeErr    error
	writeZero   bool
	closeCount  int
	closeErr    error
	deadlineErr error
}

func newMemoryConn(input []byte) *memoryConn {
	return &memoryConn{reader: bytes.NewReader(input)}
}

func (c *memoryConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

func (c *memoryConn) Write(p []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	if c.writeZero {
		return 0, nil
	}
	if c.writeLimit > 0 && len(p) > c.writeLimit {
		p = p[:c.writeLimit]
	}
	return c.writes.Write(p)
}

func (c *memoryConn) Close() error {
	c.closeCount++
	return c.closeErr
}
func (*memoryConn) LocalAddr() net.Addr                { return memoryAddr("local") }
func (*memoryConn) RemoteAddr() net.Addr               { return memoryAddr("remote") }
func (*memoryConn) SetDeadline(time.Time) error        { return nil }
func (*memoryConn) SetReadDeadline(time.Time) error    { return nil }
func (c *memoryConn) SetWriteDeadline(time.Time) error { return c.deadlineErr }

type memoryAddr string

func (a memoryAddr) Network() string { return string(a) }
func (a memoryAddr) String() string  { return string(a) }

func TestReadMessageAcceptsMinimumAndMaximumBodySizes(t *testing.T) {
	for _, size := range []int{1, connection.MaxMessageSize} {
		t.Run("size-"+strconv.Itoa(size), func(t *testing.T) {
			want := bytes.Repeat([]byte("x"), size)
			conn := newMemoryConn(frame(want))

			got, err := connection.ReadMessage(conn)
			if err != nil {
				t.Fatalf("ReadMessage() error = %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("ReadMessage() returned %d bytes, want %d", len(got), len(want))
			}
		})
	}
}

func TestReadMessageRejectsInvalidAndTruncatedFrames(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "short header", input: []byte{0, 0}},
		{name: "zero length", input: frameHeader(0)},
		{name: "oversized length", input: frameHeader(connection.MaxMessageSize + 1)},
		{name: "truncated body", input: append(frameHeader(3), 'x')},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := connection.ReadMessage(newMemoryConn(test.input))
			if err == nil {
				t.Fatal("ReadMessage() error = nil, want malformed frame error")
			}
		})
	}
}

func TestWriteMessageFramesMinimumAndMaximumBodySizes(t *testing.T) {
	for _, size := range []int{1, connection.MaxMessageSize} {
		t.Run("size-"+strconv.Itoa(size), func(t *testing.T) {
			want := bytes.Repeat([]byte("y"), size)
			conn := newMemoryConn(nil)
			conn.writeLimit = 3

			if err := connection.WriteMessage(conn, want); err != nil {
				t.Fatalf("WriteMessage() error = %v", err)
			}
			if got := conn.writes.Bytes(); !bytes.Equal(got, frame(want)) {
				t.Fatalf("WriteMessage() frame length = %d, want %d", len(got), size+4)
			}
		})
	}
}

func TestWriteMessageRejectsInvalidBodySizes(t *testing.T) {
	for _, body := range [][]byte{
		nil,
		{},
		bytes.Repeat([]byte("x"), connection.MaxMessageSize+1),
	} {
		conn := newMemoryConn(nil)
		if err := connection.WriteMessage(conn, body); err == nil {
			t.Fatalf("WriteMessage(body length %d) error = nil, want invalid length error", len(body))
		}
		if conn.writes.Len() != 0 {
			t.Fatalf("WriteMessage(body length %d) wrote data before validation", len(body))
		}
	}
}

func TestWriteMessageReturnsWriteFailures(t *testing.T) {
	t.Run("propagates connection error", func(t *testing.T) {
		wantErr := errors.New("connection failed")
		conn := newMemoryConn(nil)
		conn.writeErr = wantErr

		if err := connection.WriteMessage(conn, []byte("body")); !errors.Is(err, wantErr) {
			t.Fatalf("WriteMessage() error = %v, want %v", err, wantErr)
		}
	})

	t.Run("rejects zero-byte write", func(t *testing.T) {
		conn := newMemoryConn(nil)
		conn.writeZero = true

		if err := connection.WriteMessage(conn, []byte("body")); !errors.Is(err, io.ErrShortWrite) {
			t.Fatalf("WriteMessage() error = %v, want %v", err, io.ErrShortWrite)
		}
	})
}

func frame(body []byte) []byte {
	result := frameHeader(len(body))
	return append(result, body...)
}

func frameHeader(size int) []byte {
	header := make([]byte, 4)
	binary.BigEndian.PutUint32(header, uint32(size))
	return header
}
