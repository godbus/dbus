package dbus

import (
	"bytes"
	"testing"
)

func TestMessage_validateHeader(t *testing.T) {
	tcs := []struct {
		msg Message
		err error
	}{
		{
			msg: Message{
				Type: 0xFF,
			},
			err: InvalidMessageError("invalid message type"),
		},
		{
			msg: Message{
				Type: TypeMethodCall,
				Headers: map[HeaderField]Variant{
					0xFF: MakeVariant("foo"),
				},
			},
			err: InvalidMessageError("invalid header"),
		},
		{
			msg: Message{
				Type: TypeMethodCall,
				Headers: map[HeaderField]Variant{
					FieldPath: MakeVariant(42),
				},
			},
			err: InvalidMessageError("invalid type of header field"),
		},
		{
			msg: Message{
				Type: TypeMethodCall,
			},
			err: InvalidMessageError("missing required header"),
		},
		{
			msg: Message{
				Type: TypeMethodCall,
				Headers: map[HeaderField]Variant{
					FieldPath:   MakeVariant(ObjectPath("break")),
					FieldMember: MakeVariant("foo.bar"),
				},
			},
			err: InvalidMessageError("invalid path name"),
		},
		{
			msg: Message{
				Type: TypeMethodCall,
				Headers: map[HeaderField]Variant{
					FieldPath:   MakeVariant(ObjectPath("/")),
					FieldMember: MakeVariant("2"),
				},
			},
			err: InvalidMessageError("invalid member name"),
		},
		{
			msg: Message{
				Type: TypeMethodCall,
				Headers: map[HeaderField]Variant{
					FieldPath:      MakeVariant(ObjectPath("/")),
					FieldMember:    MakeVariant("foo.bar"),
					FieldInterface: MakeVariant("break"),
				},
			},
			err: InvalidMessageError("invalid interface name"),
		},
		{
			msg: Message{
				Type: TypeError,
				Headers: map[HeaderField]Variant{
					FieldReplySerial: MakeVariant(uint32(0)),
					FieldErrorName:   MakeVariant("break"),
				},
			},
			err: InvalidMessageError("invalid error name"),
		},
		{
			msg: Message{
				Type: TypeError,
				Headers: map[HeaderField]Variant{
					FieldReplySerial: MakeVariant(uint32(0)),
					FieldErrorName:   MakeVariant("error.name"),
				},
				Body: []any{
					"break",
				},
			},
			err: InvalidMessageError("missing signature"),
		},
	}

	for _, tc := range tcs {
		t.Run(tc.err.Error(), func(t *testing.T) {
			err := tc.msg.validateHeader()
			if err != tc.err {
				t.Errorf("expected error %q, got %q", tc.err, err)
			}
		})
	}
}

func TestDecodeMessageUnknownFlags(t *testing.T) {
	msg := &Message{
		Type: TypeMethodCall,
		Headers: map[HeaderField]Variant{
			FieldPath:   MakeVariant(ObjectPath("/org/freedesktop/ScreenSaver")),
			FieldMember: MakeVariant("Inhibit"),
		},
		serial: 1,
	}
	buf := new(bytes.Buffer)
	if err := msg.EncodeTo(buf, nativeEndian); err != nil {
		t.Fatal(err)
	}
	// The third byte of a message holds its flags.
	const unknown = 0x40
	buf.Bytes()[2] |= unknown | byte(FlagNoReplyExpected)

	got, err := DecodeMessage(buf)
	if err != nil {
		t.Fatalf("a message with an unknown flag must be accepted, got %q", err)
	}
	if got.Flags != unknown|FlagNoReplyExpected {
		t.Errorf("got flags %#x", got.Flags)
	}
	// The connection checks received messages with IsValid as well.
	if err := got.IsValid(); err != nil {
		t.Errorf("IsValid: %q", err)
	}
}
