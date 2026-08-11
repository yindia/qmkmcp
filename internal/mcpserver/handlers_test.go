package mcpserver

import (
	"context"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/yindia/qmkmcp/internal/device"
	"github.com/yindia/qmkmcp/internal/via"
)

const (
	fakeLayers = 4
	fakeRows   = 5
	fakeCols   = 16
)

// fakeKeyboard simulates a VIA keyboard well enough to exercise tool logic:
// keymap storage, the shared macro buffer, one lighting channel, and the
// keyboard values the info tool reports.
type fakeKeyboard struct {
	keymap      []byte
	macroCount  byte
	macroBuffer []byte
	matrixState []byte
	lighting    map[byte][]byte
	closed      bool

	// bufferWrites counts CmdDynamicKeymapSetBuffer reports, so a test can
	// prove a layer write did not degrade into one report per key.
	bufferWrites int
}

func newFakeKeyboard() *fakeKeyboard {
	return &fakeKeyboard{
		keymap:      make([]byte, fakeLayers*fakeRows*fakeCols*2),
		macroCount:  4,
		macroBuffer: make([]byte, 256),
		matrixState: make([]byte, fakeRows*2),
		lighting: map[byte][]byte{
			via.ValBrightness:  {180},
			via.ValEffect:      {3},
			via.ValEffectSpeed: {100},
			via.ValColor:       {85, 255},
		},
	}
}

func (f *fakeKeyboard) Info(context.Context) (device.Info, error) {
	return device.Info{
		VendorID: "0x3434", ProductID: "0x0210",
		Manufacturer: "Acme Keyboards", Product: "Acme TKL Pro",
	}, nil
}

func (f *fakeKeyboard) Close() error { f.closed = true; return nil }

func (f *fakeKeyboard) keymapOffset(layer, row, col byte) int {
	return ((int(layer)*fakeRows+int(row))*fakeCols + int(col)) * 2
}

func (f *fakeKeyboard) Transact(_ context.Context, req []byte) ([]byte, error) {
	resp := make([]byte, 32)
	copy(resp, req)
	unhandled := func() ([]byte, error) {
		resp[0] = via.CmdUnhandled
		return resp, nil
	}

	switch req[0] {
	case via.CmdGetProtocolVersion:
		resp[1], resp[2] = 0x00, 0x0C

	case via.CmdDynamicKeymapLayerCount:
		resp[1] = fakeLayers

	case via.CmdGetKeyboardValue:
		switch req[1] {
		case via.ValFirmwareVersion:
			binary.BigEndian.PutUint32(resp[2:], 0x00010005)
		case via.ValUptime:
			binary.BigEndian.PutUint32(resp[2:], 123456)
		case via.ValLayoutOptions:
			binary.BigEndian.PutUint32(resp[2:], 0)
		case via.ValSwitchMatrixState:
			copy(resp[2:], f.matrixState)
		default:
			return unhandled()
		}

	case via.CmdDynamicKeymapGetKeycode:
		copy(resp[4:6], f.keymap[f.keymapOffset(req[1], req[2], req[3]):])

	case via.CmdDynamicKeymapSetKeycode:
		copy(f.keymap[f.keymapOffset(req[1], req[2], req[3]):], req[4:6])

	case via.CmdDynamicKeymapGetBuffer:
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		copy(resp[4:], f.keymap[offset:offset+int(req[3])])

	case via.CmdDynamicKeymapSetBuffer:
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		size := int(req[3])
		copy(f.keymap[offset:], req[4:4+size])
		f.bufferWrites++

	case via.CmdDynamicKeymapReset:
		f.keymap = make([]byte, len(f.keymap))

	case via.CmdMacroGetCount:
		resp[1] = f.macroCount

	case via.CmdMacroGetBufferSize:
		binary.BigEndian.PutUint16(resp[1:3], uint16(len(f.macroBuffer)))

	case via.CmdMacroGetBuffer:
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		copy(resp[4:], f.macroBuffer[offset:offset+int(req[3])])

	case via.CmdMacroSetBuffer:
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		copy(f.macroBuffer[offset:], req[4:4+int(req[3])])

	case via.CmdMacroReset:
		f.macroBuffer = make([]byte, len(f.macroBuffer))

	case via.CmdCustomGetValue:
		if req[1] != via.ChannelRGBMatrix {
			return unhandled()
		}
		value, ok := f.lighting[req[2]]
		if !ok {
			return unhandled()
		}
		copy(resp[3:], value)

	case via.CmdCustomSetValue:
		if req[1] != via.ChannelRGBMatrix {
			return unhandled()
		}
		width := len(f.lighting[req[2]])
		f.lighting[req[2]] = append([]byte(nil), req[3:3+width]...)

	case via.CmdCustomSave:
		if req[1] != via.ChannelRGBMatrix {
			return unhandled()
		}

	case via.CmdEEPROMReset:
		f.keymap = make([]byte, len(f.keymap))
		f.macroBuffer = make([]byte, len(f.macroBuffer))

	default:
		return unhandled()
	}
	return resp, nil
}

