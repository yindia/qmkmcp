package mcpserver

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yindia/qmkmcp/internal/device"
)

// listTools connects an in-memory client and returns the tool names the server
// advertises. No keyboard is involved: registration is decided by config alone.
func listTools(t *testing.T, cfg Config) []string {
	t.Helper()
	ctx := context.Background()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	srv := New(cfg)
	t.Cleanup(func() { srv.Close() })

	serverSession, err := srv.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	result, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

var (
	readOnlyTools = []string{
		"qmk_device_info",
		"qmk_get_keycode",
		"qmk_get_keymap",
		"qmk_get_lighting",
		"qmk_get_macros",
		"qmk_list_devices",
		"qmk_list_keycodes",
		"qmk_switch_matrix",
	}
	writeTools = []string{
		"qmk_copy_layer",
		"qmk_factory_reset",
		"qmk_reset_keymap",
		"qmk_reset_macros",
		"qmk_set_keycode",
		"qmk_set_keymap",
		"qmk_set_lighting",
		"qmk_set_macro",
	}
)

// TestReadOnlyModeHidesWriteTools is the guard behind the --allow-write default:
// a client that cannot see a tool cannot call it, so an unmodified keyboard
// stays unmodified.
func TestReadOnlyModeHidesWriteTools(t *testing.T) {
	got := listTools(t, Config{MatrixRows: 5, MatrixCols: 16})

	if !reflect.DeepEqual(got, readOnlyTools) {
		t.Errorf("read-only tools = %v, want %v", got, readOnlyTools)
	}
	for _, name := range writeTools {
		if slices.Contains(got, name) {
			t.Errorf("write tool %q was registered without --allow-write", name)
		}
	}
}

func TestAllowWriteRegistersEveryTool(t *testing.T) {
	got := listTools(t, Config{MatrixRows: 5, MatrixCols: 16, AllowWrite: true})

	want := slices.Concat(readOnlyTools, writeTools)
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tools = %v, want %v", got, want)
	}
}

// TestToolsAreDescribed keeps the tool surface usable by a model: every tool
// needs a description and an object input schema, and writes must not be
// labelled read-only.
func TestToolsAreDescribed(t *testing.T) {
	ctx := context.Background()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	srv := New(Config{MatrixRows: 5, MatrixCols: 16, AllowWrite: true})
	t.Cleanup(func() { srv.Close() })

	serverSession, err := srv.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	result, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	for _, tool := range result.Tools {
		if len(tool.Description) < 40 {
			t.Errorf("tool %q has a %d-character description; it needs enough context to be used correctly",
				tool.Name, len(tool.Description))
		}
		if tool.InputSchema == nil {
			t.Errorf("tool %q has no input schema", tool.Name)
		}
		if tool.Annotations == nil {
			t.Errorf("tool %q has no annotations", tool.Name)
			continue
		}
		isWrite := slices.Contains(writeTools, tool.Name)
		if isWrite && tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %q modifies the keyboard but is annotated read-only", tool.Name)
		}
		if !isWrite && !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %q is read-only but is not annotated as such", tool.Name)
		}
	}
}

func TestListDevicesReportsTheBluetoothPitfall(t *testing.T) {
	srv := New(Config{Filter: device.Filter{VendorID: 0xFFFF}}) // a vendor nothing will match
	t.Cleanup(func() { srv.Close() })

	_, out, err := srv.handleListDevices(context.Background(), nil, emptyInput{})
	if err != nil {
		t.Fatalf("handleListDevices() error = %v", err)
	}
	if len(out.Devices) != 0 {
		t.Fatalf("found %d devices for a bogus vendor ID, want none", len(out.Devices))
	}
	// The overwhelmingly common cause of an empty list is a Bluetooth
	// connection, so the hint has to say so rather than just "not found".
	if !strings.Contains(strings.ToLower(out.Hint), "bluetooth") {
		t.Errorf("hint = %q, want it to mention Bluetooth", out.Hint)
	}
}

func TestDecodePressedKeys(t *testing.T) {
	tests := []struct {
		name       string
		bitmap     []byte
		rows, cols int
		want       []matrixPosition
	}{
		{
			name:   "nothing held",
			bitmap: []byte{0x00, 0x00, 0x00, 0x00},
			rows:   2, cols: 16,
			want: []matrixPosition{},
		},
		{
			// Column zero is the low bit of a row's first byte.
			name:   "first key of the first row",
			bitmap: []byte{0x01, 0x00, 0x00, 0x00},
			rows:   2, cols: 16,
			want: []matrixPosition{{Row: 0, Col: 0}},
		},
		{
			name:   "column nine lands in the row's second byte",
			bitmap: []byte{0x00, 0x02, 0x00, 0x00},
			rows:   2, cols: 16,
			want: []matrixPosition{{Row: 0, Col: 9}},
		},
		{
			name:   "rows are laid out back to back",
			bitmap: []byte{0x00, 0x00, 0x08, 0x00},
			rows:   2, cols: 16,
			want: []matrixPosition{{Row: 1, Col: 3}},
		},
		{
			// A 5-column row still occupies a whole byte.
			name:   "narrow rows round up to whole bytes",
			bitmap: []byte{0x01, 0x01},
			rows:   2, cols: 5,
			want: []matrixPosition{{Row: 0, Col: 0}, {Row: 1, Col: 0}},
		},
		{
			name:   "a short bitmap is tolerated rather than panicking",
			bitmap: []byte{0x01},
			rows:   5, cols: 16,
			want: []matrixPosition{{Row: 0, Col: 0}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := decodePressedKeys(tt.bitmap, tt.rows, tt.cols)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("decodePressedKeys() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
