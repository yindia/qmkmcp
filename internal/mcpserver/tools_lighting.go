package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yindia/qmkmcp/internal/via"
)

// effectIndexNote explains why effect numbers carry no names. The set of
// animations a board ships is chosen at compile time, so index 5 means
// different things on different firmware.
const effectIndexNote = "Effect numbers are firmware-specific: each board compiles in its own " +
	"subset of animations, so there is no fixed name-to-number mapping. Effect 0 is always " +
	"'all LEDs off' and effect 1 is always a solid color. To find others, step through indices " +
	"and ask the user what they see."

type getLightingOutput struct {
	via.State
	SupportsColor bool   `json:"supports_color"`
	SupportsSpeed bool   `json:"supports_speed"`
	Note          string `json:"note"`
}

type setLightingInput struct {
	Brightness *uint8 `json:"brightness,omitempty" jsonschema:"LED brightness from 0 (off) to 255 (maximum)"`
	Effect     *uint8 `json:"effect,omitempty" jsonschema:"animation index; 0 turns lighting off and 1 is a solid color"`
	Speed      *uint8 `json:"speed,omitempty" jsonschema:"animation speed from 0 (slowest) to 255 (fastest)"`
	Hue        *uint8 `json:"hue,omitempty" jsonschema:"color hue from 0 to 255 around the color wheel; 0 red, 85 green, 170 blue"`
	Saturation *uint8 `json:"saturation,omitempty" jsonschema:"color saturation from 0 (white) to 255 (fully saturated)"`
}

type setLightingOutput struct {
	Applied via.State `json:"applied"`
	Note    string    `json:"note"`
}

func (s *Server) registerLightingTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_get_lighting",
		Description: "Read the keyboard's current backlight settings: brightness, animation " +
			"effect index, animation speed, and color. " + effectIndexNote,
		Annotations: readOnly("Read lighting"),
	}, s.handleGetLighting)

	if !s.cfg.AllowWrite {
		return
	}

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_set_lighting",
		Description: "Change the keyboard's backlight and save it to the keyboard. Every " +
			"field is optional; omitted settings are left alone. " + effectIndexNote,
		Annotations: mutating("Set lighting", false),
	}, s.handleSetLighting)
}

func (s *Server) handleGetLighting(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, getLightingOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	lighting, err := s.resolveLighting(ctx)
	if err != nil {
		return nil, getLightingOutput{}, err
	}
	state, err := s.client.GetLighting(ctx, lighting)
	if err != nil {
		return nil, getLightingOutput{}, err
	}

	return nil, getLightingOutput{
		State:         state,
		SupportsColor: lighting.HasColor,
		SupportsSpeed: lighting.HasSpeed,
		Note:          effectIndexNote,
	}, nil
}

func (s *Server) handleSetLighting(ctx context.Context, _ *mcp.CallToolRequest, in setLightingInput) (*mcp.CallToolResult, setLightingOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	if in == (setLightingInput{}) {
		return nil, setLightingOutput{}, fmt.Errorf("no lighting settings given: set at least one of brightness, effect, speed, hue, or saturation")
	}

	lighting, err := s.resolveLighting(ctx)
	if err != nil {
		return nil, setLightingOutput{}, err
	}

	update := via.Update{
		Brightness: in.Brightness,
		Effect:     in.Effect,
		Speed:      in.Speed,
		Hue:        in.Hue,
		Saturation: in.Saturation,
	}
	if err := s.client.SetLighting(ctx, lighting, update); err != nil {
		return nil, setLightingOutput{}, err
	}

	// Read back so the caller sees what the keyboard actually accepted rather
	// than what was requested.
	state, err := s.client.GetLighting(ctx, lighting)
	if err != nil {
		return nil, setLightingOutput{}, fmt.Errorf("settings were applied but could not be read back: %w", err)
	}
	return nil, setLightingOutput{Applied: state, Note: effectIndexNote}, nil
}
