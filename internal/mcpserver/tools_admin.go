package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// statusOutput is the result of an action with nothing to report but success.
type statusOutput struct {
	Status string `json:"status"`
}

type factoryResetInput struct {
	// Confirm is a deliberate speed bump. The tool is destructive enough that
	// it should never fire from a loosely-worded request.
	Confirm bool `json:"confirm" jsonschema:"must be true; set this only after the user has explicitly agreed to erase all keyboard settings"`
}

func (s *Server) registerAdminTools(srv *mcp.Server) {
	if !s.cfg.AllowWrite {
		return
	}

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_factory_reset",
		Description: "Erase all settings stored on the keyboard: every layer's key mappings, " +
			"every macro, and all lighting preferences. This is the most destructive tool here " +
			"and cannot be undone. Ask the user to confirm in their own words before calling it, " +
			"then pass confirm=true.",
		Annotations: mutating("Factory reset keyboard", true),
	}, s.handleFactoryReset)
}

func (s *Server) handleFactoryReset(ctx context.Context, _ *mcp.CallToolRequest, in factoryResetInput) (*mcp.CallToolResult, statusOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	if !in.Confirm {
		return nil, statusOutput{}, errors.New(
			"factory reset was not performed: confirm must be true, and only after the user has explicitly agreed")
	}
	if err := s.client.EEPROMReset(ctx); err != nil {
		return nil, statusOutput{}, err
	}
	return nil, statusOutput{
		Status: "The keyboard was reset to factory defaults. Keymaps, macros, and lighting settings were erased.",
	}, nil
}