func newTestServer(t *testing.T, allowWrite bool) (*Server, *fakeKeyboard) {
	t.Helper()
	kb := newFakeKeyboard()
	srv := newServer(Config{
		AllowWrite: allowWrite,
		MatrixRows: fakeRows,
		MatrixCols: fakeCols,
	}, kb)
	t.Cleanup(func() { srv.Close() })
	return srv, kb
}

func TestHandleDeviceInfo(t *testing.T) {
	srv, _ := newTestServer(t, true)

	_, out, err := srv.handleDeviceInfo(context.Background(), nil, emptyInput{})
	if err != nil {
		t.Fatalf("handleDeviceInfo() error = %v", err)
	}

	if out.ProtocolVersion != 12 {
		t.Errorf("ProtocolVersion = %d, want 12", out.ProtocolVersion)
	}
	if out.LayerCount != fakeLayers {
		t.Errorf("LayerCount = %d, want %d", out.LayerCount, fakeLayers)
	}
	if out.MacroCount != 4 {
		t.Errorf("MacroCount = %d, want 4", out.MacroCount)
	}
	if out.MacroBufferSize != 256 {
		t.Errorf("MacroBufferSize = %d, want 256", out.MacroBufferSize)
	}
	if out.Lighting == nil || out.Lighting.Name != "rgb_matrix" {
		t.Errorf("Lighting = %+v, want the rgb_matrix channel", out.Lighting)
	}
	if !out.WritesEnabled {
		t.Error("WritesEnabled = false, want true when configured with AllowWrite")
	}
	if out.Device.Product != "Acme TKL Pro" {
		t.Errorf("Device.Product = %q", out.Device.Product)
	}
}

func TestHandleSetKeycodeRoundTrip(t *testing.T) {
	srv, _ := newTestServer(t, true)
	ctx := context.Background()

	_, set, err := srv.handleSetKeycode(ctx, nil, setKeycodeInput{
		Layer: 1, Row: 2, Col: 3, Keycode: "MO(2)",
	})
	if err != nil {
		t.Fatalf("handleSetKeycode() error = %v", err)
	}
	if set.Keycode != "MO(2)" {
		t.Errorf("stored keycode = %q, want MO(2)", set.Keycode)
	}
	if set.Raw != "0x5222" {
		t.Errorf("raw = %q, want 0x5222", set.Raw)
	}

	_, got, err := srv.handleGetKeycode(ctx, nil, getKeycodeInput{Layer: 1, Row: 2, Col: 3})
	if err != nil {
		t.Fatalf("handleGetKeycode() error = %v", err)
	}
	if got.Keycode != "MO(2)" {
		t.Errorf("read back keycode = %q, want MO(2)", got.Keycode)
	}
}

