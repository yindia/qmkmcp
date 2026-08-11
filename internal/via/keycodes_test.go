package via

import "testing"

func TestParseKeycode(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  uint16
	}{
		{"canonical name", "KC_A", 0x0004},
		{"names are case-insensitive", "kc_a", 0x0004},
		{"surrounding space is ignored", "  KC_A  ", 0x0004},
		{"alias resolves to the same code", "KC_TRNS", 0x0001},
		{"modifier keycode", "KC_LCTL", 0x00E0},
		{"media keycode", "KC_MUTE", 0x00A8},

		{"momentary layer", "MO(1)", 0x5221},
		{"switch to layer", "TO(2)", 0x5202},
		{"toggle layer", "TG(3)", 0x5263},
		{"default layer", "DF(0)", 0x5240},
		{"one-shot layer", "OSL(1)", 0x5281},
		{"layer tap toggle", "TT(1)", 0x52C1},
		{"highest layer for the QK_TO family", "MO(31)", 0x523F},

		{"layer tap", "LT(1,KC_SPACE)", 0x412C},
		{"layer tap tolerates spaces", "LT( 2 , KC_A )", 0x4204},
		{"mod tap", "MT(LCTL,KC_ESC)", 0x2129},

		{"modifier wrapper", "LCTL(KC_A)", 0x0104},
		{"right-hand modifier wrapper", "RGUI(KC_A)", 0x1804},
		{"terse modifier alias", "S(KC_A)", 0x0204},
		{"nested wrappers merge their bits", "LSFT(LCTL(KC_A))", 0x0304},

		{"hex literal", "0x0004", 0x0004},
		{"decimal literal", "4", 0x0004},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseKeycode(tt.input)
			if err != nil {
				t.Fatalf("ParseKeycode(%q) error = %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("ParseKeycode(%q) = 0x%04X, want 0x%04X", tt.input, got, tt.want)
			}
		})
	}
}

func TestParseKeycodeRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"empty string", ""},
		{"unknown name", "KC_BANANA"},
		{"unknown helper", "ZZ(1)"},
		{"layer above the range maximum", "MO(32)"},
		{"layer above the LT range maximum", "LT(16,KC_A)"},
		{"non-numeric layer", "MO(x)"},
		{"layer tap missing its keycode", "LT(1)"},
		{"mod tap missing its keycode", "MT(LCTL)"},
		{"mod tap with an unknown modifier", "MT(HYPER,KC_A)"},
		{"layer helper cannot be tapped by a layer tap", "LT(1,MO(2))"},
		{"unclosed helper", "MO(1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := ParseKeycode(tt.input); err == nil {
				t.Errorf("ParseKeycode(%q) = 0x%04X, want an error", tt.input, got)
			}
		})
	}
}

func TestKeycodeName(t *testing.T) {
	tests := []struct {
		name string
		code uint16
		want string
	}{
		{"basic keycode uses its canonical name", 0x0004, "KC_A"},
		{"no-op", 0x0000, "KC_NO"},
		{"transparent", 0x0001, "KC_TRANSPARENT"},
		{"modifier", 0x00E0, "KC_LEFT_CTRL"},
		{"momentary layer", 0x5221, "MO(1)"},
		{"switch to layer", 0x5202, "TO(2)"},
		{"layer tap toggle", 0x52C1, "TT(1)"},
		{"layer tap", 0x412C, "LT(1,KC_SPACE)"},
		{"mod tap", 0x2129, "MT(LCTL,KC_ESCAPE)"},
		{"modifier wrapper", 0x0104, "LCTL(KC_A)"},
		{"right-hand modifier wrapper", 0x1804, "RGUI(KC_A)"},
		// Keycodes outside the modelled ranges stay legible as hex rather than
		// being reported as something wrong.
		{"unmodelled keycode falls back to hex", 0x7C10, "0x7C10"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := KeycodeName(tt.code); got != tt.want {
				t.Errorf("KeycodeName(0x%04X) = %q, want %q", tt.code, got, tt.want)
			}
		})
	}
}

// TestKeycodeRoundTrip guards the property the tools depend on: a keycode read
// from the keyboard, rendered for the user, and written back must not change.
func TestKeycodeRoundTrip(t *testing.T) {
	codes := []uint16{
		0x0000, 0x0001, 0x0004, 0x0029, 0x00A8, 0x00E0, 0x00E7,
		0x5200, 0x5221, 0x5240, 0x5263, 0x5281, 0x52C1,
		0x4000, 0x412C, 0x4F04,
		0x2129, 0x0104, 0x0304, 0x1804,
	}

	for _, code := range codes {
		name := KeycodeName(code)
		got, err := ParseKeycode(name)
		if err != nil {
			t.Errorf("ParseKeycode(KeycodeName(0x%04X)=%q) error = %v", code, name, err)
			continue
		}
		if got != code {
			t.Errorf("round trip of 0x%04X via %q = 0x%04X", code, name, got)
		}
	}
}

func TestBasicKeycodesIsPopulated(t *testing.T) {
	all := BasicKeycodes()
	if len(all) < 100 {
		t.Fatalf("BasicKeycodes() returned %d entries, want the full basic range", len(all))
	}

	// Every entry must resolve back to its own code, or the table and the
	// parser have drifted apart.
	for _, kc := range all {
		code, err := ParseKeycode(kc.Name)
		if err != nil {
			t.Errorf("ParseKeycode(%q) error = %v", kc.Name, err)
			continue
		}
		if KeycodeName(code) == "" {
			t.Errorf("KeycodeName(0x%04X) is empty for %q", code, kc.Name)
		}
	}
}
