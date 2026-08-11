package via

import (
	"context"
	"encoding/binary"
	"reflect"
	"testing"
)

// fakeMacroDevice models the shared macro buffer and the paged commands used to
// read and write it.
type fakeMacroDevice struct {
	count  byte
	buffer []byte
	writes []int // payload size of each set-buffer command
}

func newFakeMacroDevice(count byte, size int) *fakeMacroDevice {
	return &fakeMacroDevice{count: count, buffer: make([]byte, size)}
}

func (f *fakeMacroDevice) transport() *fakeTransport {
	return &fakeTransport{respond: f.respond}
}

func (f *fakeMacroDevice) respond(req []byte) []byte {
	switch req[0] {
	case CmdMacroGetCount:
		return respondWith(req, 1, f.count)

	case CmdMacroGetBufferSize:
		return respondWith(req, 1, byte(len(f.buffer)>>8), byte(len(f.buffer)))

	case CmdMacroGetBuffer:
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		size := int(req[3])
		return respondWith(req, 4, f.buffer[offset:offset+size]...)

	case CmdMacroSetBuffer:
		offset := int(binary.BigEndian.Uint16(req[1:3]))
		size := int(req[3])
		copy(f.buffer[offset:], req[4:4+size])
		f.writes = append(f.writes, size)
		return echo(req)

	case CmdMacroReset:
		f.buffer = make([]byte, len(f.buffer))
		return echo(req)
	}

	resp := echo(req)
	resp[0] = CmdUnhandled
	return resp
}

func TestMacroDeviceRoundTrip(t *testing.T) {
	fake := newFakeMacroDevice(4, 256)
	client := NewClient(fake.transport())
	ctx := context.Background()

	macros := [][]Action{
		{{Type: ActionText, Text: "signature"}},
		{
			{Type: ActionDown, Key: "KC_LEFT_GUI"},
			{Type: ActionTap, Key: "KC_SPACE"},
			{Type: ActionUp, Key: "KC_LEFT_GUI"},
		},
		{},
		{{Type: ActionDelay, DelayMS: 500}, {Type: ActionText, Text: "late"}},
	}

	if err := client.WriteMacros(ctx, macros); err != nil {
		t.Fatalf("WriteMacros() error = %v", err)
	}
	got, err := client.ReadMacros(ctx)
	if err != nil {
		t.Fatalf("ReadMacros() error = %v", err)
	}
	if !reflect.DeepEqual(got, macros) {
		t.Errorf("ReadMacros() = %+v, want %+v", got, macros)
	}
}

// TestWriteMacroBufferPadsAndPages covers two firmware requirements at once:
// the buffer must be written in report-sized pages, and the trailing bytes must
// be zeroed or the firmware refuses to replay any macro.
func TestWriteMacroBufferPadsAndPages(t *testing.T) {
	fake := newFakeMacroDevice(4, 200)
	// Pre-dirty the buffer so padding has something to clear.
	for i := range fake.buffer {
		fake.buffer[i] = 0xAA
	}

	client := NewClient(fake.transport())
	if err := client.WriteMacroBuffer(context.Background(), []byte("hi\x00")); err != nil {
		t.Fatalf("WriteMacroBuffer() error = %v", err)
	}

	if got := string(fake.buffer[:3]); got != "hi\x00" {
		t.Errorf("buffer prefix = %q, want %q", got, "hi\x00")
	}
	for i, b := range fake.buffer[3:] {
		if b != 0 {
			t.Fatalf("byte %d = 0x%02X, want zero padding", i+3, b)
		}
	}
	if last := fake.buffer[len(fake.buffer)-1]; last != 0 {
		t.Errorf("final byte = 0x%02X; a non-zero final byte makes the firmware ignore all macros", last)
	}

	total := 0
	for i, size := range fake.writes {
		if size > MaxPayload-1 {
			t.Errorf("write %d carried %d bytes, over the per-report maximum", i, MaxPayload-1)
		}
		total += size
	}
	if total != len(fake.buffer) {
		t.Errorf("wrote %d bytes total, want the full %d-byte buffer", total, len(fake.buffer))
	}
}

func TestWriteMacrosRejectsTooManySlots(t *testing.T) {
	fake := newFakeMacroDevice(2, 128)
	client := NewClient(fake.transport())

	macros := [][]Action{{}, {}, {}}
	if err := client.WriteMacros(context.Background(), macros); err == nil {
		t.Error("WriteMacros() accepted more macros than the device has slots, want an error")
	}
}

func TestWriteMacroBufferRejectsOversizedData(t *testing.T) {
	fake := newFakeMacroDevice(2, 16)
	client := NewClient(fake.transport())

	if err := client.WriteMacroBuffer(context.Background(), make([]byte, 32)); err == nil {
		t.Error("WriteMacroBuffer() accepted data larger than the device buffer, want an error")
	}
}

func TestWriteMacrosClearsUnusedSlots(t *testing.T) {
	fake := newFakeMacroDevice(3, 128)
	client := NewClient(fake.transport())
	ctx := context.Background()

	// Writing fewer macros than there are slots must still leave every slot
	// addressable, so later slots read back empty rather than missing.
	if err := client.WriteMacros(ctx, [][]Action{{{Type: ActionText, Text: "a"}}}); err != nil {
		t.Fatalf("WriteMacros() error = %v", err)
	}
	got, err := client.ReadMacros(ctx)
	if err != nil {
		t.Fatalf("ReadMacros() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("ReadMacros() returned %d slots, want 3", len(got))
	}
	for i, slot := range got[1:] {
		if len(slot) != 0 {
			t.Errorf("slot %d = %+v, want empty", i+1, slot)
		}
	}
}
