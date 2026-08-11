package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yindia/qmkmcp/internal/via"
)

// keycodeSyntax is repeated in tool descriptions so the caller knows what
// spellings the keycode parser accepts.
const keycodeSyntax = "Keycodes accept QMK names (KC_A, KC_LEFT_CTRL, KC_MUTE), layer helpers " +
	"(MO(1), TO(2), TG(1), DF(0), OSL(1), TT(1), LT(1,KC_SPACE)), modifier wrappers " +
	"(LCTL(KC_A), MT(LCTL,KC_ESC)), or raw numbers (0x0004). Use qmk_list_keycodes to browse names."

type getKeymapInput struct {
	Layer int `json:"layer" jsonschema:"layer index to read, starting at 0"`
	Rows  int `json:"rows,omitempty" jsonschema:"override the configured matrix row count"`
	Cols  int `json:"cols,omitempty" jsonschema:"override the configured matrix column count"`
}

type getKeymapOutput struct {
	Layer int        `json:"layer"`
	Rows  int        `json:"rows"`
	Cols  int        `json:"cols"`
	Keys  [][]string `json:"keys"`
	Note  string     `json:"note"`
}

type getKeycodeInput struct {
	Layer int `json:"layer" jsonschema:"layer index, starting at 0"`
	Row   int `json:"row" jsonschema:"matrix row, starting at 0"`
	Col   int `json:"col" jsonschema:"matrix column, starting at 0"`
}

type keycodeOutput struct {
	Layer   int    `json:"layer"`
	Row     int    `json:"row"`
	Col     int    `json:"col"`
	Keycode string `json:"keycode"`
	Raw     string `json:"raw"`
}

type setKeymapInput struct {
	Layer int        `json:"layer" jsonschema:"layer index to overwrite, starting at 0"`
	Keys  [][]string `json:"keys" jsonschema:"rows of keycodes, in the same shape qmk_get_keymap returns"`
}

type copyLayerInput struct {
	From int `json:"from" jsonschema:"layer index to copy from"`
	To   int `json:"to" jsonschema:"layer index to overwrite"`
	Rows int `json:"rows,omitempty" jsonschema:"override the configured matrix row count"`
	Cols int `json:"cols,omitempty" jsonschema:"override the configured matrix column count"`
}

type layerWriteOutput struct {
	Layer int    `json:"layer"`
	Rows  int    `json:"rows"`
	Cols  int    `json:"cols"`
	Keys  int    `json:"keys_written"`
	Note  string `json:"note"`
}

type setKeycodeInput struct {
	Layer   int    `json:"layer" jsonschema:"layer index, starting at 0"`
	Row     int    `json:"row" jsonschema:"matrix row, starting at 0"`
	Col     int    `json:"col" jsonschema:"matrix column, starting at 0"`
	Keycode string `json:"keycode" jsonschema:"the keycode to assign, such as KC_A or MO(1)"`
}

type listKeycodesInput struct {
	Filter string `json:"filter,omitempty" jsonschema:"case-insensitive substring to match against keycode names and labels"`
}

type listKeycodesOutput struct {
	Keycodes []via.KeycodeInfo `json:"keycodes"`
	Total    int               `json:"total"`
	Note     string            `json:"note"`
}

func (s *Server) registerKeymapTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_get_keymap",
		Description: "Read every keycode on one layer, as a grid of matrix rows. Positions the " +
			"physical keyboard does not populate read as KC_NO. " +
			"VIA does not report matrix geometry, so this uses the server's configured rows and columns.",
		Annotations: readOnly("Read layer keymap"),
	}, s.handleGetKeymap)

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_get_keycode",
		Description: "Read the keycode at one matrix position on one layer. Use " +
			"qmk_switch_matrix to discover a key's row and column.",
		Annotations: readOnly("Read one keycode"),
	}, s.handleGetKeycode)

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_list_keycodes",
		Description: "Browse the QMK basic keycodes this server understands, optionally " +
			"filtered by substring. " + keycodeSyntax,
		Annotations: readOnly("List keycodes"),
	}, s.handleListKeycodes)

	if !s.cfg.AllowWrite {
		return
	}

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_set_keycode",
		Description: "Remap one key on one layer. The change is written to the keyboard " +
			"immediately and survives a reboot. " + keycodeSyntax + " " +
			"Take care on layer 0: remapping a key the user needs to type can be hard to undo.",
		Annotations: mutating("Remap a key", true),
	}, s.handleSetKeycode)

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_set_keymap",
		Description: "Replace every key on one layer in a single call, taking the same grid " +
			"shape qmk_get_keymap returns. Prefer this over repeated qmk_set_keycode calls " +
			"when changing more than a few keys: it writes the layer in a handful of reports " +
			"instead of one per key. " + keycodeSyntax,
		Annotations: mutating("Replace a layer", true),
	}, s.handleSetKeymap)

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_copy_layer",
		Description: "Copy every key from one layer onto another, overwriting the destination. " +
			"Useful for giving a second layer the same starting point before customizing it, " +
			"or for reclaiming a layer that duplicates another.",
		Annotations: mutating("Copy a layer", true),
	}, s.handleCopyLayer)

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_reset_keymap",
		Description: "Discard all custom key mappings on every layer and restore the keymap " +
			"built into the firmware. This cannot be undone. Confirm with the user first.",
		Annotations: mutating("Reset keymap", true),
	}, s.handleResetKeymap)
}