// TestHandleSetKeycodeVerifiesWrite covers the read-back guard: if the keyboard
// silently stores something other than what was asked for, that must surface as
// an error rather than a success report.
func TestHandleSetKeycodeVerifiesWrite(t *testing.T) {
	kb := newFakeKeyboard()
	srv := newServer(Config{AllowWrite: true, MatrixRows: fakeRows, MatrixCols: fakeCols}, &stubbornKeyboard{fakeKeyboard: kb})
	t.Cleanup(func() { srv.Close() })

	_, _, err := srv.handleSetKeycode(context.Background(), nil, setKeycodeInput{
		Layer: 0, Row: 0, Col: 0, Keycode: "KC_A",
	})
	if err == nil {
		t.Fatal("handleSetKeycode() reported success although the keyboard ignored the write")
	}
	if !strings.Contains(err.Error(), "instead of the requested") {
		t.Errorf("error = %v, want it to report the mismatch", err)
	}
}

// stubbornKeyboard accepts writes but never stores them.
type stubbornKeyboard struct{ *fakeKeyboard }

func (s *stubbornKeyboard) Transact(ctx context.Context, req []byte) ([]byte, error) {
	if req[0] == via.CmdDynamicKeymapSetKeycode {
		resp := make([]byte, 32)
		copy(resp, req)
		return resp, nil
	}
	return s.fakeKeyboard.Transact(ctx, req)
}

func TestHandleSetKeycodeRejectsBadInput(t *testing.T) {
	srv, _ := newTestServer(t, true)
	ctx := context.Background()

	tests := []struct {
		name string
		in   setKeycodeInput
	}{
		{"layer beyond the keyboard's layer count", setKeycodeInput{Layer: fakeLayers, Keycode: "KC_A"}},
		{"negative layer", setKeycodeInput{Layer: -1, Keycode: "KC_A"}},
		{"negative row", setKeycodeInput{Row: -1, Keycode: "KC_A"}},
		{"unknown keycode", setKeycodeInput{Keycode: "KC_BANANA"}},
		{"empty keycode", setKeycodeInput{Keycode: ""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := srv.handleSetKeycode(ctx, nil, tt.in); err == nil {
				t.Error("handleSetKeycode() succeeded, want an error")
			}
		})
	}
}

func TestHandleGetKeymapShape(t *testing.T) {
	srv, kb := newTestServer(t, true)

	// Put a recognisable keycode on layer 0 at row 1, col 2.
	binary.BigEndian.PutUint16(kb.keymap[kb.keymapOffset(0, 1, 2):], 0x0004)

	_, out, err := srv.handleGetKeymap(context.Background(), nil, getKeymapInput{Layer: 0})
	if err != nil {
		t.Fatalf("handleGetKeymap() error = %v", err)
	}
	if len(out.Keys) != fakeRows {
		t.Fatalf("got %d rows, want %d", len(out.Keys), fakeRows)
	}
	for i, row := range out.Keys {
		if len(row) != fakeCols {
			t.Fatalf("row %d has %d columns, want %d", i, len(row), fakeCols)
		}
	}
	if out.Keys[1][2] != "KC_A" {
		t.Errorf("keys[1][2] = %q, want KC_A", out.Keys[1][2])
	}
	// Unwritten positions read as zero, which is KC_NO rather than a blank.
	if out.Keys[0][0] != "KC_NO" {
		t.Errorf("keys[0][0] = %q, want KC_NO", out.Keys[0][0])
	}
}

func TestHandleGetKeymapRejectsMissingLayer(t *testing.T) {
	srv, _ := newTestServer(t, true)
	if _, _, err := srv.handleGetKeymap(context.Background(), nil, getKeymapInput{Layer: fakeLayers}); err == nil {
		t.Error("handleGetKeymap() accepted a layer the keyboard does not have, want an error")
	}
}

