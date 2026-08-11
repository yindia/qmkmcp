package via

import (
	"context"
	"errors"
	"testing"
)

// fakeLighting models a keyboard that implements exactly one lighting channel
// and answers ErrUnhandled for every other, as real firmware does.
type fakeLighting struct {
	channel byte
	values  map[byte][]byte
	saves   []byte
}

func newFakeLighting(channel byte) *fakeLighting {
	return &fakeLighting{
		channel: channel,
		values: map[byte][]byte{
			ValBrightness:  {200},
			ValEffect:      {4},
			ValEffectSpeed: {128},
			ValColor:       {85, 255},
		},
	}
}

func (f *fakeLighting) transport() *fakeTransport {
	return &fakeTransport{respond: f.respond}
}

func (f *fakeLighting) respond(req []byte) []byte {
	unhandled := func() []byte {
		resp := echo(req)
		resp[0] = CmdUnhandled
		return resp
	}

	switch req[0] {
	case CmdCustomGetValue:
		if req[1] != f.channel {
			return unhandled()
		}
		value, ok := f.values[req[2]]
		if !ok {
			return unhandled()
		}
		return respondWith(req, 3, value...)

	case CmdCustomSetValue:
		if req[1] != f.channel {
			return unhandled()
		}
		// The payload length follows from the value being written.
		width := len(f.values[req[2]])
		f.values[req[2]] = append([]byte(nil), req[3:3+width]...)
		return echo(req)

	case CmdCustomSave:
		if req[1] != f.channel {
			return unhandled()
		}
		f.saves = append(f.saves, req[1])
		return echo(req)
	}
	return unhandled()
}

func TestDetectLighting(t *testing.T) {
	tests := []struct {
		name      string
		channel   byte
		wantName  string
		wantColor bool
		wantSpeed bool
	}{
		{"per-key RGB boards report the RGB matrix channel", ChannelRGBMatrix, "rgb_matrix", true, true},
		{"underglow boards report the rgblight channel", ChannelRGBLight, "rgblight", true, true},
		{"white per-key boards report the LED matrix channel", ChannelLEDMatrix, "led_matrix", false, true},
		{"single-zone boards report the backlight channel", ChannelBacklight, "backlight", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeLighting(tt.channel)
			got, err := NewClient(fake.transport()).DetectLighting(context.Background())
			if err != nil {
				t.Fatalf("DetectLighting() error = %v", err)
			}
			if got.Name != tt.wantName {
				t.Errorf("channel = %q, want %q", got.Name, tt.wantName)
			}
			if got.HasColor != tt.wantColor {
				t.Errorf("HasColor = %v, want %v", got.HasColor, tt.wantColor)
			}
			if got.HasSpeed != tt.wantSpeed {
				t.Errorf("HasSpeed = %v, want %v", got.HasSpeed, tt.wantSpeed)
			}
		})
	}
}

func TestDetectLightingWithoutAnyChannel(t *testing.T) {
	// Channel 0 is not a lighting channel, so every probe comes back unhandled.
	fake := &fakeLighting{channel: ChannelCustom, values: map[byte][]byte{}}
	_, err := NewClient(fake.transport()).DetectLighting(context.Background())
	if !errors.Is(err, ErrNoLighting) {
		t.Errorf("DetectLighting() error = %v, want ErrNoLighting", err)
	}
}

func TestGetLightingOmitsUnsupportedFields(t *testing.T) {
	fake := newFakeLighting(ChannelBacklight)
	client := NewClient(fake.transport())
	ctx := context.Background()

	lighting, err := client.DetectLighting(ctx)
	if err != nil {
		t.Fatalf("DetectLighting() error = %v", err)
	}
	state, err := client.GetLighting(ctx, lighting)
	if err != nil {
		t.Fatalf("GetLighting() error = %v", err)
	}

	if state.Brightness != 200 {
		t.Errorf("Brightness = %d, want 200", state.Brightness)
	}
	// A single-zone backlight has neither speed nor color, so those must be
	// absent rather than reported as zero.
	if state.Speed != nil {
		t.Errorf("Speed = %v, want nil on the backlight channel", *state.Speed)
	}
	if state.Hue != nil || state.Saturation != nil {
		t.Error("color was reported on a channel that has none")
	}
}

func TestSetLightingAppliesAndSaves(t *testing.T) {
	fake := newFakeLighting(ChannelRGBMatrix)
	client := NewClient(fake.transport())
	ctx := context.Background()

	lighting, err := client.DetectLighting(ctx)
	if err != nil {
		t.Fatalf("DetectLighting() error = %v", err)
	}

	brightness, effect := uint8(64), uint8(9)
	if err := client.SetLighting(ctx, lighting, Update{Brightness: &brightness, Effect: &effect}); err != nil {
		t.Fatalf("SetLighting() error = %v", err)
	}

	if got := fake.values[ValBrightness][0]; got != 64 {
		t.Errorf("stored brightness = %d, want 64", got)
	}
	if got := fake.values[ValEffect][0]; got != 9 {
		t.Errorf("stored effect = %d, want 9", got)
	}
	// Without a save the settings would be lost on the next power cycle.
	if len(fake.saves) != 1 {
		t.Errorf("save commands = %d, want 1", len(fake.saves))
	}
}

// TestSetLightingPreservesUnspecifiedColorComponent covers the one field pair
// that cannot be written independently: hue and saturation share a command, so
// setting only hue must not blank the saturation.
func TestSetLightingPreservesUnspecifiedColorComponent(t *testing.T) {
	fake := newFakeLighting(ChannelRGBMatrix)
	client := NewClient(fake.transport())
	ctx := context.Background()

	lighting, err := client.DetectLighting(ctx)
	if err != nil {
		t.Fatalf("DetectLighting() error = %v", err)
	}

	hue := uint8(170)
	if err := client.SetLighting(ctx, lighting, Update{Hue: &hue}); err != nil {
		t.Fatalf("SetLighting() error = %v", err)
	}

	color := fake.values[ValColor]
	if color[0] != 170 {
		t.Errorf("stored hue = %d, want 170", color[0])
	}
	if color[1] != 255 {
		t.Errorf("stored saturation = %d, want the original 255", color[1])
	}
}

func TestSetLightingRejectsUnsupportedControls(t *testing.T) {
	fake := newFakeLighting(ChannelBacklight)
	client := NewClient(fake.transport())
	ctx := context.Background()

	lighting, err := client.DetectLighting(ctx)
	if err != nil {
		t.Fatalf("DetectLighting() error = %v", err)
	}

	speed, hue := uint8(10), uint8(10)
	if err := client.SetLighting(ctx, lighting, Update{Speed: &speed}); err == nil {
		t.Error("SetLighting() accepted a speed change on the backlight channel, want an error")
	}
	if err := client.SetLighting(ctx, lighting, Update{Hue: &hue}); err == nil {
		t.Error("SetLighting() accepted a color change on the backlight channel, want an error")
	}
}
