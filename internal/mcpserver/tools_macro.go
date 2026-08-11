package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yindia/qmkmcp/internal/via"
)

// macroFormat documents the action list in tool descriptions.
const macroFormat = `A macro is an ordered list of actions:
  {"type":"text","text":"hello"}        types literal ASCII text
  {"type":"tap","key":"KC_ENTER"}       taps one key
  {"type":"down","key":"KC_LEFT_CTRL"}  holds a key down
  {"type":"up","key":"KC_LEFT_CTRL"}    releases a held key
  {"type":"delay","delay_ms":250}       pauses
Every "down" should have a matching "up", or the key stays held after the macro ends. ` +
	"Macros carry basic keycodes only, so MO(1)-style helpers are not allowed here. " +
	"All macros share one byte buffer; see macro_buffer_bytes in qmk_device_info for its size."

type getMacrosOutput struct {
	Macros     [][]via.Action `json:"macros"`
	Slots      int            `json:"slots"`
	BufferSize int            `json:"buffer_bytes"`
	BufferUsed int            `json:"buffer_bytes_used"`
	Note       string         `json:"note"`
}

type setMacroInput struct {
	Slot    int          `json:"slot" jsonschema:"macro slot index, starting at 0"`
	Actions []via.Action `json:"actions" jsonschema:"the ordered actions this macro performs; an empty list clears the slot"`
}

type setMacroOutput struct {
	Slot       int            `json:"slot"`
	Macros     [][]via.Action `json:"macros"`
	BufferUsed int            `json:"buffer_bytes_used"`
	BufferSize int            `json:"buffer_bytes"`
}

func (s *Server) registerMacroTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_get_macros",
		Description: "Read every macro stored on the keyboard, decoded into readable actions. " +
			macroFormat,
		Annotations: readOnly("Read macros"),
	}, s.handleGetMacros)

	if !s.cfg.AllowWrite {
		return
	}

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_set_macro",
		Description: "Replace the contents of one macro slot. Other slots are preserved. " +
			"Storing a macro does not bind it to a key: assign MACRO0-style keycodes separately, " +
			"or use the key the firmware already maps to that slot. " + macroFormat,
		Annotations: mutating("Set a macro", true),
	}, s.handleSetMacro)

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_reset_macros",
		Description: "Erase every macro on the keyboard. This cannot be undone. " +
			"Confirm with the user first.",
		Annotations: mutating("Erase all macros", true),
	}, s.handleResetMacros)
}

func (s *Server) handleGetMacros(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, getMacrosOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	macros, bufferSize, err := s.readMacros(ctx)
	if err != nil {
		return nil, getMacrosOutput{}, err
	}
	used, err := encodedSize(macros)
	if err != nil {
		return nil, getMacrosOutput{}, err
	}

	return nil, getMacrosOutput{
		Macros:     macros,
		Slots:      len(macros),
		BufferSize: bufferSize,
		BufferUsed: used,
		Note:       macroFormat,
	}, nil
}

func (s *Server) handleSetMacro(ctx context.Context, _ *mcp.CallToolRequest, in setMacroInput) (*mcp.CallToolResult, setMacroOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	// Validate before touching the keyboard so a bad action list cannot leave
	// the shared buffer half-written.
	if _, err := via.EncodeMacro(in.Actions); err != nil {
		return nil, setMacroOutput{}, err
	}

	macros, bufferSize, err := s.readMacros(ctx)
	if err != nil {
		return nil, setMacroOutput{}, err
	}
	if in.Slot < 0 || in.Slot >= len(macros) {
		return nil, setMacroOutput{}, fmt.Errorf(
			"macro slot %d does not exist; this keyboard has %d slots (0 to %d)",
			in.Slot, len(macros), len(macros)-1)
	}

	// Macros share one buffer, so rewriting a slot means rewriting all of them.
	updated := make([][]via.Action, len(macros))
	copy(updated, macros)
	updated[in.Slot] = in.Actions

	used, err := encodedSize(updated)
	if err != nil {
		return nil, setMacroOutput{}, err
	}
	if used > bufferSize {
		return nil, setMacroOutput{}, fmt.Errorf(
			"the macros would need %d bytes but the keyboard's shared buffer holds %d; shorten this macro or clear another slot",
			used, bufferSize)
	}

	if err := s.client.WriteMacros(ctx, updated); err != nil {
		return nil, setMacroOutput{}, err
	}

	// Read back so a truncated or rejected write is reported as a failure.
	stored, _, err := s.readMacros(ctx)
	if err != nil {
		return nil, setMacroOutput{}, fmt.Errorf("macros were written but could not be read back: %w", err)
	}
	return nil, setMacroOutput{
		Slot:       in.Slot,
		Macros:     stored,
		BufferUsed: used,
		BufferSize: bufferSize,
	}, nil
}

func (s *Server) handleResetMacros(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, statusOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	if err := s.client.ResetMacros(ctx); err != nil {
		return nil, statusOutput{}, err
	}
	return nil, statusOutput{Status: "Every macro slot was erased."}, nil
}

func (s *Server) readMacros(ctx context.Context) ([][]via.Action, int, error) {
	macros, err := s.client.ReadMacros(ctx)
	if err != nil {
		return nil, 0, err
	}
	size, err := s.client.MacroBufferSize(ctx)
	if err != nil {
		return nil, 0, err
	}
	return macros, int(size), nil
}

// encodedSize reports how many bytes a set of macros occupies on the device,
// counting the NUL terminator each slot needs.
func encodedSize(macros [][]via.Action) (int, error) {
	total := 0
	for i, actions := range macros {
		encoded, err := via.EncodeMacro(actions)
		if err != nil {
			return 0, fmt.Errorf("macro %d: %w", i, err)
		}
		total += len(encoded) + 1
	}
	return total, nil
}