func TestHandleMacroRoundTrip(t *testing.T) {
	srv, _ := newTestServer(t, true)
	ctx := context.Background()

	actions := []via.Action{
		{Type: via.ActionDown, Key: "KC_LEFT_GUI"},
		{Type: via.ActionTap, Key: "KC_SPACE"},
		{Type: via.ActionUp, Key: "KC_LEFT_GUI"},
		{Type: via.ActionDelay, DelayMS: 100},
		{Type: via.ActionText, Text: "done"},
	}

	_, set, err := srv.handleSetMacro(ctx, nil, setMacroInput{Slot: 1, Actions: actions})
	if err != nil {
		t.Fatalf("handleSetMacro() error = %v", err)
	}
	if len(set.Macros) != 4 {
		t.Fatalf("got %d slots, want 4", len(set.Macros))
	}

	_, got, err := srv.handleGetMacros(ctx, nil, emptyInput{})
	if err != nil {
		t.Fatalf("handleGetMacros() error = %v", err)
	}
	if len(got.Macros[1]) != len(actions) {
		t.Fatalf("slot 1 has %d actions, want %d", len(got.Macros[1]), len(actions))
	}
	for i, action := range got.Macros[1] {
		if action != actions[i] {
			t.Errorf("action %d = %+v, want %+v", i, action, actions[i])
		}
	}
	// Other slots must be untouched.
	if len(got.Macros[0]) != 0 {
		t.Errorf("slot 0 = %+v, want empty", got.Macros[0])
	}
}