func (s *Server) handleGetKeymap(ctx context.Context, _ *mcp.CallToolRequest, in getKeymapInput) (*mcp.CallToolResult, getKeymapOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	layer, err := toUint8("layer", in.Layer)
	if err != nil {
		return nil, getKeymapOutput{}, err
	}

	rows, cols := s.cfg.MatrixRows, s.cfg.MatrixCols
	if in.Rows > 0 {
		rows = in.Rows
	}
	if in.Cols > 0 {
		cols = in.Cols
	}

	if err := s.checkLayer(ctx, layer); err != nil {
		return nil, getKeymapOutput{}, err
	}

	keycodes, err := s.client.ReadLayer(ctx, layer, rows, cols)
	if err != nil {
		return nil, getKeymapOutput{}, err
	}

	grid := make([][]string, rows)
	for row := range grid {
		grid[row] = make([]string, cols)
		for col := range grid[row] {
			grid[row][col] = via.KeycodeName(keycodes[row*cols+col])
		}
	}

	return nil, getKeymapOutput{
		Layer: in.Layer,
		Rows:  rows,
		Cols:  cols,
		Keys:  grid,
		Note: fmt.Sprintf("Read as a %dx%d matrix. If the grid looks misaligned, the real "+
			"geometry differs; pass rows and cols explicitly.", rows, cols),
	}, nil
}

func (s *Server) handleSetKeymap(ctx context.Context, _ *mcp.CallToolRequest, in setKeymapInput) (*mcp.CallToolResult, layerWriteOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	layer, err := toUint8("layer", in.Layer)
	if err != nil {
		return nil, layerWriteOutput{}, err
	}
	if len(in.Keys) == 0 {
		return nil, layerWriteOutput{}, errors.New("keys is empty; supply the full layer grid")
	}

	// The grid defines its own geometry, but a ragged one would silently write
	// keycodes to the wrong positions, so every row must be the same width.
	rows, cols := len(in.Keys), len(in.Keys[0])
	for i, row := range in.Keys {
		if len(row) != cols {
			return nil, layerWriteOutput{}, fmt.Errorf(
				"row %d has %d keys but row 0 has %d; every row must be the same width", i, len(row), cols)
		}
	}

	// Parse the whole grid before writing anything: a failure halfway through
	// would leave the layer half-old and half-new.
	keycodes := make([]uint16, 0, rows*cols)
	for r, row := range in.Keys {
		for c, name := range row {
			kc, err := via.ParseKeycode(name)
			if err != nil {
				return nil, layerWriteOutput{}, fmt.Errorf("row %d col %d: %w", r, c, err)
			}
			keycodes = append(keycodes, kc)
		}
	}

	if err := s.checkLayer(ctx, layer); err != nil {
		return nil, layerWriteOutput{}, err
	}
	if err := s.client.WriteLayer(ctx, layer, rows, cols, keycodes); err != nil {
		return nil, layerWriteOutput{}, err
	}

	return nil, layerWriteOutput{
		Layer: in.Layer,
		Rows:  rows,
		Cols:  cols,
		Keys:  len(keycodes),
		Note:  fmt.Sprintf("Layer %d replaced with a %dx%d grid.", in.Layer, rows, cols),
	}, nil
}

func (s *Server) handleCopyLayer(ctx context.Context, _ *mcp.CallToolRequest, in copyLayerInput) (*mcp.CallToolResult, layerWriteOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	from, err := toUint8("from", in.From)
	if err != nil {
		return nil, layerWriteOutput{}, err
	}
	to, err := toUint8("to", in.To)
	if err != nil {
		return nil, layerWriteOutput{}, err
	}

	rows, cols := s.cfg.MatrixRows, s.cfg.MatrixCols
	if in.Rows > 0 {
		rows = in.Rows
	}
	if in.Cols > 0 {
		cols = in.Cols
	}

	if err := s.checkLayer(ctx, from); err != nil {
		return nil, layerWriteOutput{}, err
	}
	if err := s.checkLayer(ctx, to); err != nil {
		return nil, layerWriteOutput{}, err
	}
	if err := s.client.CopyLayer(ctx, from, to, rows, cols); err != nil {
		return nil, layerWriteOutput{}, err
	}

	return nil, layerWriteOutput{
		Layer: in.To,
		Rows:  rows,
		Cols:  cols,
		Keys:  rows * cols,
		Note: fmt.Sprintf("Layer %d now matches layer %d, copied as a %dx%d matrix. "+
			"If the geometry is wrong the copy is still faithful, since both layers "+
			"use the same shape.", in.To, in.From, rows, cols),
	}, nil
}

