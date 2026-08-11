package device

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSelectCandidate(t *testing.T) {
	candidates := []Info{
		{Path: "a", SerialNumber: "AAA", Product: "First"},
		{Path: "b", SerialNumber: "BBB", Product: "Second"},
	}

	tests := []struct {
		name     string
		serial   string
		wantPath string
		wantErr  bool
	}{
		{"no serial takes the first match", "", "a", false},
		{"a serial selects that keyboard", "BBB", "b", false},
		{"an unknown serial is an error rather than a silent fallback", "CCC", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := selectCandidate(candidates, tt.serial)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("selectCandidate(%q) = %+v, want an error", tt.serial, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("selectCandidate(%q) error = %v", tt.serial, err)
			}
			if got.Path != tt.wantPath {
				t.Errorf("selected path = %q, want %q", got.Path, tt.wantPath)
			}
		})
	}
}

// TestFilterMatches pins the behaviour that makes this server vendor-agnostic:
// the zero filter accepts every QMK board, and a named vendor is matched
// against the manufacturer string the device reports rather than a hardcoded
// table of USB vendor IDs.
func TestFilterMatches(t *testing.T) {
	tests := []struct {
		name         string
		filter       Filter
		vendorID     uint16
		manufacturer string
		want         bool
	}{
		{"the zero filter accepts any vendor", Filter{}, 0x3434, "Keychron", true},
		{"the zero filter accepts an unknown vendor", Filter{}, 0xFEED, "Some Keeb Co", true},
		{"the zero filter accepts a blank manufacturer", Filter{}, 0x0001, "", true},

		{"a matching vendor ID passes", Filter{VendorID: 0x3434}, 0x3434, "Keychron", true},
		{"a different vendor ID is excluded", Filter{VendorID: 0x3434}, 0xFEED, "Keychron", false},

		{"a manufacturer name matches exactly", Filter{Manufacturer: "Keychron"}, 0x3434, "Keychron", true},
		{"manufacturer matching ignores case", Filter{Manufacturer: "keychron"}, 0x3434, "Keychron", true},
		{"manufacturer matching is a substring", Filter{Manufacturer: "wooting"}, 0x31E3, "Wooting Technologies", true},
		{"a different manufacturer is excluded", Filter{Manufacturer: "keychron"}, 0xFEED, "Wooting", false},
		{"a blank manufacturer cannot match a name", Filter{Manufacturer: "keychron"}, 0x3434, "", false},

		{"both fields must match", Filter{VendorID: 0x3434, Manufacturer: "keychron"}, 0x3434, "Keychron", true},
		{"a matching name with the wrong ID is excluded", Filter{VendorID: 0x3434, Manufacturer: "keychron"}, 0xFEED, "Keychron", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.filter.Matches(tt.vendorID, tt.manufacturer)
			if got != tt.want {
				t.Errorf("Filter%+v.Matches(0x%04X, %q) = %v, want %v",
					tt.filter, tt.vendorID, tt.manufacturer, got, tt.want)
			}
		})
	}
}

func TestFilterDescribe(t *testing.T) {
	// An empty description is what tells the caller not to blame the filter
	// when nothing is found.
	if got := (Filter{}).Describe(); got != "" {
		t.Errorf("the zero filter describes itself as %q, want the empty string", got)
	}
	for _, f := range []Filter{
		{VendorID: 0x3434},
		{Manufacturer: "keychron"},
		{VendorID: 0x3434, Manufacturer: "keychron"},
	} {
		if got := f.Describe(); got == "" {
			t.Errorf("Filter%+v describes itself as empty, want a description", f)
		}
	}
}

// TestDiscoverSurvivesNonASCIIDeviceNames guards a crash that only appears once
// discovery stops filtering by vendor.
//
// go-hid converts hidapi's wide-character strings with wcstombs, which panics
// under the default "C" locale on the first non-ASCII byte. Enumerating every
// HID device on the machine reaches consumer peripherals whose names routinely
// carry a curly apostrophe ("Alex's Magic Mouse"), so an unfiltered Discover
// used to abort the process. Init installs a UTF-8 locale; Discover recovers if
// that fails.
//
// This exercises real hardware enumeration, so it asserts only that the call
// returns rather than crashing, whatever is plugged in.
func TestDiscoverSurvivesNonASCIIDeviceNames(t *testing.T) {
	if err := Init(); err != nil {
		t.Skipf("HID unavailable: %v", err)
	}
	t.Cleanup(func() { Shutdown() })

	// The zero filter is the default, and the only one that walks every device.
	if _, err := Discover(Filter{}); err != nil {
		t.Errorf("unfiltered Discover() error = %v, want it to complete", err)
	}
}