func TestHandleSetMacroRejectsBadInput(t *testing.T) {
	srv, _ := newTestServer(t, true)
	ctx := context.Background()

	tests := []struct {
		name string
		in   setMacroInput
		want string
	}{
		{
			name: "slot beyond the keyboard's slot count",
			in:   setMacroInput{Slot: 9, Actions: []via.Action{{Type: via.ActionText, Text: "x"}}},
			want: "does not exist",
		},
		{
			name: "negative slot",
			in:   setMacroInput{Slot: -1},
			want: "does not exist",
		},
		{
			name: "unencodable action",
			in:   setMacroInput{Slot: 0, Actions: []via.Action{{Type: via.ActionTap, Key: "MO(1)"}}},
			want: "macro",
		},
		{
			name: "macro larger than the shared buffer",
			in:   setMacroInput{Slot: 0, Actions: []via.Action{{Type: via.ActionText, Text: strings.Repeat("x", 300)}}},
			want: "buffer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := srv.handleSetMacro(ctx, nil, tt.in)
			if err == nil {
				t.Fatal("handleSetMacro() succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestHandleLighting(t *testing.T) {
	srv, kb := newTestServer(t, true)
	ctx := context.Background()

	_, before, err := srv.handleGetLighting(ctx, nil, emptyInput{})
	if err != nil {
		t.Fatalf("handleGetLighting() error = %v", err)
	}
	if before.Brightness != 180 {
		t.Errorf("Brightness = %d, want 180", before.Brightness)
	}
	if !before.SupportsColor || !before.SupportsSpeed {
		t.Error("the rgb_matrix channel should report color and speed support")
	}

	brightness := uint8(255)
	_, after, err := srv.handleSetLighting(ctx, nil, setLightingInput{Brightness: &brightness})
	if err != nil {
		t.Fatalf("handleSetLighting() error = %v", err)
	}
	if after.Applied.Brightness != 255 {
		t.Errorf("applied brightness = %d, want 255", after.Applied.Brightness)
	}
	if kb.lighting[via.ValBrightness][0] != 255 {
		t.Errorf("keyboard brightness = %d, want 255", kb.lighting[via.ValBrightness][0])
	}
}

func TestHandleSetLightingRequiresAtLeastOneField(t *testing.T) {
	srv, _ := newTestServer(t, true)
	if _, _, err := srv.handleSetLighting(context.Background(), nil, setLightingInput{}); err == nil {
		t.Error("handleSetLighting() accepted an empty request, want an error")
	}
}

// TestHandleFactoryResetRequiresConfirmation checks the speed bump on the most
// destructive tool: without confirm=true it must do nothing at all.
func TestHandleFactoryResetRequiresConfirmation(t *testing.T) {
	srv, kb := newTestServer(t, true)
	ctx := context.Background()

	binary.BigEndian.PutUint16(kb.keymap[kb.keymapOffset(0, 0, 0):], 0x0004)

	if _, _, err := srv.handleFactoryReset(ctx, nil, factoryResetInput{Confirm: false}); err == nil {
		t.Fatal("handleFactoryReset() ran without confirmation")
	}
	if kb.keymap[1] != 0x04 {
		t.Error("the keymap was erased even though confirmation was withheld")
	}

	if _, _, err := srv.handleFactoryReset(ctx, nil, factoryResetInput{Confirm: true}); err != nil {
		t.Fatalf("handleFactoryReset() error = %v", err)
	}
	if kb.keymap[1] != 0x00 {
		t.Error("the keymap survived a confirmed factory reset")
	}
}

func TestHandleResetTools(t *testing.T) {
	srv, kb := newTestServer(t, true)
	ctx := context.Background()

	binary.BigEndian.PutUint16(kb.keymap[kb.keymapOffset(0, 0, 0):], 0x0004)
	kb.macroBuffer[0] = 'x'

	if _, _, err := srv.handleResetKeymap(ctx, nil, emptyInput{}); err != nil {
		t.Fatalf("handleResetKeymap() error = %v", err)
	}
	if kb.keymap[1] != 0 {
		t.Error("handleResetKeymap() left the keymap in place")
	}

	if _, _, err := srv.handleResetMacros(ctx, nil, emptyInput{}); err != nil {
		t.Fatalf("handleResetMacros() error = %v", err)
	}
	if kb.macroBuffer[0] != 0 {
		t.Error("handleResetMacros() left the macro buffer in place")
	}
}

func TestHandleSwitchMatrix(t *testing.T) {
	srv, kb := newTestServer(t, true)

	// Hold row 2, column 4.
	kb.matrixState[2*2] = 1 << 4

	_, out, err := srv.handleSwitchMatrix(context.Background(), nil, emptyInput{})
	if err != nil {
		t.Fatalf("handleSwitchMatrix() error = %v", err)
	}
	want := matrixPosition{Row: 2, Col: 4}
	if len(out.PressedKeys) != 1 || out.PressedKeys[0] != want {
		t.Errorf("PressedKeys = %+v, want exactly %+v", out.PressedKeys, want)
	}
}

func TestHandleListKeycodesFilters(t *testing.T) {
	srv, _ := newTestServer(t, false)
	ctx := context.Background()

	_, all, err := srv.handleListKeycodes(ctx, nil, listKeycodesInput{})
	if err != nil {
		t.Fatalf("handleListKeycodes() error = %v", err)
	}

	_, filtered, err := srv.handleListKeycodes(ctx, nil, listKeycodesInput{Filter: "volume"})
	if err != nil {
		t.Fatalf("handleListKeycodes() error = %v", err)
	}
	if filtered.Total == 0 {
		t.Fatal("filtering for 'volume' matched nothing")
	}
	if filtered.Total >= all.Total {
		t.Errorf("filter returned %d of %d entries, want a strict subset", filtered.Total, all.Total)
	}
	for _, kc := range filtered.Keycodes {
		haystack := strings.ToUpper(kc.Name + " " + kc.Label)
		if !strings.Contains(haystack, "VOLUME") {
			t.Errorf("%q does not match the filter", kc.Name)
		}
	}
}

// TestHandleSetKeymapReplacesTheLayer covers the bulk write path that exists so
// an agent does not have to issue one call per key.
func TestHandleSetKeymapReplacesTheLayer(t *testing.T) {
	srv, kb := newTestServer(t, true)
	ctx := context.Background()

	grid := make([][]string, fakeRows)
	for r := range grid {
		grid[r] = make([]string, fakeCols)
		for c := range grid[r] {
			grid[r][c] = "KC_A"
		}
	}
	grid[2][3] = "MO(1)" // a non-basic keycode must survive the round trip

	_, out, err := srv.handleSetKeymap(ctx, nil, setKeymapInput{Layer: 1, Keys: grid})
	if err != nil {
		t.Fatalf("handleSetKeymap() error = %v", err)
	}
	if out.Keys != fakeRows*fakeCols {
		t.Errorf("keys_written = %d, want %d", out.Keys, fakeRows*fakeCols)
	}

	// The whole point is fewer reports than keys.
	if kb.bufferWrites == 0 || kb.bufferWrites >= fakeRows*fakeCols {
		t.Errorf("used %d buffer writes for %d keys, want far fewer", kb.bufferWrites, fakeRows*fakeCols)
	}

	_, read, err := srv.handleGetKeymap(ctx, nil, getKeymapInput{Layer: 1})
	if err != nil {
		t.Fatalf("handleGetKeymap() error = %v", err)
	}
	if read.Keys[2][3] != "MO(1)" {
		t.Errorf("keys[2][3] = %q, want MO(1)", read.Keys[2][3])
	}
	if read.Keys[0][0] != "KC_A" {
		t.Errorf("keys[0][0] = %q, want KC_A", read.Keys[0][0])
	}

	// Layer 0 must be untouched: a write that bleeds across layers could take
	// out the keys the operator needs to type.
	_, other, err := srv.handleGetKeymap(ctx, nil, getKeymapInput{Layer: 0})
	if err != nil {
		t.Fatalf("handleGetKeymap(0) error = %v", err)
	}
	if other.Keys[0][0] == "KC_A" {
		t.Error("writing layer 1 changed layer 0")
	}
}

func TestHandleSetKeymapRejectsBadGrids(t *testing.T) {
	srv, kb := newTestServer(t, true)
	ctx := context.Background()

	ragged := [][]string{{"KC_A", "KC_B"}, {"KC_C"}}
	if _, _, err := srv.handleSetKeymap(ctx, nil, setKeymapInput{Layer: 0, Keys: ragged}); err == nil {
		t.Error("handleSetKeymap() accepted a ragged grid, want an error")
	}
	if _, _, err := srv.handleSetKeymap(ctx, nil, setKeymapInput{Layer: 0, Keys: nil}); err == nil {
		t.Error("handleSetKeymap() accepted an empty grid, want an error")
	}

	// An unparseable keycode must abort before anything is written, or the
	// layer is left half-updated.
	bad := [][]string{{"KC_A", "NOT_A_KEYCODE"}}
	if _, _, err := srv.handleSetKeymap(ctx, nil, setKeymapInput{Layer: 0, Keys: bad}); err == nil {
		t.Error("handleSetKeymap() accepted an invalid keycode, want an error")
	}
	if kb.bufferWrites != 0 {
		t.Errorf("a rejected grid still wrote %d reports, want 0", kb.bufferWrites)
	}
}

func TestHandleCopyLayerDuplicatesAndValidates(t *testing.T) {
	srv, _ := newTestServer(t, true)
	ctx := context.Background()

	if _, _, err := srv.handleSetKeycode(ctx, nil, setKeycodeInput{Layer: 1, Row: 0, Col: 0, Keycode: "KC_Z"}); err != nil {
		t.Fatalf("seeding layer 1: %v", err)
	}

	if _, out, err := srv.handleCopyLayer(ctx, nil, copyLayerInput{From: 1, To: 2}); err != nil {
		t.Fatalf("handleCopyLayer() error = %v", err)
	} else if out.Layer != 2 {
		t.Errorf("reported layer = %d, want 2", out.Layer)
	}

	_, dst, err := srv.handleGetKeymap(ctx, nil, getKeymapInput{Layer: 2})
	if err != nil {
		t.Fatalf("handleGetKeymap() error = %v", err)
	}
	if dst.Keys[0][0] != "KC_Z" {
		t.Errorf("copied layer[0][0] = %q, want KC_Z", dst.Keys[0][0])
	}

	if _, _, err := srv.handleCopyLayer(ctx, nil, copyLayerInput{From: 1, To: 1}); err == nil {
		t.Error("handleCopyLayer() copied a layer onto itself, want an error")
	}
	if _, _, err := srv.handleCopyLayer(ctx, nil, copyLayerInput{From: 0, To: 99}); err == nil {
		t.Error("handleCopyLayer() accepted a layer past the end, want an error")
	}
}
