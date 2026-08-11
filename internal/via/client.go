package via

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
)

// ErrUnhandled reports that the firmware does not implement the requested
// command, channel, or value. Boards compile out features they lack, so this is
// an expected answer rather than a fault.
var ErrUnhandled = errors.New("command not supported by this firmware")

// errDesync marks a reply that carried someone else's command. It is matched
// with errors.Is rather than compared, so the message can stay specific.
var errDesync = errors.New("VIA response out of step")

// Transport carries a single VIA request/response exchange.
type Transport interface {
	Transact(ctx context.Context, req []byte) ([]byte, error)
}

// Drainer is implemented by transports that can discard buffered responses
// without issuing a request. VIA has no sequence numbers, so a reply that
// arrives after its caller gave up is indistinguishable from the next reply;
// discarding what is queued is the only way back into step.
//
// It is optional: a Transport without it simply cannot self-heal.
type Drainer interface {
	// Drain discards every buffered response and reports how many it dropped.
	Drain(ctx context.Context) int
}

// Client issues typed VIA commands over a Transport.
type Client struct {
	t Transport
}

// NewClient returns a Client that talks over t.
func NewClient(t Transport) *Client { return &Client{t: t} }

// command sends cmd with args and returns the response report, having verified
// that the firmware echoed the command back.
//
// A mismatched echo means the read queue is one or more responses behind:
// an earlier exchange was abandoned after the firmware had already replied, so
// every read since has returned the previous answer. Left alone this never
// heals, because each new request only pushes the queue along. When the
// transport can drain, the buffered replies are discarded and the command is
// retried once, which restores step for the rest of the connection's life.
func (c *Client) command(ctx context.Context, cmd byte, args ...byte) ([]byte, error) {
	req := make([]byte, 0, 1+len(args))
	req = append(req, cmd)
	req = append(req, args...)

	resp, err := c.exchange(ctx, cmd, req)
	if !errors.Is(err, errDesync) {
		return resp, err
	}

	drainer, ok := c.t.(Drainer)
	if !ok {
		return nil, err
	}
	drainer.Drain(ctx)
	return c.exchange(ctx, cmd, req)
}

// exchange performs one request/response round trip and validates the reply.
func (c *Client) exchange(ctx context.Context, cmd byte, req []byte) ([]byte, error) {
	resp, err := c.t.Transact(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(resp) == 0 {
		return nil, errors.New("empty VIA response")
	}
	if resp[0] == CmdUnhandled {
		return nil, ErrUnhandled
	}
	if resp[0] != cmd {
		return nil, fmt.Errorf("%w: echoed command 0x%02X, want 0x%02X", errDesync, resp[0], cmd)
	}
	return resp, nil
}

// need verifies a response is long enough before slicing it.
func need(resp []byte, n int, what string) error {
	if len(resp) < n {
		return fmt.Errorf("VIA response for %s is %d bytes, need at least %d", what, len(resp), n)
	}
	return nil
}

// ProtocolVersion returns the VIA protocol revision the firmware implements.
func (c *Client) ProtocolVersion(ctx context.Context) (uint16, error) {
	resp, err := c.command(ctx, CmdGetProtocolVersion)
	if err != nil {
		return 0, err
	}
	if err := need(resp, 3, "protocol version"); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(resp[1:3]), nil
}

// keyboardValue reads a keyboard value and returns the payload that follows the
// command and value identifiers.
func (c *Client) keyboardValue(ctx context.Context, id byte) ([]byte, error) {
	resp, err := c.command(ctx, CmdGetKeyboardValue, id)
	if err != nil {
		return nil, err
	}
	if err := need(resp, 2, "keyboard value"); err != nil {
		return nil, err
	}
	return resp[2:], nil
}

// keyboardUint32 reads a keyboard value carried as a big-endian uint32.
func (c *Client) keyboardUint32(ctx context.Context, id byte, what string) (uint32, error) {
	payload, err := c.keyboardValue(ctx, id)
	if err != nil {
		return 0, err
	}
	if err := need(payload, 4, what); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(payload[:4]), nil
}

// Uptime returns milliseconds since the keyboard last booted.
func (c *Client) Uptime(ctx context.Context) (uint32, error) {
	return c.keyboardUint32(ctx, ValUptime, "uptime")
}

// FirmwareVersion returns the firmware version word reported by the keyboard.
func (c *Client) FirmwareVersion(ctx context.Context) (uint32, error) {
	return c.keyboardUint32(ctx, ValFirmwareVersion, "firmware version")
}

// LayoutOptions returns the packed layout-option bits, which select between
// physical layout variants such as ANSI and ISO.
func (c *Client) LayoutOptions(ctx context.Context) (uint32, error) {
	return c.keyboardUint32(ctx, ValLayoutOptions, "layout options")
}

// SwitchMatrixState returns the live matrix bitmap, one bit per switch, packed
// row by row. It is primarily a wiring diagnostic.
func (c *Client) SwitchMatrixState(ctx context.Context) ([]byte, error) {
	return c.keyboardValue(ctx, ValSwitchMatrixState)
}

// LayerCount returns how many dynamic keymap layers the firmware stores.
func (c *Client) LayerCount(ctx context.Context) (uint8, error) {
	resp, err := c.command(ctx, CmdDynamicKeymapLayerCount)
	if err != nil {
		return 0, err
	}
	if err := need(resp, 2, "layer count"); err != nil {
		return 0, err
	}
	return resp[1], nil
}

// CustomGet reads n bytes from a lighting or keyboard-specific custom value.
func (c *Client) CustomGet(ctx context.Context, channel, value byte, n int) ([]byte, error) {
	if n < 1 || n > MaxPayload {
		return nil, fmt.Errorf("custom value read of %d bytes is outside 1..%d", n, MaxPayload)
	}
	args := make([]byte, 2+n)
	args[0] = channel
	args[1] = value
	resp, err := c.command(ctx, CmdCustomGetValue, args...)
	if err != nil {
		return nil, err
	}
	if err := need(resp, 3+n, "custom value"); err != nil {
		return nil, err
	}
	return resp[3 : 3+n], nil
}

// CustomSet writes a lighting or keyboard-specific custom value. The write is
// volatile until CustomSave persists it.
func (c *Client) CustomSet(ctx context.Context, channel, value byte, data ...byte) error {
	if len(data) == 0 || len(data) > MaxPayload {
		return fmt.Errorf("custom value write of %d bytes is outside 1..%d", len(data), MaxPayload)
	}
	args := append([]byte{channel, value}, data...)
	_, err := c.command(ctx, CmdCustomSetValue, args...)
	return err
}

// CustomSave commits a channel's pending values to persistent storage.
func (c *Client) CustomSave(ctx context.Context, channel byte) error {
	_, err := c.command(ctx, CmdCustomSave, channel)
	return err
}

// EEPROMReset restores the keyboard to its factory defaults, discarding every
// stored keymap, macro, and lighting setting.
func (c *Client) EEPROMReset(ctx context.Context) error {
	_, err := c.command(ctx, CmdEEPROMReset)
	return err
}
