package via

import (
	"context"
	"encoding/binary"
	"fmt"
)

// GetKeycode reads the keycode assigned to one matrix position on one layer.
func (c *Client) GetKeycode(ctx context.Context, layer, row, col uint8) (uint16, error) {
	resp, err := c.command(ctx, CmdDynamicKeymapGetKeycode, layer, row, col)
	if err != nil {
		return 0, err
	}
	if err := need(resp, 6, "keycode"); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(resp[4:6]), nil
}

// SetKeycode assigns a keycode to one matrix position on one layer. The write
// lands in persistent storage immediately.
func (c *Client) SetKeycode(ctx context.Context, layer, row, col uint8, keycode uint16) error {
	_, err := c.command(ctx, CmdDynamicKeymapSetKeycode,
		layer, row, col, byte(keycode>>8), byte(keycode))
	return err
}

// GetEncoder reads the keycode bound to one rotary-encoder direction.
// clockwise selects the direction.
func (c *Client) GetEncoder(ctx context.Context, layer, index uint8, clockwise bool) (uint16, error) {
	resp, err := c.command(ctx, CmdDynamicKeymapGetEncoder, layer, index, boolByte(clockwise))
	if err != nil {
		return 0, err
	}
	if err := need(resp, 6, "encoder keycode"); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(resp[4:6]), nil
}

// SetEncoder binds a keycode to one rotary-encoder direction.
func (c *Client) SetEncoder(ctx context.Context, layer, index uint8, clockwise bool, keycode uint16) error {
	_, err := c.command(ctx, CmdDynamicKeymapSetEncoder,
		layer, index, boolByte(clockwise), byte(keycode>>8), byte(keycode))
	return err
}

// ResetKeymap restores every layer to the keymap compiled into the firmware.
func (c *Client) ResetKeymap(ctx context.Context) error {
	_, err := c.command(ctx, CmdDynamicKeymapReset)
	return err
}

// ReadKeymapBuffer reads size bytes of the raw dynamic keymap starting at
// offset. The keymap is stored as big-endian keycode pairs ordered by layer,
// then row, then column.
func (c *Client) ReadKeymapBuffer(ctx context.Context, offset uint16, size int) ([]byte, error) {
	if size < 1 || size > MaxPayload {
		return nil, fmt.Errorf("keymap read of %d bytes is outside 1..%d", size, MaxPayload)
	}
	resp, err := c.command(ctx, CmdDynamicKeymapGetBuffer,
		byte(offset>>8), byte(offset), byte(size))
	if err != nil {
		return nil, err
	}
	if err := need(resp, 4+size, "keymap buffer"); err != nil {
		return nil, err
	}
	return resp[4 : 4+size], nil
}

// ReadLayer returns every keycode on one layer, ordered row-major.
//
// The VIA protocol carries no matrix geometry, so rows and cols must come from
// the caller's keyboard configuration.
func (c *Client) ReadLayer(ctx context.Context, layer uint8, rows, cols int) ([]uint16, error) {
	if rows < 1 || cols < 1 {
		return nil, fmt.Errorf("matrix must be at least 1x1, got %dx%d", rows, cols)
	}

	const bytesPerKeycode = 2
	layerBytes := rows * cols * bytesPerKeycode
	base := int(layer) * layerBytes

	raw := make([]byte, 0, layerBytes)
	for read := 0; read < layerBytes; {
		// Chunks stay even so a keycode is never split across two reads.
		chunk := min(MaxPayload, layerBytes-read)
		block, err := c.ReadKeymapBuffer(ctx, uint16(base+read), chunk)
		if err != nil {
			return nil, fmt.Errorf("reading layer %d at offset %d: %w", layer, base+read, err)
		}
		raw = append(raw, block...)
		read += chunk
	}

	keycodes := make([]uint16, rows*cols)
	for i := range keycodes {
		keycodes[i] = binary.BigEndian.Uint16(raw[i*bytesPerKeycode:])
	}
	return keycodes, nil
}

// WriteKeymapBuffer writes data into the raw dynamic keymap at offset. Writes
// land in persistent storage immediately.
func (c *Client) WriteKeymapBuffer(ctx context.Context, offset uint16, data []byte) error {
	if len(data) < 1 || len(data) > MaxPayload {
		return fmt.Errorf("keymap write of %d bytes is outside 1..%d", len(data), MaxPayload)
	}
	args := make([]byte, 0, 3+len(data))
	args = append(args, byte(offset>>8), byte(offset), byte(len(data)))
	args = append(args, data...)
	_, err := c.command(ctx, CmdDynamicKeymapSetBuffer, args...)
	return err
}

// WriteLayer replaces every keycode on one layer, in the same row-major order
// ReadLayer returns.
//
// This goes through the buffer command rather than one SetKeycode per key, so a
// full layer costs a handful of reports instead of rows*cols of them.
func (c *Client) WriteLayer(ctx context.Context, layer uint8, rows, cols int, keycodes []uint16) error {
	if rows < 1 || cols < 1 {
		return fmt.Errorf("matrix must be at least 1x1, got %dx%d", rows, cols)
	}
	if len(keycodes) != rows*cols {
		return fmt.Errorf("got %d keycodes for a %dx%d matrix, want %d", len(keycodes), rows, cols, rows*cols)
	}

	const bytesPerKeycode = 2
	raw := make([]byte, len(keycodes)*bytesPerKeycode)
	for i, kc := range keycodes {
		binary.BigEndian.PutUint16(raw[i*bytesPerKeycode:], kc)
	}

	// chunk stays even so a keycode is never split across two writes.
	const chunk = MaxPayload - MaxPayload%bytesPerKeycode
	base := int(layer) * len(raw)
	for written := 0; written < len(raw); {
		size := min(chunk, len(raw)-written)
		if err := c.WriteKeymapBuffer(ctx, uint16(base+written), raw[written:written+size]); err != nil {
			return fmt.Errorf("writing layer %d at offset %d: %w", layer, base+written, err)
		}
		written += size
	}
	return nil
}

// CopyLayer overwrites dst with the contents of src.
func (c *Client) CopyLayer(ctx context.Context, src, dst uint8, rows, cols int) error {
	if src == dst {
		return fmt.Errorf("cannot copy layer %d onto itself", src)
	}
	keycodes, err := c.ReadLayer(ctx, src, rows, cols)
	if err != nil {
		return fmt.Errorf("reading source layer %d: %w", src, err)
	}
	return c.WriteLayer(ctx, dst, rows, cols, keycodes)
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}
