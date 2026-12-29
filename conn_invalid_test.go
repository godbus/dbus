//go:build !windows && !solaris && !js

package dbus

import (
	"encoding/binary"
	"net"
	"os"
	"testing"
	"time"
)

// wire builds messages in the D-Bus wire format, little-endian.
type invalidMsgWire struct{ b []byte }

func (w *invalidMsgWire) pad(n int) {
	for len(w.b)%n != 0 {
		w.b = append(w.b, 0)
	}
}
func (w *invalidMsgWire) u32(v uint32) {
	w.pad(4)
	w.b = binary.LittleEndian.AppendUint32(w.b, v)
}
func (w *invalidMsgWire) str(s string) {
	w.u32(uint32(len(s)))
	w.b = append(append(w.b, s...), 0)
}
func (w *invalidMsgWire) sig(s string) {
	w.b = append(append(append(w.b, byte(len(s))), s...), 0)
}

type invalidMsgField struct {
	code byte
	typ  string
	val  any
}

func invalidMsgSignal(serial uint32, fields []invalidMsgField, text string) []byte {
	var body invalidMsgWire
	body.str(text)
	w := invalidMsgWire{b: []byte{'l', 4, 0, 1}}
	w.u32(uint32(len(body.b)))
	w.u32(serial)
	w.u32(0)
	for _, f := range fields {
		w.pad(8)
		w.b = append(w.b, f.code)
		w.sig(f.typ)
		switch v := f.val.(type) {
		case uint32:
			w.u32(v)
		case string:
			if f.typ == "g" {
				w.sig(v)
			} else {
				w.str(v)
			}
		}
	}
	binary.LittleEndian.PutUint32(w.b[12:], uint32(len(w.b)-16))
	w.pad(8)
	return append(w.b, body.b...)
}

func invalidMsgValidSignal(serial uint32, member, text string) []byte {
	return invalidMsgSignal(serial, []invalidMsgField{
		{1, "o", "/org/example/Peer"}, {2, "s", "org.example.Peer"}, {3, "s", member}, {8, "g", "s"},
	}, text)
}

// TestInvalidMessageClosesConnection checks that an invalid message drops the
// connection instead of being ignored. Previously, invalid messages were
// skipped and the rest of a partly-read invalid message was parsed as new
// messages (allowing a peer to smuggle a signal inside it).
func TestInvalidMessageClosesConnection(t *testing.T) {
	cases := []struct {
		name    string
		invalid []byte
	}{
		{
			name:    "corrupt interface header field",
			invalid: invalidMsgSignal(2, []invalidMsgField{{1, "o", "/org/example/Peer"}, {2, "u", uint32(7)}, {3, "s", "Corrupt"}, {8, "g", "s"}}, "corrupt"),
		},
		{
			name: "message longer than 128 MiB",
			invalid: append([]byte{'l', 4, 0, 1, 0, 0, 0, 8, 2, 0, 0, 0, 0, 0, 0, 0},
				invalidMsgValidSignal(3, "Smuggled", "these bytes are inside the rejected message")...),
		},
		{
			name: "invalid byte order",
			invalid: append([]byte{'x', 4, 0, 1, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0},
				invalidMsgValidSignal(3, "Smuggled", "these bytes are inside the rejected message")...),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()

			// net.Pipe is not a Unix socket; wrap it in a generic transport,
			// which uses DecodeMessage and has the same early validation
			// errors ("invalid byte order", "message is too long").
			conn, err := newConn(genericTransport{client})
			if err != nil {
				t.Fatal(err)
			}
			messages := make(chan *Message, 1)
			conn.Eavesdrop(messages)

			payload := append(append([]byte(nil), tc.invalid...),
				invalidMsgValidSignal(9, "After", "a valid signal after it")...)
			writeDone := make(chan error, 1)
			go func() {
				_, err := server.Write(payload)
				writeDone <- err
			}()

			go conn.inWorker()

			select {
			case msg, ok := <-messages:
				if ok {
					t.Fatalf("delivered message after invalid message: headers=%v body=%v", msg.Headers, msg.Body)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("connection still open after invalid message")
			}
			if conn.Connected() {
				t.Fatal("connection reports connected after invalid message")
			}
			select {
			case <-writeDone:
			case <-time.After(2 * time.Second):
				t.Fatal("peer write did not finish")
			}
		})
	}
}

// TestInvalidMessageClosesUnixConnection repeats the check over the Unix
// transport, whose ReadMessage path detects invalid byte order and oversized
// messages after only the fixed header has been read.
func TestInvalidMessageClosesUnixConnection(t *testing.T) {
	cases := []struct {
		name    string
		invalid []byte
	}{
		{
			name:    "corrupt interface header field",
			invalid: invalidMsgSignal(2, []invalidMsgField{{1, "o", "/org/example/Peer"}, {2, "u", uint32(7)}, {3, "s", "Corrupt"}, {8, "g", "s"}}, "corrupt"),
		},
		{
			name: "message longer than 128 MiB",
			invalid: append([]byte{'l', 4, 0, 1, 0, 0, 0, 8, 2, 0, 0, 0, 0, 0, 0, 0},
				invalidMsgValidSignal(3, "Smuggled", "these bytes are inside the rejected message")...),
		},
		{
			name: "invalid byte order",
			invalid: append([]byte{'x', 4, 0, 1, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0},
				invalidMsgValidSignal(3, "Smuggled", "these bytes are inside the rejected message")...),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := "test-invalid-message.sock"
			os.Remove(path)
			defer os.Remove(path)
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			accepted := make(chan *net.UnixConn, 1)
			go func() {
				c, err := listener.AcceptUnix()
				if err == nil {
					accepted <- c
				}
			}()

			rawConn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			server := <-accepted
			defer server.Close()
			defer rawConn.Close()

			conn, err := newConn(newUnixTransportFromConn(rawConn))
			if err != nil {
				t.Fatal(err)
			}
			messages := make(chan *Message, 1)
			conn.Eavesdrop(messages)

			payload := append(append([]byte(nil), tc.invalid...),
				invalidMsgValidSignal(9, "After", "a valid signal after it")...)
			writeDone := make(chan error, 1)
			go func() {
				_, err := server.Write(payload)
				writeDone <- err
			}()
			go conn.inWorker()

			select {
			case msg, ok := <-messages:
				if ok {
					t.Fatalf("delivered message after invalid message: headers=%v body=%v", msg.Headers, msg.Body)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("connection still open after invalid message")
			}
			if conn.Connected() {
				t.Fatal("connection reports connected after invalid message")
			}
			select {
			case <-writeDone:
			case <-time.After(2 * time.Second):
				t.Fatal("peer write did not finish")
			}
		})
	}
}
