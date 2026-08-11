package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yindia/qmkmcp/internal/device"
	"github.com/yindia/qmkmcp/internal/via"
)

// emptyInput is the argument type for tools that take no parameters.
type emptyInput struct{}

type listDevicesOutput struct {
	Devices []device.Info `json:"devices"`
	Hint    string        `json:"hint,omitempty"`
}

type deviceInfoOutput struct {
	Device          device.Info   `json:"device"`
	ProtocolVersion int           `json:"via_protocol_version"`
	FirmwareVersion string        `json:"firmware_version,omitempty"`
	UptimeMS        uint32        `json:"uptime_ms,omitempty"`
	LayoutOptions   string        `json:"layout_options,omitempty"`
	LayerCount      int           `json:"layer_count"`
	MacroCount      int           `json:"macro_count"`
	MacroBufferSize int           `json:"macro_buffer_bytes"`
	Lighting        *via.Lighting `json:"lighting,omitempty"`
	MatrixRows      int           `json:"configured_matrix_rows"`
	MatrixCols      int           `json:"configured_matrix_cols"`
	WritesEnabled   bool          `json:"writes_enabled"`
	Notes           []string      `json:"notes,omitempty"`
}

type switchMatrixOutput struct {
	PressedKeys []matrixPosition `json:"pressed_keys"`
	RawBitmap   string           `json:"raw_bitmap"`
}

type matrixPosition struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

func (s *Server) registerInfoTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_list_devices",
		Description: "List every attached QMK raw-HID keyboard interface. " +
			"Use this first when a connection fails: an empty list almost always means " +
			"the keyboard is on Bluetooth rather than its USB cable, since the VIA " +
			"endpoint is only exposed over USB.",
		Annotations: readOnly("List keyboards"),
	}, s.handleListDevices)

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_device_info",
		Description: "Report the connected keyboard's identity and capabilities: VIA protocol " +
			"version, firmware version, uptime, layer count, macro capacity, and which " +
			"lighting channel the firmware exposes.",
		Annotations: readOnly("Keyboard info"),
	}, s.handleDeviceInfo)

	mcp.AddTool(srv, &mcp.Tool{
		Name: "qmk_switch_matrix",
		Description: "Read which physical switches are held down right now, as matrix " +
			"row/column positions. Useful for discovering the row/col coordinates of a " +
			"specific key before remapping it: ask the user to hold the key, then call this.",
		Annotations: readOnly("Read pressed keys"),
	}, s.handleSwitchMatrix)
}

func (s *Server) handleListDevices(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, listDevicesOutput, error) {
	devices, err := device.Discover(s.cfg.Filter)
	if err != nil {
		return nil, listDevicesOutput{}, err
	}
	out := listDevicesOutput{Devices: devices}
	if len(devices) == 0 {
		out.Devices = []device.Info{}
		// ExplainEmpty tells a filtered-out keyboard apart from an absent one.
		// Pointing at Bluetooth when the board is plugged in but excluded by
		// --vendor sends the user chasing the wrong problem.
		out.Hint = device.ExplainEmpty(s.cfg.Filter).Error()
	}
	return nil, out, nil
}

func (s *Server) handleDeviceInfo(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, deviceInfoOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	info, err := s.kb.Info(ctx)
	if err != nil {
		return nil, deviceInfoOutput{}, err
	}

	protocol, err := s.client.ProtocolVersion(ctx)
	if err != nil {
		return nil, deviceInfoOutput{}, fmt.Errorf("reading VIA protocol version: %w", err)
	}

	out := deviceInfoOutput{
		Device:          info,
		ProtocolVersion: int(protocol),
		MatrixRows:      s.cfg.MatrixRows,
		MatrixCols:      s.cfg.MatrixCols,
		WritesEnabled:   s.cfg.AllowWrite,
	}

	// Every field below is optional: firmware compiles out features it lacks,
	// which surfaces as ErrUnhandled rather than a fault.
	if layers, err := s.client.LayerCount(ctx); err == nil {
		out.LayerCount = int(layers)
	} else if note := optionalNote("layer count", err); note != "" {
		out.Notes = append(out.Notes, note)
	}

	if fw, err := s.client.FirmwareVersion(ctx); err == nil {
		out.FirmwareVersion = fmt.Sprintf("0x%08X", fw)
	}
	if uptime, err := s.client.Uptime(ctx); err == nil {
		out.UptimeMS = uptime
	}
	if layout, err := s.client.LayoutOptions(ctx); err == nil {
		out.LayoutOptions = fmt.Sprintf("0x%08X", layout)
	}

	if count, err := s.client.MacroCount(ctx); err == nil {
		out.MacroCount = int(count)
	}
	if size, err := s.client.MacroBufferSize(ctx); err == nil {
		out.MacroBufferSize = int(size)
	}

	if lighting, err := s.resolveLighting(ctx); err == nil {
		out.Lighting = &lighting
	} else {
		out.Notes = append(out.Notes, "No VIA-controllable lighting channel was detected.")
	}

	out.Notes = append(out.Notes, fmt.Sprintf(
		"Matrix geometry is not reported by VIA; full-layer reads use the configured %dx%d "+
			"(set with --matrix-rows/--matrix-cols).", s.cfg.MatrixRows, s.cfg.MatrixCols))

	return nil, out, nil
}

// optionalNote turns an unsupported-feature error into an explanatory note and
// leaves genuine faults to the caller.
func optionalNote(what string, err error) string {
	if errors.Is(err, via.ErrUnhandled) {
		return fmt.Sprintf("This firmware does not report %s.", what)
	}
	return fmt.Sprintf("Could not read %s: %v", what, err)
}

func (s *Server) handleSwitchMatrix(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, switchMatrixOutput, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	bitmap, err := s.client.SwitchMatrixState(ctx)
	if err != nil {
		return nil, switchMatrixOutput{}, err
	}

	out := switchMatrixOutput{
		PressedKeys: decodePressedKeys(bitmap, s.cfg.MatrixRows, s.cfg.MatrixCols),
		RawBitmap:   fmt.Sprintf("% X", bitmap),
	}
	return nil, out, nil
}

// decodePressedKeys unpacks the matrix bitmap, which stores each row as a
// whole number of bytes with the low bit of the first byte being column zero.
func decodePressedKeys(bitmap []byte, rows, cols int) []matrixPosition {
	pressed := []matrixPosition{}
	bytesPerRow := (cols + 7) / 8

	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			index := row*bytesPerRow + col/8
			if index >= len(bitmap) {
				continue
			}
			if bitmap[index]&(1<<(col%8)) != 0 {
				pressed = append(pressed, matrixPosition{Row: row, Col: col})
			}
		}
	}
	return pressed
}
