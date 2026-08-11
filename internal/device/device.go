// Package device discovers QMK raw-HID keyboard interfaces and carries VIA
// reports to and from them.
//
// Discovery keys off the vendor-defined usage page that QMK reserves for raw
// HID rather than a product-ID allowlist, so any VIA-capable board is reachable
// without a firmware-specific table.
package device

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sstallion/go-hid"
)

const (
	// RawUsagePage and RawUsage identify the vendor-defined HID interface that
	// QMK exposes for VIA traffic. These are identical on every QMK board.
	RawUsagePage = 0xFF60
	RawUsage     = 0x61

	// ReportSize is the VIA report length. Every request and response is
	// exactly this many bytes.
	ReportSize = 32

	defaultReadTimeout = 2 * time.Second

	// drainTimeout bounds each read while clearing the queue. It is short
	// because a healthy queue is already empty, and a drain sits in the path of
	// a user-visible retry.
	drainTimeout = 50 * time.Millisecond

	// maxDrainReports caps the discard loop so a keyboard streaming reports
	// cannot spin here forever.
	maxDrainReports = 8
)

// ErrNotFound reports that no QMK raw-HID interface is attached. The most
// common cause by far is a keyboard connected over Bluetooth, which does not
// carry the VIA endpoint.
var ErrNotFound = errors.New(
	"no QMK raw HID interface found: connect the keyboard with its USB cable " +
		"(the VIA endpoint is not exposed over Bluetooth) and, on boards with a " +
		"wireless/wired selector, set it to Cable")

