package via

import (
	"context"
	"errors"
	"fmt"
)

// Lighting describes the lighting subsystem a particular firmware exposes.
// Boards compile in exactly one of these channels, so it must be discovered
// rather than assumed.
type Lighting struct {
	Channel  byte   `json:"-"`
	Name     string `json:"channel"`
	HasColor bool   `json:"supports_color"`
	HasSpeed bool   `json:"supports_speed"`
}

// State is a snapshot of the lighting settings. Optional fields are nil on
// channels that do not implement them.
type State struct {
	Channel    string `json:"channel"`
	Brightness uint8  `json:"brightness"`
	Effect     uint8  `json:"effect"`
	Speed      *uint8 `json:"speed,omitempty"`
	Hue        *uint8 `json:"hue,omitempty"`
	Saturation *uint8 `json:"saturation,omitempty"`
}

// ErrNoLighting reports that the firmware exposes no controllable lighting.
var ErrNoLighting = errors.New("this firmware exposes no VIA-controllable lighting channel")

// lightingChannels are probed in this order. RGB matrix comes first because it
// is what per-key RGB boards use, and those are the most common by far.
var lightingChannels = []Lighting{
	{Channel: ChannelRGBMatrix, Name: "rgb_matrix", HasColor: true, HasSpeed: true},
	{Channel: ChannelRGBLight, Name: "rgblight", HasColor: true, HasSpeed: true},
	{Channel: ChannelLEDMatrix, Name: "led_matrix", HasColor: false, HasSpeed: true},
	{Channel: ChannelBacklight, Name: "backlight", HasColor: false, HasSpeed: false},
}

// DetectLighting finds which lighting channel the firmware implements by
// probing each one for a readable brightness value.
func (c *Client) DetectLighting(ctx context.Context) (Lighting, error) {
	for _, candidate := range lightingChannels {
		_, err := c.CustomGet(ctx, candidate.Channel, ValBrightness, 1)
		if err == nil {
			return candidate, nil
		}
		if errors.Is(err, ErrUnhandled) {
			continue
		}
		return Lighting{}, err
	}
	return Lighting{}, ErrNoLighting
}

// GetLighting reads the current lighting settings from the given channel.
func (c *Client) GetLighting(ctx context.Context, l Lighting) (State, error) {
	brightness, err := c.customByte(ctx, l.Channel, ValBrightness)
	if err != nil {
		return State{}, fmt.Errorf("reading brightness: %w", err)
	}
	effect, err := c.customByte(ctx, l.Channel, ValEffect)
	if err != nil {
		return State{}, fmt.Errorf("reading effect: %w", err)
	}

	state := State{Channel: l.Name, Brightness: brightness, Effect: effect}

	if l.HasSpeed {
		speed, err := c.customByte(ctx, l.Channel, ValEffectSpeed)
		if err != nil {
			return State{}, fmt.Errorf("reading effect speed: %w", err)
		}
		state.Speed = &speed
	}
	if l.HasColor {
		color, err := c.CustomGet(ctx, l.Channel, ValColor, 2)
		if err != nil {
			return State{}, fmt.Errorf("reading color: %w", err)
		}
		hue, saturation := color[0], color[1]
		state.Hue, state.Saturation = &hue, &saturation
	}
	return state, nil
}

func (c *Client) customByte(ctx context.Context, channel, value byte) (uint8, error) {
	data, err := c.CustomGet(ctx, channel, value, 1)
	if err != nil {
		return 0, err
	}
	return data[0], nil
}

// Update is a partial lighting change. Nil fields are left untouched.
type Update struct {
	Brightness *uint8
	Effect     *uint8
	Speed      *uint8
	Hue        *uint8
	Saturation *uint8
}

// SetLighting applies a partial update and persists it. Hue and saturation
// travel together in one command, so supplying only one reads the other back
// from the keyboard first.
func (c *Client) SetLighting(ctx context.Context, l Lighting, u Update) error {
	if u.Brightness != nil {
		if err := c.CustomSet(ctx, l.Channel, ValBrightness, *u.Brightness); err != nil {
			return fmt.Errorf("setting brightness: %w", err)
		}
	}
	if u.Effect != nil {
		if err := c.CustomSet(ctx, l.Channel, ValEffect, *u.Effect); err != nil {
			return fmt.Errorf("setting effect: %w", err)
		}
	}

	if u.Speed != nil {
		if !l.HasSpeed {
			return fmt.Errorf("the %s channel has no effect speed control", l.Name)
		}
		if err := c.CustomSet(ctx, l.Channel, ValEffectSpeed, *u.Speed); err != nil {
			return fmt.Errorf("setting effect speed: %w", err)
		}
	}

	if u.Hue != nil || u.Saturation != nil {
		if !l.HasColor {
			return fmt.Errorf("the %s channel has no color control", l.Name)
		}
		hue, saturation, err := c.resolveColor(ctx, l, u)
		if err != nil {
			return err
		}
		if err := c.CustomSet(ctx, l.Channel, ValColor, hue, saturation); err != nil {
			return fmt.Errorf("setting color: %w", err)
		}
	}

	if err := c.CustomSave(ctx, l.Channel); err != nil {
		return fmt.Errorf("saving lighting settings: %w", err)
	}
	return nil
}

// resolveColor fills in whichever of hue and saturation the caller omitted.
func (c *Client) resolveColor(ctx context.Context, l Lighting, u Update) (hue, saturation uint8, err error) {
	if u.Hue != nil && u.Saturation != nil {
		return *u.Hue, *u.Saturation, nil
	}
	current, err := c.CustomGet(ctx, l.Channel, ValColor, 2)
	if err != nil {
		return 0, 0, fmt.Errorf("reading current color: %w", err)
	}
	hue, saturation = current[0], current[1]
	if u.Hue != nil {
		hue = *u.Hue
	}
	if u.Saturation != nil {
		saturation = *u.Saturation
	}
	return hue, saturation, nil
}
