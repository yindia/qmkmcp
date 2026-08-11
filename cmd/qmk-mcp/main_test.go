package main

import (
	"testing"

	"github.com/yindia/qmkmcp/internal/device"
)

func TestParseVendor(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    device.Filter
		wantErr bool
	}{
		// The default is deliberately unfiltered: the raw-HID usage page
		// already excludes non-QMK devices, so privileging a vendor would only
		// hide boards this server can drive perfectly well.
		{"the default matches every vendor", "any", device.Filter{}, false},
		{"any is case-insensitive", "ANY", device.Filter{}, false},
		{"an empty value matches every vendor", "", device.Filter{}, false},
		{"surrounding space is ignored", "  any  ", device.Filter{}, false},

		{"a hex ID is a vendor ID", "0x3434", device.Filter{VendorID: 0x3434}, false},
		{"an uppercase hex prefix is accepted", "0X1209", device.Filter{VendorID: 0x1209}, false},
		{"a value wider than 16 bits is rejected", "0x123456", device.Filter{}, true},
		{"a prefixed non-hex value is rejected", "0xzz", device.Filter{}, true},

		// Any vendor is addressable by name, with no ID table to maintain.
		{"a bare name matches the manufacturer", "keychron", device.Filter{Manufacturer: "keychron"}, false},
		{"case is preserved and compared case-insensitively later", "Keychron", device.Filter{Manufacturer: "Keychron"}, false},
		{"a vendor this program has never heard of works too", "Wooting", device.Filter{Manufacturer: "Wooting"}, false},
		{"a name that happens to be hex is still a name", "ada", device.Filter{Manufacturer: "ada"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseVendor(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseVendor(%q) = %+v, want an error", tt.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseVendor(%q) error = %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("parseVendor(%q) = %+v, want %+v", tt.input, got, tt.want)
			}
		})
	}
}
