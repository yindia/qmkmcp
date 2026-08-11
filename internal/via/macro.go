package via

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// Macro escape bytes, matching QMK's send_string implementation. A macro is a
// null-terminated byte string that the firmware replays character by character;
// escapePrefix introduces the non-literal actions.
const (
	escapePrefix byte = 0x01
	escapeTap    byte = 0x01
	escapeDown   byte = 0x02
	escapeUp     byte = 0x03
	escapeDelay  byte = 0x04

	// delayTerminator ends a delay's ASCII digits. It must not be NUL: the
	// firmware treats a NUL-terminated delay as the end of the whole macro.
	delayTerminator byte = '|'
)

// Action kinds.
const (
	ActionText  = "text"
	ActionTap   = "tap"
	ActionDown  = "down"
	ActionUp    = "up"
	ActionDelay = "delay"
)

// Action is one step of a macro.
type Action struct {
	Type    string `json:"type" jsonschema:"one of: text, tap, down, up, delay"`
	Text    string `json:"text,omitempty" jsonschema:"literal text to type, for type=text"`
	Key     string `json:"key,omitempty" jsonschema:"basic keycode name such as KC_A or KC_LCTL, for type=tap/down/up"`
	DelayMS int    `json:"delay_ms,omitempty" jsonschema:"pause in milliseconds, for type=delay"`
}

// MacroCount returns how many macro slots the firmware provides.
func (c *Client) MacroCount(ctx context.Context) (uint8, error) {
	resp, err := c.command(ctx, CmdMacroGetCount)
	if err != nil {
		return 0, err
	}
	if err := need(resp, 2, "macro count"); err != nil {
		return 0, err
	}
	return resp[1], nil
}

// MacroBufferSize returns the total bytes shared by all macros.
func (c *Client) MacroBufferSize(ctx context.Context) (uint16, error) {
	resp, err := c.command(ctx, CmdMacroGetBufferSize)
	if err != nil {
		return 0, err
	}
	if err := need(resp, 3, "macro buffer size"); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(resp[1:3]), nil
}

// ResetMacros clears every macro slot.
func (c *Client) ResetMacros(ctx context.Context) error {
	_, err := c.command(ctx, CmdMacroReset)
	return err
}

// ReadMacroBuffer reads the entire shared macro buffer.
func (c *Client) ReadMacroBuffer(ctx context.Context) ([]byte, error) {
	size, err := c.MacroBufferSize(ctx)
	if err != nil {
		return nil, err
	}

	buf := make([]byte, 0, size)
	for read := 0; read < int(size); {
		chunk := min(MaxPayload, int(size)-read)
		resp, err := c.command(ctx, CmdMacroGetBuffer,
			byte(read>>8), byte(read), byte(chunk))
		if err != nil {
			return nil, fmt.Errorf("reading macro buffer at offset %d: %w", read, err)
		}
		if err := need(resp, 4+chunk, "macro buffer"); err != nil {
			return nil, err
		}
		buf = append(buf, resp[4:4+chunk]...)
		read += chunk
	}
	return buf, nil
}

// WriteMacroBuffer replaces the entire shared macro buffer. Data shorter than
// the device buffer is zero-padded, which both clears stale macros and leaves
// the final byte NUL — the firmware refuses to replay a buffer whose last byte
// is non-zero, treating it as a torn write.
func (c *Client) WriteMacroBuffer(ctx context.Context, data []byte) error {
	size, err := c.MacroBufferSize(ctx)
	if err != nil {
		return err
	}
	if len(data) > int(size) {
		return fmt.Errorf("macro data is %d bytes but the device buffer holds %d", len(data), size)
	}

	padded := make([]byte, size)
	copy(padded, data)

	// The length byte and two offset bytes share the report with the payload.
	const chunkSize = MaxPayload - 1
	for written := 0; written < len(padded); {
		chunk := min(chunkSize, len(padded)-written)
		args := append([]byte{byte(written >> 8), byte(written), byte(chunk)},
			padded[written:written+chunk]...)
		if _, err := c.command(ctx, CmdMacroSetBuffer, args...); err != nil {
			return fmt.Errorf("writing macro buffer at offset %d: %w", written, err)
		}
		written += chunk
	}
	return nil
}

// ReadMacros returns the decoded contents of every macro slot.
func (c *Client) ReadMacros(ctx context.Context) ([][]Action, error) {
	count, err := c.MacroCount(ctx)
	if err != nil {
		return nil, err
	}
	buf, err := c.ReadMacroBuffer(ctx)
	if err != nil {
		return nil, err
	}
	return SplitMacros(buf, int(count))
}

// WriteMacros replaces every macro slot. Passing fewer entries than the device
// has slots clears the remainder.
func (c *Client) WriteMacros(ctx context.Context, macros [][]Action) error {
	count, err := c.MacroCount(ctx)
	if err != nil {
		return err
	}
	if len(macros) > int(count) {
		return fmt.Errorf("got %d macros but the keyboard has %d slots", len(macros), count)
	}

	var buf bytes.Buffer
	for i, actions := range macros {
		encoded, err := EncodeMacro(actions)
		if err != nil {
			return fmt.Errorf("encoding macro %d: %w", i, err)
		}
		buf.Write(encoded)
		buf.WriteByte(0)
	}
	// Unused slots still need their terminators so slot indices stay stable.
	for i := len(macros); i < int(count); i++ {
		buf.WriteByte(0)
	}
	return c.WriteMacroBuffer(ctx, buf.Bytes())
}

