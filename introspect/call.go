package introspect

import (
	"encoding/xml"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Call calls org.freedesktop.Introspectable.Introspect on a remote object
// and returns the introspection data.
func Call(o dbus.BusObject) (*Node, error) {
	var xmldata string
	var node Node

	err := o.Call("org.freedesktop.DBus.Introspectable.Introspect", 0).Store(&xmldata)
	if err != nil {
		return nil, err
	}
	err = xml.NewDecoder(strings.NewReader(xmldata)).Decode(&node)
	if err != nil {
		return nil, err
	}
	if node.Name == "" {
		node.Name = string(o.Path())
	}
	return &node, nil
}

// Implements reports whether o advertises iface. It returns false if introspection fails.
func Implements(o dbus.BusObject, iface string) bool {
	node, err := Call(o)
	if err != nil {
		return false
	}
	for _, i := range node.Interfaces {
		if i.Name == iface {
			return true
		}
	}
	return false
}