// Info describes a discovered raw-HID interface.
type Info struct {
	Path         string `json:"path"`
	VendorID     string `json:"vendor_id"`
	ProductID    string `json:"product_id"`
	Product      string `json:"product,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	SerialNumber string `json:"serial_number,omitempty"`
	Interface    int    `json:"interface"`
}

func newInfo(di *hid.DeviceInfo) Info {
	return Info{
		Path:         di.Path,
		VendorID:     fmt.Sprintf("0x%04X", di.VendorID),
		ProductID:    fmt.Sprintf("0x%04X", di.ProductID),
		Product:      di.ProductStr,
		Manufacturer: di.MfrStr,
		SerialNumber: di.SerialNbr,
		Interface:    di.InterfaceNbr,
	}
}

// Init prepares the underlying hidapi library. Call Shutdown when finished.
func Init() error {
	// Must precede any enumeration: hidapi hands back wide-character strings
	// that cannot be converted under the default "C" locale.
	ensureUTF8Locale()
	return hid.Init()
}

// Shutdown releases hidapi resources.
func Shutdown() error { return hid.Exit() }

// Filter narrows discovery to a subset of the attached QMK keyboards. The zero
// value matches every one of them, which is the right default: the raw-HID
// usage page already excludes non-QMK devices, so no vendor allowlist is needed
// to find a board.
//
// A filter only matters when several QMK keyboards are attached at once.
type Filter struct {
	// VendorID matches a USB vendor ID exactly. Zero disables the check.
	VendorID uint16
	// Manufacturer matches case-insensitively as a substring of the device's
	// USB manufacturer string. Empty disables the check. Matching the string
	// the device reports about itself keeps this working for any vendor,
	// rather than only those in a hardcoded ID table.
	Manufacturer string
}

// Matches reports whether an interface with the given identity satisfies f.
func (f Filter) Matches(vendorID uint16, manufacturer string) bool {
	if f.VendorID != 0 && vendorID != f.VendorID {
		return false
	}
	if f.Manufacturer == "" {
		return true
	}
	return strings.Contains(
		strings.ToLower(manufacturer),
		strings.ToLower(f.Manufacturer),
	)
}

// Describe renders the filter for error messages. It returns "" when the filter
// matches everything.
func (f Filter) Describe() string {
	switch {
	case f.VendorID != 0 && f.Manufacturer != "":
		return fmt.Sprintf("vendor 0x%04X and manufacturer %q", f.VendorID, f.Manufacturer)
	case f.VendorID != 0:
		return fmt.Sprintf("vendor 0x%04X", f.VendorID)
	case f.Manufacturer != "":
		return fmt.Sprintf("manufacturer %q", f.Manufacturer)
	}
	return ""
}

// Discover returns every attached QMK raw-HID interface that satisfies the
// filter. Pass the zero Filter to list them all.
func Discover(filter Filter) (found []Info, err error) {
	// go-hid panics rather than erroring when a device string will not convert
	// under the current locale. Init installs a UTF-8 locale to prevent that,
	// but an unattainable locale must not be able to kill a long-running
	// server, so an unrelated device's name degrades to an error here.
	defer func() {
		if r := recover(); r != nil {
			found, err = nil, fmt.Errorf(
				"enumerating HID devices: the C library could not decode a device name (%v); "+
					"set LANG or LC_CTYPE to a UTF-8 locale, or pass -vendor to skip the "+
					"offending device", r)
		}
	}()

	// hidapi treats a zero vendor ID as "any", which is exactly the zero
	// Filter's meaning, so this narrows in the driver when it usefully can.
	err = hid.Enumerate(filter.VendorID, hid.ProductIDAny, func(di *hid.DeviceInfo) error {
		if di.UsagePage != RawUsagePage || di.Usage != RawUsage {
			return nil
		}
		if !filter.Matches(di.VendorID, di.MfrStr) {
			return nil
		}
		found = append(found, newInfo(di))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("enumerating HID devices: %w", err)
	}
	return found, nil
}

// ExplainEmpty returns the most useful error for a discovery that found
// nothing.
//
// "Nothing is plugged in" and "your filter excluded it" are fixed in completely
// different ways, and the Bluetooth advice in ErrNotFound is actively
// misleading in the second case, so the two are distinguished by re-running the
// search unfiltered.
func ExplainEmpty(filter Filter) error {
	desc := filter.Describe()
	if desc == "" {
		return ErrNotFound
	}
	all, err := Discover(Filter{})
	if err != nil || len(all) == 0 {
		return ErrNotFound
	}
	return fmt.Errorf(
		"no attached QMK keyboard matches %s; %d attached but filtered out: %s. "+
			"Drop -vendor to use the first one",
		desc, len(all), summarize(all))
}

// summarize names the discovered keyboards for an error message.
func summarize(devices []Info) string {
	names := make([]string, 0, len(devices))
	for _, d := range devices {
		names = append(names, fmt.Sprintf("%q (vendor %s)", d.Product, d.VendorID))
	}
	return strings.Join(names, ", ")
}

// Options configures which keyboard a Manager binds to.
type Options struct {
	// Filter narrows discovery when more than one QMK keyboard is attached.
	// The zero value matches any of them.
	Filter Filter
	// Serial pins the Manager to one keyboard by serial number. Empty means
	// the first match wins.
	Serial string
	// ReadTimeout bounds how long a single response read may block. Zero
	// selects a sensible default.
	ReadTimeout time.Duration
}

// Manager owns a lazily-opened connection to one keyboard.
//
// The connection is opened on first use and reopened automatically after a
// cable unplug, so callers never have to reason about USB churn. All traffic is
// serialized: VIA is strictly request/response with no way to correlate an
// out-of-order reply.
type Manager struct {
	opts Options

	mu   sync.Mutex
	dev  *hid.Device
	info Info
}

// NewManager returns a Manager bound by opts. No device is opened yet.
func NewManager(opts Options) *Manager {
	if opts.ReadTimeout <= 0 {
		opts.ReadTimeout = defaultReadTimeout
	}
	return &Manager{opts: opts}
}

// Info returns the descriptor of the currently connected keyboard, opening it
// if necessary.
func (m *Manager) Info(ctx context.Context) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensureOpenLocked(); err != nil {
		return Info{}, err
	}
	return m.info, nil
}

// Close releases the device handle. The Manager stays usable; the next call
// reopens it.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closeLocked()
}

// Transact sends one VIA request and returns the raw response report. The
// request is padded to ReportSize; the response is always ReportSize bytes.
func (m *Manager) Transact(ctx context.Context, req []byte) ([]byte, error) {
	if len(req) == 0 {
		return nil, errors.New("empty VIA request")
	}
	if len(req) > ReportSize {
		return nil, fmt.Errorf("VIA request of %d bytes exceeds the %d-byte report size", len(req), ReportSize)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	resp, err := m.transactLocked(ctx, req)
	if err == nil {
		return resp, nil
	}
	// A handle does not survive an unplug/replug cycle. Drop it and retry once
	// so a reconnected cable heals without operator intervention.
	m.closeLocked()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	resp, retryErr := m.transactLocked(ctx, req)
	if retryErr != nil {
		return nil, fmt.Errorf("%w (retry after reconnect also failed: %v)", err, retryErr)
	}
	return resp, nil
}

// Drain discards responses left buffered by an exchange that was abandoned
// after the keyboard had already replied, and reports how many it dropped.
//
// VIA carries no sequence numbers, so a late reply is indistinguishable from
// the next one: without this, a single interrupted transaction leaves every
// later read one answer behind for the life of the connection.
//
// Reads use a short timeout because the queue is expected to be empty; the
// first timeout means it has been emptied.
func (m *Manager) Drain(ctx context.Context) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.dev == nil {
		return 0
	}

	buf := make([]byte, ReportSize)
	dropped := 0
	for range maxDrainReports {
		if ctx.Err() != nil {
			break
		}
		n, err := m.dev.ReadWithTimeout(buf, drainTimeout)
		if err != nil || n == 0 {
			break
		}
		dropped++
	}
	return dropped
}

func (m *Manager) transactLocked(ctx context.Context, req []byte) ([]byte, error) {
	if err := m.ensureOpenLocked(); err != nil {
		return nil, err
	}

	// hidapi expects a leading report-ID byte. QMK's raw endpoint uses report
	// ID 0, so the payload is offset by one and the report is one byte longer.
	out := make([]byte, ReportSize+1)
	copy(out[1:], req)
	if _, err := m.dev.Write(out); err != nil {
		return nil, fmt.Errorf("writing VIA report: %w", err)
	}

	in := make([]byte, ReportSize)
	n, err := m.dev.ReadWithTimeout(in, m.readTimeout(ctx))
	if err != nil {
		return nil, fmt.Errorf("reading VIA report: %w", err)
	}
	if n == 0 {
		return nil, errors.New("timed out waiting for a VIA response")
	}
	return in[:n], nil
}

// readTimeout clamps the configured timeout to the context deadline so a
// cancelled call does not block for the full HID timeout.
func (m *Manager) readTimeout(ctx context.Context) time.Duration {
	timeout := m.opts.ReadTimeout
	deadline, ok := ctx.Deadline()
	if !ok {
		return timeout
	}
	if remaining := time.Until(deadline); remaining < timeout {
		return remaining
	}
	return timeout
}

func (m *Manager) ensureOpenLocked() error {
	if m.dev != nil {
		return nil
	}

	candidates, err := Discover(m.opts.Filter)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		return ExplainEmpty(m.opts.Filter)
	}

	target, err := selectCandidate(candidates, m.opts.Serial)
	if err != nil {
		return err
	}

	dev, err := hid.OpenPath(target.Path)
	if err != nil {
		return fmt.Errorf("opening %s (%s): %w", target.Product, target.Path, err)
	}
	m.dev = dev
	m.info = target
	return nil
}

func selectCandidate(candidates []Info, serial string) (Info, error) {
	if serial == "" {
		return candidates[0], nil
	}
	for _, c := range candidates {
		if c.SerialNumber == serial {
			return c, nil
		}
	}
	return Info{}, fmt.Errorf("no attached keyboard has serial number %q", serial)
}

func (m *Manager) closeLocked() error {
	if m.dev == nil {
		return nil
	}
	err := m.dev.Close()
	m.dev = nil
	m.info = Info{}
	return err
}
