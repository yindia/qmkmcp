package via

import (
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// reportSize mirrors the 32-byte VIA report the firmware always returns.
const reportSize = 32

// fakeTransport stands in for a keyboard. Responses default to echoing the
// request, which is what the firmware does with the bytes it does not replace.
type fakeTransport struct {
	requests [][]byte
	respond  func(req []byte) []byte
}

func (f *fakeTransport) Transact(_ context.Context, req []byte) ([]byte, error) {
	f.requests = append(f.requests, slices.Clone(req))
	if f.respond != nil {
		return f.respond(req), nil
	}
	return echo(req), nil
}

func echo(req []byte) []byte {
	resp := make([]byte, reportSize)
	copy(resp, req)
	return resp
}

// respondWith builds a response that echoes the request then overlays data
// starting at the given offset, the way the firmware fills in a reply.
func respondWith(req []byte, offset int, data ...byte) []byte {
	resp := echo(req)
	copy(resp[offset:], data)
	return resp
}

// desyncedTransport reproduces a read queue that is one response behind, which
// is what an exchange interrupted after the firmware already replied leaves
// behind: every later read returns the previous answer.
type desyncedTransport struct {
	pending  [][]byte // queued responses, oldest first
	drains   int
	requests [][]byte
}

func (d *desyncedTransport) Transact(_ context.Context, req []byte) ([]byte, error) {
	d.requests = append(d.requests, slices.Clone(req))
	d.pending = append(d.pending, echo(req))
	out := d.pending[0]
	d.pending = d.pending[1:]
	return out, nil
}

func (d *desyncedTransport) Drain(_ context.Context) int {
	n := len(d.pending)
	d.pending = nil
	d.drains++
	return n
}

// TestCommandResyncsAfterAnInterruptedExchange covers the failure that made a
// desynced connection permanently unusable: the mismatch was reported but the
// stale response was left in the queue, so every later command failed the same
// way until the process was restarted.
func TestCommandResyncsAfterAnInterruptedExchange(t *testing.T) {
	tr := &desyncedTransport{
		// A leftover reply to some earlier command nobody read.
		pending: [][]byte{echo([]byte{CmdMacroGetBufferSize})},
	}

	got, err := NewClient(tr).ProtocolVersion(context.Background())
	if err != nil {
		t.Fatalf("ProtocolVersion() on a desynced transport = %v, want it to recover", err)
	}
	if tr.drains != 1 {
		t.Errorf("Drain called %d times, want exactly 1", tr.drains)
	}
	_ = got

	// The connection must stay usable, not merely survive one call.
	for i := range 3 {
		if _, err := NewClient(tr).ProtocolVersion(context.Background()); err != nil {
			t.Fatalf("follow-up call %d failed: %v", i, err)
		}
	}
}

// A transport with no Drain method must still report the mismatch rather than
// silently returning the wrong response.
func TestCommandRejectsAMismatchedEchoWithoutADrainer(t *testing.T) {
	tr := &fakeTransport{respond: func([]byte) []byte {
		return echo([]byte{CmdMacroGetBufferSize})
	}}

	_, err := NewClient(tr).ProtocolVersion(context.Background())
	if err == nil {
		t.Fatal("ProtocolVersion() accepted a response for a different command")
	}
	if !strings.Contains(err.Error(), "0x0D") {
		t.Errorf("error = %v, want it to name the echoed command", err)
	}
}

// keymapStore is a fake keyboard keymap that honours both buffer commands, so
// a write can be read back the way real firmware allows.
type keymapStore struct {
	data  []byte
	calls int
}

func (k *keymapStore) transport() *fakeTransport {
	return &fakeTransport{respond: func(req []byte) []byte {
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		size := int(req[3])
		switch req[0] {
		case CmdDynamicKeymapGetBuffer:
			return respondWith(req, 4, k.data[offset:offset+size]...)
		case CmdDynamicKeymapSetBuffer:
			k.calls++
			copy(k.data[offset:], req[4:4+size])
			return echo(req)
		}
		return echo(req)
	}}
}

// TestWriteLayerRoundTrips is the counterpart to the read paging test: a 5x15
// layer is 150 bytes, so the write must span several reports without splitting
// a keycode across a boundary or landing at the wrong offset.
func TestWriteLayerRoundTrips(t *testing.T) {
	const (
		rows, cols = 5, 15
		layer      = 2
		layerBytes = rows * cols * 2
	)
	store := &keymapStore{data: make([]byte, layerBytes*4)}
	client := NewClient(store.transport())
	ctx := context.Background()

	// Distinct, non-repeating values so a misplaced chunk cannot pass by luck.
	want := make([]uint16, rows*cols)
	for i := range want {
		want[i] = uint16(0x1000 + i*7)
	}

	if err := client.WriteLayer(ctx, layer, rows, cols, want); err != nil {
		t.Fatalf("WriteLayer() error = %v", err)
	}

	got, err := client.ReadLayer(ctx, layer, rows, cols)
	if err != nil {
		t.Fatalf("ReadLayer() error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip mismatch:\n got %v\nwant %v", got[:8], want[:8])
	}

	// The point of the buffer command is that it beats per-key writes by a wide
	// margin; a regression to SetKeycode would show up as 75 calls.
	if store.calls > 8 {
		t.Errorf("WriteLayer used %d reports for %d keys, want far fewer", store.calls, rows*cols)
	}

	// Neighbouring layers must be untouched.
	for i := 0; i < layerBytes; i++ {
		if store.data[i] != 0 {
			t.Fatalf("write bled into layer 0 at byte %d", i)
		}
	}
}

func TestWriteLayerRejectsAMismatchedKeycodeCount(t *testing.T) {
	client := NewClient(&fakeTransport{})
	err := client.WriteLayer(context.Background(), 0, 5, 15, make([]uint16, 10))
	if err == nil {
		t.Error("WriteLayer() accepted 10 keycodes for a 5x15 matrix, want an error")
	}
}

func TestCopyLayerDuplicatesTheSource(t *testing.T) {
	const rows, cols = 2, 3
	store := &keymapStore{data: make([]byte, rows*cols*2*4)}
	client := NewClient(store.transport())
	ctx := context.Background()

	src := []uint16{1, 2, 3, 4, 5, 6}
	if err := client.WriteLayer(ctx, 1, rows, cols, src); err != nil {
		t.Fatalf("seeding source layer: %v", err)
	}
	if err := client.CopyLayer(ctx, 1, 3, rows, cols); err != nil {
		t.Fatalf("CopyLayer() error = %v", err)
	}

	got, err := client.ReadLayer(ctx, 3, rows, cols)
	if err != nil {
		t.Fatalf("ReadLayer() error = %v", err)
	}
	if !reflect.DeepEqual(got, src) {
		t.Errorf("copied layer = %v, want %v", got, src)
	}
}

func TestCopyLayerRejectsCopyingOntoItself(t *testing.T) {
	// Silently succeeding would hide a caller's mistake; the operation is
	// meaningless and almost certainly a typo'd layer number.
	err := NewClient(&fakeTransport{}).CopyLayer(context.Background(), 2, 2, 5, 15)
	if err == nil {
		t.Error("CopyLayer(2, 2) succeeded, want an error")
	}
}

func TestProtocolVersion(t *testing.T) {
	tr := &fakeTransport{respond: func(req []byte) []byte {
		return respondWith(req, 1, 0x00, 0x0C)
	}}

	got, err := NewClient(tr).ProtocolVersion(context.Background())
	if err != nil {
		t.Fatalf("ProtocolVersion() error = %v", err)
	}
	if got != 12 {
		t.Errorf("ProtocolVersion() = %d, want 12", got)
	}
	if want := []byte{CmdGetProtocolVersion}; !reflect.DeepEqual(tr.requests[0], want) {
		t.Errorf("request = % X, want % X", tr.requests[0], want)
	}
}

func TestUnsupportedCommandBecomesErrUnhandled(t *testing.T) {
	tr := &fakeTransport{respond: func(req []byte) []byte {
		resp := echo(req)
		resp[0] = CmdUnhandled
		return resp
	}}

	_, err := NewClient(tr).LayerCount(context.Background())
	if !errors.Is(err, ErrUnhandled) {
		t.Errorf("LayerCount() error = %v, want ErrUnhandled", err)
	}
}

func TestMismatchedEchoIsRejected(t *testing.T) {
	// A reply carrying someone else's command means the request/response
	// stream has desynchronized; trusting the payload would corrupt state.
	tr := &fakeTransport{respond: func(req []byte) []byte {
		resp := echo(req)
		resp[0] = CmdGetKeyboardValue
		return resp
	}}

	if _, err := NewClient(tr).LayerCount(context.Background()); err == nil {
		t.Error("LayerCount() succeeded on a mismatched echo, want an error")
	}
}

func TestTruncatedResponseIsRejected(t *testing.T) {
	tr := &fakeTransport{respond: func(req []byte) []byte {
		return []byte{req[0]} // no payload
	}}

	if _, err := NewClient(tr).ProtocolVersion(context.Background()); err == nil {
		t.Error("ProtocolVersion() succeeded on a truncated response, want an error")
	}
}

func TestKeycodeCommandWireFormat(t *testing.T) {
	tr := &fakeTransport{respond: func(req []byte) []byte {
		return respondWith(req, 4, 0x41, 0x2C)
	}}
	client := NewClient(tr)
	ctx := context.Background()

	got, err := client.GetKeycode(ctx, 2, 3, 5)
	if err != nil {
		t.Fatalf("GetKeycode() error = %v", err)
	}
	if got != 0x412C {
		t.Errorf("GetKeycode() = 0x%04X, want 0x412C", got)
	}
	if want := []byte{CmdDynamicKeymapGetKeycode, 2, 3, 5}; !reflect.DeepEqual(tr.requests[0], want) {
		t.Errorf("get request = % X, want % X", tr.requests[0], want)
	}

	if err := client.SetKeycode(ctx, 1, 4, 6, 0x00E0); err != nil {
		t.Fatalf("SetKeycode() error = %v", err)
	}
	want := []byte{CmdDynamicKeymapSetKeycode, 1, 4, 6, 0x00, 0xE0}
	if !reflect.DeepEqual(tr.requests[1], want) {
		t.Errorf("set request = % X, want % X", tr.requests[1], want)
	}
}

func TestEncoderCommandWireFormat(t *testing.T) {
	tr := &fakeTransport{}
	client := NewClient(tr)
	ctx := context.Background()

	if err := client.SetEncoder(ctx, 0, 1, true, 0x00A9); err != nil {
		t.Fatalf("SetEncoder() clockwise error = %v", err)
	}
	if err := client.SetEncoder(ctx, 0, 1, false, 0x00AA); err != nil {
		t.Fatalf("SetEncoder() counter-clockwise error = %v", err)
	}

	wantCW := []byte{CmdDynamicKeymapSetEncoder, 0, 1, 1, 0x00, 0xA9}
	wantCCW := []byte{CmdDynamicKeymapSetEncoder, 0, 1, 0, 0x00, 0xAA}
	if !reflect.DeepEqual(tr.requests[0], wantCW) {
		t.Errorf("clockwise request = % X, want % X", tr.requests[0], wantCW)
	}
	if !reflect.DeepEqual(tr.requests[1], wantCCW) {
		t.Errorf("counter-clockwise request = % X, want % X", tr.requests[1], wantCCW)
	}
}

// TestReadLayerChunksAndReassembles covers the buffer paging that a full-layer
// read depends on: a 5x16 layer is 160 bytes, well past one 28-byte report.
func TestReadLayerChunksAndReassembles(t *testing.T) {
	const (
		rows, cols = 5, 16
		layer      = 1
		layerBytes = rows * cols * 2
	)

	// A synthetic keymap where every byte equals its own offset, so a
	// misplaced chunk shows up as wrong data rather than passing by luck.
	store := make([]byte, layerBytes*2)
	for i := range store {
		store[i] = byte(i)
	}

	tr := &fakeTransport{respond: func(req []byte) []byte {
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		size := int(req[3])
		return respondWith(req, 4, store[offset:offset+size]...)
	}}

	got, err := NewClient(tr).ReadLayer(context.Background(), layer, rows, cols)
	if err != nil {
		t.Fatalf("ReadLayer() error = %v", err)
	}
	if len(got) != rows*cols {
		t.Fatalf("ReadLayer() returned %d keycodes, want %d", len(got), rows*cols)
	}

	for i, keycode := range got {
		offset := layer*layerBytes + i*2
		want := binary.BigEndian.Uint16(store[offset:])
		if keycode != want {
			t.Fatalf("keycode %d = 0x%04X, want 0x%04X", i, keycode, want)
		}
	}

	// Every chunk must fit in one report and the reads must tile the layer
	// exactly, with no gap or overlap.
	next := layer * layerBytes
	for i, req := range tr.requests {
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		size := int(req[3])
		if size > MaxPayload {
			t.Errorf("request %d asked for %d bytes, over the %d-byte maximum", i, size, MaxPayload)
		}
		if offset != next {
			t.Errorf("request %d started at offset %d, want %d", i, offset, next)
		}
		next = offset + size
	}
	if end := layer*layerBytes + layerBytes; next != end {
		t.Errorf("reads ended at offset %d, want %d", next, end)
	}
}

func TestReadLayerRejectsEmptyMatrix(t *testing.T) {
	if _, err := NewClient(&fakeTransport{}).ReadLayer(context.Background(), 0, 0, 16); err == nil {
		t.Error("ReadLayer() accepted a zero-row matrix, want an error")
	}
}

func TestCustomGetRejectsOversizedReads(t *testing.T) {
	client := NewClient(&fakeTransport{})
	if _, err := client.CustomGet(context.Background(), ChannelRGBMatrix, ValBrightness, MaxPayload+1); err == nil {
		t.Error("CustomGet() accepted an oversized read, want an error")
	}
}
