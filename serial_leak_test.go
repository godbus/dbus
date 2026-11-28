package dbus

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// trackingSerialGen records which serials were handed out and which were given
// back, so a test can assert that every serial is eventually retired.
type trackingSerialGen struct {
	mu     sync.Mutex
	next   uint32
	issued map[uint32]bool
}

func newTrackingSerialGen() *trackingSerialGen {
	return &trackingSerialGen{issued: map[uint32]bool{0: true}}
}

func (g *trackingSerialGen) GetSerial() uint32 {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := g.next
	for g.issued[n] {
		n++
	}
	g.next = n + 1
	g.issued[n] = true
	return n
}

func (g *trackingSerialGen) RetireSerial(serial uint32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.issued, serial)
}

// leaked returns how many serials are still outstanding.
func (g *trackingSerialGen) leaked() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for serial := range g.issued {
		if serial != 0 { // serial 0 is the reserved placeholder
			n++
		}
	}
	return n
}

// startPrivateBus starts an isolated dbus-daemon and returns its address.
// The test is skipped when dbus-daemon is not installed.
func startPrivateBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon not available:", err)
	}
	dir := t.TempDir()
	sock := filepath.Join(dir, "bus")
	cfg := filepath.Join(dir, "bus.conf")
	conf := fmt.Sprintf(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`, sock)
	if err := os.WriteFile(cfg, []byte(conf), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("dbus-daemon", "--config-file="+cfg, "--nofork", "--nopidfile")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			return "unix:path=" + sock
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("dbus-daemon socket did not appear")
	return ""
}

// silentService exports a method that accepts the call but never replies,
// simulating a dead session object or a hung peer.
type silentService struct {
	entered chan struct{}
}

func (s *silentService) Ping() *Error {
	select {
	case s.entered <- struct{}{}:
	default:
	}
	// Never return, so the caller can only give up via its context.
	select {}
}

// TestSerialRetiredOnContextCancelAfterSend is a regression test for a serial
// leak: when the peer accepts a message but never replies, the call is dropped
// from the tracker on context cancellation and its serial was never retired,
// so serialUsed kept growing for the lifetime of the connection.
func TestSerialRetiredOnContextCancelAfterSend(t *testing.T) {
	addr := startPrivateBus(t)

	srv, err := Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	svc := &silentService{entered: make(chan struct{}, 1)}
	if err := srv.Export(svc, "/test", "org.test.Silent"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.RequestName("org.test.Silent", NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}

	gen := newTrackingSerialGen()
	conn, err := Connect(addr, WithSerialGenerator(gen))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// Call the silent method on the exported object, not on the bus daemon:
	// only the former accepts the message without ever replying.
	obj := conn.Object("org.test.Silent", "/test")

	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		call := obj.CallWithContext(ctx, "org.test.Silent.Ping", 0)
		cancel()
		if call.Err == nil {
			t.Fatalf("call %d: expected a context error, got nil", i)
		}

		// Wait for the send to have been attempted before checking.
		select {
		case <-svc.entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("call %d: the silent service was never reached", i)
		}

		// Give the cancellation goroutine a moment to run.
		requireSerialsRetired(t, gen, fmt.Sprintf("call %d", i))
	}
}

// TestSerialRetiredForShortPath checks the branch where the context is already
// cancelled before the message is sent.
func TestSerialRetiredForShortPath(t *testing.T) {
	addr := startPrivateBus(t)

	gen := newTrackingSerialGen()
	conn, err := Connect(addr, WithSerialGenerator(gen))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// Connect has already sent Hello, whose reply wakes the caller before its
	// serial is retired; wait for that one to be given back first.
	requireSerialsRetired(t, gen, "connecting to the bus")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	call := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.Peer.Ping", 0)
	if call.Err == nil {
		t.Fatal("expected a context error, got nil")
	}
	requireSerialsRetired(t, gen, "the pre-cancelled context path")
}

// TestSerialRetiredOnConnectionClose makes sure that closing a connection with
// pending calls retires their serials instead of dropping them silently.
func TestSerialRetiredOnConnectionClose(t *testing.T) {
	addr := startPrivateBus(t)

	srv, err := Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	svc := &silentService{entered: make(chan struct{}, 1)}
	if err := srv.Export(svc, "/test", "org.test.Silent"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.RequestName("org.test.Silent", NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}

	gen := newTrackingSerialGen()
	conn, err := Connect(addr, WithSerialGenerator(gen))
	if err != nil {
		t.Fatal(err)
	}
	requireSerialsRetired(t, gen, "connecting to the bus")

	done := make(chan *Call, 1)
	msg := &Message{
		Type: TypeMethodCall,
		Headers: map[HeaderField]Variant{
			FieldDestination: MakeVariant("org.test.Silent"),
			FieldPath:        MakeVariant(ObjectPath("/test")),
			FieldInterface:   MakeVariant("org.test.Silent"),
			FieldMember:      MakeVariant("Ping"),
		},
	}
	conn.Send(msg, done)
	select {
	case <-svc.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the silent service was never reached")
	}

	_ = conn.Close()

	select {
	case call := <-done:
		if call.Err == nil {
			t.Fatal("expected an error after closing the connection")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending call was not completed on connection close")
	}

	requireSerialsRetired(t, gen, "closing the connection")
}

// requireSerialsRetired waits for every serial to be given back. A reply wakes
// the caller before inWorker retires the serial, so a leaked serial is only
// observable after a short delay.
func requireSerialsRetired(t *testing.T, gen *trackingSerialGen, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if gen.leaked() == 0 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s: %d serial(s) still outstanding", what, gen.leaked())
}
