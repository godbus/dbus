package dbus

import "fmt"

func ExampleConn_Emit() {
	conn, err := ConnectSystemBus()
	if err != nil {
		panic(err)
	}
	defer conn.Close()

	if err := conn.Emit("/foo/bar", "foo.bar.Baz", uint32(0xDAEDBEEF)); err != nil {
		panic(err)
	}
}

func ExampleObject_Call() {
	var list []string

	conn, err := ConnectSessionBus()
	if err != nil {
		panic(err)
	}
	defer conn.Close()

	err = conn.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&list)
	if err != nil {
		panic(err)
	}
	for _, v := range list {
		fmt.Println(v)
	}
}

func ExampleObject_Go() {
	conn, err := ConnectSessionBus()
	if err != nil {
		panic(err)
	}
	defer conn.Close()

	ch := make(chan *Call, 10)
	conn.BusObject().Go("org.freedesktop.DBus.ListActivatableNames", 0, ch)
	call := <-ch
	if call.Err != nil {
		panic(err)
	}
	list := call.Body[0].([]string)
	for _, v := range list {
		fmt.Println(v)
	}
}

// A D-Bus struct contains ordered fields. Store matches them to exported
// Go struct fields by position.
func ExampleStore_struct() {
	body := []any{[]any{"Headphones", true}}

	var device struct {
		Name      string
		Connected bool
	}
	if err := Store(body, &device); err != nil {
		panic(err)
	}
	fmt.Println(device.Name, device.Connected)
	// Output: Headphones true
}

// A dictionary of variants (a{sv}) has named entries. Store it in a map,
// then unpack each variant into the corresponding Go field.
func ExampleStore_dictionary() {
	body := []any{map[string]Variant{
		"Connected": MakeVariant(true),
		"Name":      MakeVariant("Headphones"),
	}}

	var properties map[string]Variant
	if err := Store(body, &properties); err != nil {
		panic(err)
	}
	var device struct {
		Name      string
		Connected bool
	}
	if err := properties["Name"].Store(&device.Name); err != nil {
		panic(err)
	}
	if err := properties["Connected"].Store(&device.Connected); err != nil {
		panic(err)
	}
	fmt.Println(device.Name, device.Connected)
	// Output: Headphones true
}
