// Command qmk-mcp serves any QMK/VIA-capable keyboard to MCP clients over
// stdio.
//
// No vendor is privileged: discovery keys off the raw-HID usage page that QMK
// reserves for VIA, so any board running VIA-enabled QMK firmware works without
// a firmware- or vendor-specific table.
//
// The keyboard must be attached by USB cable: QMK's raw HID interface, which
// carries the VIA protocol, is not exposed over Bluetooth.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/yindia/qmkmcp/internal/device"
	"github.com/yindia/qmkmcp/internal/mcpserver"
)

// Default matrix geometry. VIA does not report the switch matrix shape, so
// full-layer keymap reads need it supplied.
//
// 5x15 is the common 65% layout, verified against a Keychron K6 Pro: 15 columns
// covers the alphas plus the right-hand navigation column. Boards differ, so
// check the grid against your keyboard's QMK definition and override with
// --matrix-rows/--matrix-cols if it comes back misaligned. A wrong column count
// shifts every row, which is obvious in the output: Tab lands at the end of the
// first row instead of the start of the second.
const (
	defaultMatrixRows = 5
	defaultMatrixCols = 15
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "qmk-mcp: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		allowWrite = flag.Bool("allow-write", false,
			"register the tools that modify the keyboard (remap keys, set macros, change lighting, reset)")
		vendorFlag = flag.String("vendor", "any",
			"narrow discovery when several QMK keyboards are attached: 'any', a hex "+
				"vendor ID such as 0x3434, or a manufacturer name to match (e.g. 'keychron')")
		serial = flag.String("serial", "",
			"pin the server to one keyboard by USB serial number")
		matrixRows = flag.Int("matrix-rows", defaultMatrixRows,
			"switch matrix row count, used for full-layer keymap reads")
		matrixCols = flag.Int("matrix-cols", defaultMatrixCols,
			"switch matrix column count, used for full-layer keymap reads")
		list = flag.Bool("list", false,
			"list attached QMK raw-HID keyboards and exit, instead of serving MCP")
		showVersion = flag.Bool("version", false,
			"print the version and exit")
	)
	flag.Parse()

	// Answered before touching HID so it works anywhere, including a package
	// manager's smoke test where no keyboard is attached.
	if *showVersion {
		fmt.Printf("qmk-mcp %s\n", mcpserver.Version)
		return nil
	}

	filter, err := parseVendor(*vendorFlag)
	if err != nil {
		return err
	}
	if *matrixRows < 1 || *matrixCols < 1 {
		return fmt.Errorf("matrix dimensions must be positive, got %dx%d", *matrixRows, *matrixCols)
	}

	if err := device.Init(); err != nil {
		return fmt.Errorf("initializing HID: %w", err)
	}
	defer device.Shutdown()

	if *list {
		return listDevices(filter)
	}

	srv := mcpserver.New(mcpserver.Config{
		Filter:     filter,
		Serial:     *serial,
		AllowWrite: *allowWrite,
		MatrixRows: *matrixRows,
		MatrixCols: *matrixCols,
	})
	defer srv.Close()

	// stdout belongs to the MCP protocol, so every diagnostic goes to stderr.
	mode := "read-only"
	if *allowWrite {
		mode = "writes enabled"
	}
	fmt.Fprintf(os.Stderr, "qmk-mcp %s serving on stdio (%s)\n", mcpserver.Version, mode)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := srv.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func listDevices(filter device.Filter) error {
	found, err := device.Discover(filter)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return device.ExplainEmpty(filter)
	}
	for _, d := range found {
		fmt.Printf("%s %s  vid=%s pid=%s  serial=%s\n  path: %s\n",
			d.Manufacturer, d.Product, d.VendorID, d.ProductID, d.SerialNumber, d.Path)
	}
	return nil
}

// parseVendor turns the -vendor flag into a discovery filter.
//
// A "0x"-prefixed value is a USB vendor ID; anything else is matched against
// the manufacturer string the keyboard reports about itself. Keying names off
// the device's own string keeps every vendor addressable without this program
// carrying an ID table it would have to be taught. The prefix is required
// because a bare value is ambiguous: "ada" is both a plausible manufacturer
// name and a valid hex number.
func parseVendor(s string) (device.Filter, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.EqualFold(trimmed, "any") {
		return device.Filter{}, nil
	}

	if digits, ok := strings.CutPrefix(strings.ToLower(trimmed), "0x"); ok {
		v, err := strconv.ParseUint(digits, 16, 16)
		if err != nil {
			return device.Filter{}, fmt.Errorf(
				"invalid -vendor %q: %q is not a 16-bit hex vendor ID", s, digits)
		}
		return device.Filter{VendorID: uint16(v)}, nil
	}

	return device.Filter{Manufacturer: trimmed}, nil
}
