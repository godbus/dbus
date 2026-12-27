package introspect

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestImplements(t *testing.T) {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()

	if !Implements(bus.BusObject(), "org.freedesktop.DBus") {
		t.Error("expected the bus to implement org.freedesktop.DBus")
	}
	if Implements(bus.BusObject(), "org.example.Missing") {
		t.Error("unexpected interface on the bus")
	}
	if Implements(bus.Object("org.example.Missing", "/"), "org.freedesktop.DBus") {
		t.Error("expected false when introspection fails")
	}
}