func (s *Server) handleGetKeycode(ctx context.Context, _ *mcp.CallToolRequest, in getKeycodeInput) (*mcp.CallToolResult, keycodeOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	layer, row, col, err := toPosition(in.Layer, in.Row, in.Col)
	if err != nil {
		return nil, keycodeOutput{}, err
	}
	if err := s.checkLayer(ctx, layer); err != nil {
		return nil, keycodeOutput{}, err
	}

	keycode, err := s.client.GetKeycode(ctx, layer, row, col)
	if err != nil {
		return nil, keycodeOutput{}, err
	}
	return nil, keycodeOutput{
		Layer:   in.Layer,
		Row:     in.Row,
		Col:     in.Col,
		Keycode: via.KeycodeName(keycode),
		Raw:     fmt.Sprintf("0x%04X", keycode),
	}, nil
}

func (s *Server) handleSetKeycode(ctx context.Context, _ *mcp.CallToolRequest, in setKeycodeInput) (*mcp.CallToolResult, keycodeOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	layer, row, col, err := toPosition(in.Layer, in.Row, in.Col)
	if err != nil {
		return nil, keycodeOutput{}, err
	}
	keycode, err := via.ParseKeycode(in.Keycode)
	if err != nil {
		return nil, keycodeOutput{}, err
	}
	if err := s.checkLayer(ctx, layer); err != nil {
		return nil, keycodeOutput{}, err
	}

	if err := s.client.SetKeycode(ctx, layer, row, col, keycode); err != nil {
		return nil, keycodeOutput{}, err
	}

	// Read back so a silently rejected write cannot be reported as success.
	written, err := s.client.GetKeycode(ctx, layer, row, col)
	if err != nil {
		return nil, keycodeOutput{}, fmt.Errorf("keycode was written but could not be read back: %w", err)
	}
	if written != keycode {
		return nil, keycodeOutput{}, fmt.Errorf(
			"keyboard stored 0x%04X (%s) instead of the requested 0x%04X (%s)",
			written, via.KeycodeName(written), keycode, via.KeycodeName(keycode))
	}

	return nil, keycodeOutput{
		Layer:   in.Layer,
		Row:     in.Row,
		Col:     in.Col,
		Keycode: via.KeycodeName(written),
		Raw:     fmt.Sprintf("0x%04X", written),
	}, nil
}

func (s *Server) handleResetKeymap(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, statusOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	if err := s.client.ResetKeymap(ctx); err != nil {
		return nil, statusOutput{}, err
	}
	return nil, statusOutput{Status: "Every layer was restored to the firmware's built-in keymap."}, nil
}

func (s *Server) handleListKeycodes(_ context.Context, _ *mcp.CallToolRequest, in listKeycodesInput) (*mcp.CallToolResult, listKeycodesOutput, error) {
	all := via.BasicKeycodes()
	if in.Filter == "" {
		return nil, listKeycodesOutput{Keycodes: all, Total: len(all), Note: keycodeSyntax}, nil
	}

	filter := strings.ToUpper(in.Filter)
	matched := make([]via.KeycodeInfo, 0, 16)
	for _, kc := range all {
		if strings.Contains(strings.ToUpper(kc.Name), filter) ||
			strings.Contains(strings.ToUpper(kc.Label), filter) {
			matched = append(matched, kc)
		}
	}
	return nil, listKeycodesOutput{Keycodes: matched, Total: len(matched), Note: keycodeSyntax}, nil
}

// checkLayer rejects a layer index the firmware does not have, which otherwise
// reads or writes into a neighbouring layer's storage.
func (s *Server) checkLayer(ctx context.Context, layer uint8) error {
	count, err := s.client.LayerCount(ctx)
	if err != nil {
		// Without a layer count there is nothing to check against; let the
		// command itself succeed or fail.
		return nil
	}
	if layer >= count {
		return fmt.Errorf("layer %d does not exist; this keyboard has %d layers (0 to %d)",
			layer, count, count-1)
	}
	return nil
}

func toPosition(layer, row, col int) (uint8, uint8, uint8, error) {
	l, err := toUint8("layer", layer)
	if err != nil {
		return 0, 0, 0, err
	}
	r, err := toUint8("row", row)
	if err != nil {
		return 0, 0, 0, err
	}
	c, err := toUint8("col", col)
	if err != nil {
		return 0, 0, 0, err
	}
	return l, r, c, nil
}

func toUint8(name string, v int) (uint8, error) {
	if v < 0 || v > 255 {
		return 0, fmt.Errorf("%s must be between 0 and 255, got %d", name, v)
	}
	return uint8(v), nil
}