// TestEnsureUTF8LocaleIsIdempotent covers the case where the process starts
// without LANG set, which is normal for an MCP server spawned by a client.
func TestEnsureUTF8LocaleIsIdempotent(t *testing.T) {
	ensureUTF8Locale()
	ensureUTF8Locale()

	// A second call must not undo the first: Discover depends on the encoding
	// staying multi-byte for the life of the process.
	if _, err := Discover(Filter{}); err != nil {
		t.Errorf("Discover() after repeated locale setup = %v, want success", err)
	}
}

// TestDrainOnAnUnopenedManagerIsSafe covers the path taken when a desync is
// detected before any device has been opened: Drain must report nothing to do
// rather than dereference a nil handle.
func TestDrainOnAnUnopenedManagerIsSafe(t *testing.T) {
	if got := NewManager(Options{}).Drain(context.Background()); got != 0 {
		t.Errorf("Drain() on an unopened manager = %d, want 0", got)
	}
}

// TestManagerSatisfiesDrainer keeps the resync path wired up: via.Client only
// recovers from a desync when its transport implements via.Drainer, and that is
// a silent interface assertion rather than a compile-time requirement.
func TestManagerSatisfiesDrainer(t *testing.T) {
	var m any = NewManager(Options{})
	if _, ok := m.(interface{ Drain(context.Context) int }); !ok {
		t.Error("Manager no longer implements Drain; via.Client can no longer resync")
	}
}

func TestTransactRejectsMalformedRequests(t *testing.T) {
	m := NewManager(Options{})
	ctx := context.Background()

	if _, err := m.Transact(ctx, nil); err == nil {
		t.Error("Transact() accepted an empty request, want an error")
	}
	// Anything longer than one report cannot be sent, and silently truncating
	// it would corrupt whatever command it carried.
	if _, err := m.Transact(ctx, make([]byte, ReportSize+1)); err == nil {
		t.Error("Transact() accepted an oversized request, want an error")
	}
}

func TestTransactHonoursACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Must fail on the cancelled context rather than going looking for hardware.
	if _, err := NewManager(Options{}).Transact(ctx, []byte{0x01}); err != context.Canceled {
		t.Errorf("Transact() error = %v, want context.Canceled", err)
	}
}

func TestReadTimeoutClampsToTheContextDeadline(t *testing.T) {
	m := NewManager(Options{ReadTimeout: time.Second})

	if got := m.readTimeout(context.Background()); got != time.Second {
		t.Errorf("readTimeout without a deadline = %v, want the configured 1s", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if got := m.readTimeout(ctx); got > 50*time.Millisecond {
		t.Errorf("readTimeout with a 50ms deadline = %v, want no more than 50ms", got)
	}
}

func TestNewManagerAppliesADefaultTimeout(t *testing.T) {
	if got := NewManager(Options{}).opts.ReadTimeout; got != defaultReadTimeout {
		t.Errorf("ReadTimeout = %v, want the %v default", got, defaultReadTimeout)
	}
}

// TestErrNotFoundExplainsBluetooth guards the single most useful piece of
// operator guidance in this package: the VIA endpoint does not exist over
// Bluetooth, which is how these keyboards are usually connected.
func TestErrNotFoundExplainsBluetooth(t *testing.T) {
	msg := strings.ToLower(ErrNotFound.Error())
	for _, want := range []string{"bluetooth", "usb", "cable"} {
		if !strings.Contains(msg, want) {
			t.Errorf("ErrNotFound does not mention %q: %s", want, ErrNotFound)
		}
	}
}

func TestCloseOnAnUnopenedManagerIsSafe(t *testing.T) {
	if err := NewManager(Options{}).Close(); err != nil {
		t.Errorf("Close() on an unopened manager = %v, want nil", err)
	}
}
