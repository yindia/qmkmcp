package via

import (
	"bytes"
	"reflect"
	"testing"
)

func TestEncodeMacroWireFormat(t *testing.T) {
	tests := []struct {
		name    string
		actions []Action
		want    []byte
	}{
		{
			name:    "literal text passes through unchanged",
			actions: []Action{{Type: ActionText, Text: "hi"}},
			want:    []byte{'h', 'i'},
		},
		{
			name:    "tap emits the prefix, tap code, and keycode",
			actions: []Action{{Type: ActionTap, Key: "KC_A"}},
			want:    []byte{0x01, 0x01, 0x04},
		},
		{
			name:    "hold and release use distinct escape codes",
			actions: []Action{{Type: ActionDown, Key: "KC_LEFT_CTRL"}, {Type: ActionUp, Key: "KC_LEFT_CTRL"}},
			want:    []byte{0x01, 0x02, 0xE0, 0x01, 0x03, 0xE0},
		},
		{
			// The firmware reads ASCII digits until a non-digit, so the
			// terminator must be present and must not be NUL.
			name:    "delay is ASCII digits with a non-NUL terminator",
			actions: []Action{{Type: ActionDelay, DelayMS: 250}},
			want:    []byte{0x01, 0x04, '2', '5', '0', '|'},
		},
		{
			name:    "zero delay still emits a digit",
			actions: []Action{{Type: ActionDelay, DelayMS: 0}},
			want:    []byte{0x01, 0x04, '0', '|'},
		},
		{
			name: "mixed actions concatenate in order",
			actions: []Action{
				{Type: ActionDown, Key: "KC_LEFT_GUI"},
				{Type: ActionTap, Key: "KC_C"},
				{Type: ActionUp, Key: "KC_LEFT_GUI"},
				{Type: ActionDelay, DelayMS: 50},
				{Type: ActionText, Text: "ok"},
			},
			want: []byte{
				0x01, 0x02, 0xE3,
				0x01, 0x01, 0x06,
				0x01, 0x03, 0xE3,
				0x01, 0x04, '5', '0', '|',
				'o', 'k',
			},
		},
		{
			name:    "an empty macro encodes to nothing",
			actions: nil,
			want:    []byte{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EncodeMacro(tt.actions)
			if err != nil {
				t.Fatalf("EncodeMacro() error = %v", err)
			}
			// bytes.Equal so an empty result compares equal whether nil or not.
			if !bytes.Equal(got, tt.want) {
				t.Errorf("EncodeMacro() = % X, want % X", got, tt.want)
			}
		})
	}
}

func TestMacroRoundTrip(t *testing.T) {
	tests := []struct {
		name    string
		actions []Action
	}{
		{"text", []Action{{Type: ActionText, Text: "hello world"}}},
		{"tap", []Action{{Type: ActionTap, Key: "KC_ENTER"}}},
		{"delay", []Action{{Type: ActionDelay, DelayMS: 1000}}},
		{
			"shortcut with modifiers",
			[]Action{
				{Type: ActionDown, Key: "KC_LEFT_CTRL"},
				{Type: ActionTap, Key: "KC_S"},
				{Type: ActionUp, Key: "KC_LEFT_CTRL"},
			},
		},
		{
			"text split by a delay stays two text runs",
			[]Action{
				{Type: ActionText, Text: "one"},
				{Type: ActionDelay, DelayMS: 5},
				{Type: ActionText, Text: "two"},
			},
		},
		{"tab and newline survive", []Action{{Type: ActionText, Text: "a\tb\nc"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encoded, err := EncodeMacro(tt.actions)
			if err != nil {
				t.Fatalf("EncodeMacro() error = %v", err)
			}
			got, err := DecodeMacro(encoded)
			if err != nil {
				t.Fatalf("DecodeMacro() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.actions) {
				t.Errorf("round trip = %+v, want %+v", got, tt.actions)
			}
		})
	}
}

func TestDecodeMacroCoalescesText(t *testing.T) {
	// Adjacent literal bytes must decode as one text action, not one per byte.
	got, err := DecodeMacro([]byte("abc"))
	if err != nil {
		t.Fatalf("DecodeMacro() error = %v", err)
	}
	want := []Action{{Type: ActionText, Text: "abc"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DecodeMacro() = %+v, want %+v", got, want)
	}
}

func TestEncodeMacroRejectsUnsendableInput(t *testing.T) {
	tests := []struct {
		name    string
		actions []Action
	}{
		{
			// 0x01 introduces an escape; letting it through as text would make
			// the following bytes decode as an action.
			name:    "text containing the escape prefix",
			actions: []Action{{Type: ActionText, Text: "a\x01b"}},
		},
		{
			name:    "text containing NUL would truncate the macro",
			actions: []Action{{Type: ActionText, Text: "a\x00b"}},
		},
		{
			name:    "non-ASCII text cannot be replayed",
			actions: []Action{{Type: ActionText, Text: "café"}},
		},
		{
			// Macros call register_code, which takes a single byte.
			name:    "keycode wider than one byte",
			actions: []Action{{Type: ActionTap, Key: "MO(1)"}},
		},
		{
			name:    "unknown keycode name",
			actions: []Action{{Type: ActionTap, Key: "KC_NOPE"}},
		},
		{
			name:    "unknown action type",
			actions: []Action{{Type: "wiggle"}},
		},
		{
			name:    "negative delay",
			actions: []Action{{Type: ActionDelay, DelayMS: -1}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := EncodeMacro(tt.actions); err == nil {
				t.Error("EncodeMacro() succeeded, want an error")
			}
		})
	}
}

func TestDecodeMacroRejectsMalformedInput(t *testing.T) {
	tests := []struct {
		name string
		raw  []byte
	}{
		{"escape prefix with nothing after it", []byte{0x01}},
		{"tap escape missing its keycode", []byte{0x01, 0x01}},
		{"unknown escape code", []byte{0x01, 0x09, 0x04}},
		{"delay with no digits", []byte{0x01, 0x04, '|'}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := DecodeMacro(tt.raw); err == nil {
				t.Errorf("DecodeMacro(% X) succeeded, want an error", tt.raw)
			}
		})
	}
}

func TestSplitMacros(t *testing.T) {
	// Three slots: "hi", empty, "a".
	buf := []byte{'h', 'i', 0, 0, 'a', 0, 0, 0}

	got, err := SplitMacros(buf, 3)
	if err != nil {
		t.Fatalf("SplitMacros() error = %v", err)
	}
	want := [][]Action{
		{{Type: ActionText, Text: "hi"}},
		{},
		{{Type: ActionText, Text: "a"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SplitMacros() = %+v, want %+v", got, want)
	}
}

func TestSplitMacrosPastEndOfBufferYieldsEmptySlots(t *testing.T) {
	got, err := SplitMacros([]byte{'x', 0}, 3)
	if err != nil {
		t.Fatalf("SplitMacros() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("SplitMacros() returned %d slots, want 3", len(got))
	}
	for i, slot := range got[1:] {
		if len(slot) != 0 {
			t.Errorf("slot %d = %+v, want empty", i+1, slot)
		}
	}
}

func TestSplitMacrosRejectsUnterminatedSlot(t *testing.T) {
	if _, err := SplitMacros([]byte{'a', 'b'}, 1); err == nil {
		t.Error("SplitMacros() succeeded on an unterminated buffer, want an error")
	}
}