// SplitMacros divides a raw macro buffer into count NUL-terminated slots and
// decodes each one.
func SplitMacros(buf []byte, count int) ([][]Action, error) {
	macros := make([][]Action, 0, count)
	offset := 0
	for i := 0; i < count; i++ {
		if offset >= len(buf) {
			macros = append(macros, []Action{})
			continue
		}
		end := bytes.IndexByte(buf[offset:], 0)
		if end < 0 {
			return nil, fmt.Errorf("macro %d is not NUL-terminated within the buffer", i)
		}
		actions, err := DecodeMacro(buf[offset : offset+end])
		if err != nil {
			return nil, fmt.Errorf("decoding macro %d: %w", i, err)
		}
		macros = append(macros, actions)
		offset += end + 1
	}
	return macros, nil
}

// DecodeMacro turns one macro's raw bytes into actions. Runs of literal
// characters are coalesced into a single text action.
func DecodeMacro(raw []byte) ([]Action, error) {
	// Non-nil so an empty macro serializes as [] rather than null.
	actions := []Action{}
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			actions = append(actions, Action{Type: ActionText, Text: text.String()})
			text.Reset()
		}
	}

	for i := 0; i < len(raw); {
		if raw[i] != escapePrefix {
			text.WriteByte(raw[i])
			i++
			continue
		}

		flush()
		if i+1 >= len(raw) {
			return nil, fmt.Errorf("macro ends with a dangling escape prefix at byte %d", i)
		}
		kind := raw[i+1]

		if kind == escapeDelay {
			delay, next, err := decodeDelay(raw, i+2)
			if err != nil {
				return nil, err
			}
			actions = append(actions, Action{Type: ActionDelay, DelayMS: delay})
			i = next
			continue
		}

		actionType, ok := escapeActionTypes[kind]
		if !ok {
			return nil, fmt.Errorf("unknown macro escape 0x%02X at byte %d", kind, i+1)
		}
		if i+2 >= len(raw) {
			return nil, fmt.Errorf("macro %s escape at byte %d is missing its keycode", actionType, i)
		}
		actions = append(actions, Action{Type: actionType, Key: KeycodeName(uint16(raw[i+2]))})
		i += 3
	}

	flush()
	return actions, nil
}

var escapeActionTypes = map[byte]string{
	escapeTap:  ActionTap,
	escapeDown: ActionDown,
	escapeUp:   ActionUp,
}

// decodeDelay reads the ASCII digits of a delay starting at i and returns the
// millisecond value plus the index just past the terminator.
func decodeDelay(raw []byte, i int) (ms int, next int, err error) {
	start := i
	for i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
		i++
	}
	if i == start {
		return 0, 0, fmt.Errorf("macro delay at byte %d has no digits", start)
	}
	ms, err = strconv.Atoi(string(raw[start:i]))
	if err != nil {
		return 0, 0, fmt.Errorf("macro delay at byte %d: %w", start, err)
	}
	// The firmware consumes one non-digit terminator, if present.
	if i < len(raw) {
		i++
	}
	return ms, i, nil
}

// EncodeMacro serializes actions into the firmware's macro format. The returned
// bytes carry no trailing NUL; the caller adds slot terminators.
func EncodeMacro(actions []Action) ([]byte, error) {
	var buf bytes.Buffer
	for i, a := range actions {
		if err := encodeAction(&buf, a); err != nil {
			return nil, fmt.Errorf("action %d (%s): %w", i, a.Type, err)
		}
	}
	return buf.Bytes(), nil
}

func encodeAction(buf *bytes.Buffer, a Action) error {
	switch a.Type {
	case ActionText:
		return encodeText(buf, a.Text)

	case ActionTap, ActionDown, ActionUp:
		keycode, err := ParseKeycode(a.Key)
		if err != nil {
			return err
		}
		if keycode > 0xFF {
			return fmt.Errorf("keycode %s (0x%04X) does not fit in a macro; macros carry basic keycodes only", a.Key, keycode)
		}
		buf.Write([]byte{escapePrefix, actionEscapes[a.Type], byte(keycode)})
		return nil

	case ActionDelay:
		if a.DelayMS < 0 {
			return fmt.Errorf("delay of %d ms is negative", a.DelayMS)
		}
		buf.Write([]byte{escapePrefix, escapeDelay})
		buf.WriteString(strconv.Itoa(a.DelayMS))
		buf.WriteByte(delayTerminator)
		return nil

	default:
		return fmt.Errorf("unknown action type %q", a.Type)
	}
}

var actionEscapes = map[string]byte{
	ActionTap:  escapeTap,
	ActionDown: escapeDown,
	ActionUp:   escapeUp,
}

// encodeText validates that text survives the wire format. Only printable
// ASCII plus tab and newline replay correctly, and NUL or the escape prefix
// would corrupt the buffer.
func encodeText(buf *bytes.Buffer, text string) error {
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case ch == 0:
			return fmt.Errorf("text contains a NUL byte at index %d, which would truncate the macro", i)
		case ch == escapePrefix:
			return fmt.Errorf("text contains byte 0x01 at index %d, which is the macro escape prefix", i)
		case ch == '\t' || ch == '\n':
		case ch < 0x20 || ch > 0x7E:
			return fmt.Errorf("text contains non-ASCII byte 0x%02X at index %d; macros replay ASCII only", ch, i)
		}
		buf.WriteByte(ch)
	}
	return nil
}
