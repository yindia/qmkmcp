package via

import (
	"fmt"
	"strconv"
	"strings"
)

// Parametric keycode range bases, taken from QMK's
// data/constants/keycodes/keycodes_0.0.1.hjson.
const (
	qkMods           uint16 = 0x0100
	qkModTap         uint16 = 0x2000
	qkLayerTap       uint16 = 0x4000
	qkTo             uint16 = 0x5200
	qkMomentary      uint16 = 0x5220
	qkDefLayer       uint16 = 0x5240
	qkToggleLayer    uint16 = 0x5260
	qkOneShotLayer   uint16 = 0x5280
	qkLayerTapToggle uint16 = 0x52C0

	layerMask   uint16 = 0x001F // layer index width for the QK_TO family
	ltLayerMask uint16 = 0x000F // LT() packs the layer into four bits
	modMask     uint16 = 0x1F00
	basicMask   uint16 = 0x00FF
)

// Modifier bits used by the QK_MODS and QK_MOD_TAP ranges.
const (
	modCtrl  uint16 = 0x01
	modShift uint16 = 0x02
	modAlt   uint16 = 0x04
	modGUI   uint16 = 0x08
	modRight uint16 = 0x10
)

type keycodeEntry struct {
	Code    uint16
	Name    string
	Label   string
	Aliases []string
}

// KeycodeInfo describes one keycode for discovery purposes.
type KeycodeInfo struct {
	Name    string   `json:"name"`
	Code    string   `json:"code"`
	Label   string   `json:"label,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
}

var (
	codeByName = map[string]uint16{}
	nameByCode = map[uint16]string{}
)

func init() {
	for _, e := range basicKeycodes {
		nameByCode[e.Code] = e.Name
		codeByName[e.Name] = e.Code
		for _, alias := range e.Aliases {
			codeByName[alias] = e.Code
		}
	}
}

// BasicKeycodes returns every known basic keycode, ordered by value.
func BasicKeycodes() []KeycodeInfo {
	out := make([]KeycodeInfo, 0, len(basicKeycodes))
	for _, e := range basicKeycodes {
		out = append(out, KeycodeInfo{
			Name:    e.Name,
			Code:    fmt.Sprintf("0x%04X", e.Code),
			Label:   e.Label,
			Aliases: e.Aliases,
		})
	}
	return out
}

// layerFunctions maps the single-argument layer helpers onto their range bases.
var layerFunctions = map[string]uint16{
	"MO":  qkMomentary,
	"TO":  qkTo,
	"TG":  qkToggleLayer,
	"DF":  qkDefLayer,
	"OSL": qkOneShotLayer,
	"TT":  qkLayerTapToggle,
}

// modFunctions maps the modifier-wrapper helpers onto their modifier bits.
var modFunctions = map[string]uint16{
	"LCTL": modCtrl, "LSFT": modShift, "LALT": modAlt, "LGUI": modGUI,
	"RCTL": modCtrl | modRight, "RSFT": modShift | modRight,
	"RALT": modAlt | modRight, "RGUI": modGUI | modRight,
	// QMK's terse aliases for the left-hand modifiers.
	"C": modCtrl, "S": modShift, "A": modAlt, "G": modGUI,
	"LOPT": modAlt, "ROPT": modAlt | modRight,
	"LCMD": modGUI, "RCMD": modGUI | modRight,
	"LWIN": modGUI, "RWIN": modGUI | modRight,
}

// modNames renders modifier bits back to a helper name, longest form first so
// KeycodeName round-trips to something readable.
var modNames = []struct {
	bits uint16
	name string
}{
	{modCtrl, "LCTL"}, {modShift, "LSFT"}, {modAlt, "LALT"}, {modGUI, "LGUI"},
	{modCtrl | modRight, "RCTL"}, {modShift | modRight, "RSFT"},
	{modAlt | modRight, "RALT"}, {modGUI | modRight, "RGUI"},
}

// ParseKeycode resolves a keycode from a QMK name, a helper expression such as
// MO(1) or LCTL(KC_A), or a numeric literal like 0x4A or 74.
func ParseKeycode(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty keycode")
	}

	if code, ok := codeByName[strings.ToUpper(s)]; ok {
		return code, nil
	}

	if name, arg, ok := splitCall(s); ok {
		return parseCall(name, arg)
	}

	if code, err := parseNumeric(s); err == nil {
		return code, nil
	}
	return 0, fmt.Errorf("unknown keycode %q: expected a QMK name (KC_A), a helper (MO(1), LT(1,KC_A), LCTL(KC_A)), or a number (0x04)", s)
}

// splitCall decomposes "NAME(args)" into its parts.
func splitCall(s string) (name, arg string, ok bool) {
	open := strings.Index(s, "(")
	if open <= 0 || !strings.HasSuffix(s, ")") {
		return "", "", false
	}
	return strings.ToUpper(strings.TrimSpace(s[:open])), s[open+1 : len(s)-1], true
}

func parseCall(name, arg string) (uint16, error) {
	if base, ok := layerFunctions[name]; ok {
		layer, err := parseLayer(arg, layerMask)
		if err != nil {
			return 0, fmt.Errorf("%s(): %w", name, err)
		}
		return base | layer, nil
	}

	if mods, ok := modFunctions[name]; ok {
		inner, err := ParseKeycode(arg)
		if err != nil {
			return 0, fmt.Errorf("%s(): %w", name, err)
		}
		// Nested wrappers such as LSFT(LCTL(KC_A)) merge their modifier bits,
		// because QMK packs the whole combination into one keycode.
		if inner >= qkModTap {
			return 0, fmt.Errorf("%s() wraps a basic keycode or another modifier wrapper, got %q",
				name, strings.TrimSpace(arg))
		}
		return (mods << 8) | inner, nil
	}

	switch name {
	case "LT":
		return parseLayerTap(arg)
	case "MT":
		return parseModTap(arg)
	}
	return 0, fmt.Errorf("unknown keycode helper %q", name)
}

// parseLayerTap handles LT(layer, keycode): hold for the layer, tap for the key.
func parseLayerTap(arg string) (uint16, error) {
	layerArg, keyArg, ok := strings.Cut(arg, ",")
	if !ok {
		return 0, fmt.Errorf("LT() needs two arguments, as in LT(1,KC_SPACE)")
	}
	layer, err := parseLayer(layerArg, ltLayerMask)
	if err != nil {
		return 0, fmt.Errorf("LT(): %w", err)
	}
	inner, err := ParseKeycode(keyArg)
	if err != nil {
		return 0, fmt.Errorf("LT(): %w", err)
	}
	if inner > basicMask {
		return 0, fmt.Errorf("LT() taps basic keycodes only, got %q", strings.TrimSpace(keyArg))
	}
	return qkLayerTap | (layer << 8) | inner, nil
}

// parseModTap handles MT(mod, keycode): hold for the modifier, tap for the key.
func parseModTap(arg string) (uint16, error) {
	modArg, keyArg, ok := strings.Cut(arg, ",")
	if !ok {
		return 0, fmt.Errorf("MT() needs two arguments, as in MT(LCTL,KC_ESC)")
	}
	mods, ok := modFunctions[strings.ToUpper(strings.TrimSpace(modArg))]
	if !ok {
		return 0, fmt.Errorf("MT(): unknown modifier %q", strings.TrimSpace(modArg))
	}
	inner, err := ParseKeycode(keyArg)
	if err != nil {
		return 0, fmt.Errorf("MT(): %w", err)
	}
	if inner > basicMask {
		return 0, fmt.Errorf("MT() taps basic keycodes only, got %q", strings.TrimSpace(keyArg))
	}
	return qkModTap | (mods << 8) | inner, nil
}

func parseLayer(s string, mask uint16) (uint16, error) {
	layer, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	if err != nil {
		return 0, fmt.Errorf("layer %q is not a number", strings.TrimSpace(s))
	}
	if uint16(layer) > mask {
		return 0, fmt.Errorf("layer %d is above the maximum of %d for this helper", layer, mask)
	}
	return uint16(layer), nil
}

func parseNumeric(s string) (uint16, error) {
	base, digits := 10, s
	if lower := strings.ToLower(s); strings.HasPrefix(lower, "0x") {
		base, digits = 16, s[2:]
	}
	v, err := strconv.ParseUint(digits, base, 16)
	if err != nil {
		return 0, err
	}
	return uint16(v), nil
}

// KeycodeName renders a keycode as the most readable QMK expression available,
// falling back to a hex literal for values this package does not model.
func KeycodeName(code uint16) string {
	if name, ok := nameByCode[code]; ok {
		return name
	}
	if name, ok := layerFunctionName(code); ok {
		return name
	}
	if code >= qkLayerTap && code < qkLayerTap+0x1000 {
		layer := (code >> 8) & ltLayerMask
		return fmt.Sprintf("LT(%d,%s)", layer, KeycodeName(code&basicMask))
	}
	if code >= qkModTap && code < qkModTap+0x2000 {
		if name, ok := modWrapped("MT", code, true); ok {
			return name
		}
	}
	if code >= qkMods && code < qkModTap {
		if name, ok := modWrapped("", code, false); ok {
			return name
		}
	}
	return fmt.Sprintf("0x%04X", code)
}

func layerFunctionName(code uint16) (string, bool) {
	for _, f := range []struct {
		base uint16
		name string
	}{
		{qkTo, "TO"}, {qkMomentary, "MO"}, {qkDefLayer, "DF"},
		{qkToggleLayer, "TG"}, {qkOneShotLayer, "OSL"}, {qkLayerTapToggle, "TT"},
	} {
		if code >= f.base && code <= f.base+layerMask {
			return fmt.Sprintf("%s(%d)", f.name, code-f.base), true
		}
	}
	return "", false
}

// modWrapped renders a modifier-carrying keycode. When asModTap is set the
// result is MT(MOD,KC); otherwise modifiers nest as MOD(KC).
func modWrapped(prefix string, code uint16, asModTap bool) (string, bool) {
	mods := (code & modMask) >> 8
	inner := KeycodeName(code & basicMask)

	if asModTap {
		for _, m := range modNames {
			if m.bits == mods {
				return fmt.Sprintf("%s(%s,%s)", prefix, m.name, inner), true
			}
		}
		return "", false
	}

	// Nest one wrapper per modifier bit so multi-modifier codes stay readable.
	result := inner
	applied := false
	for _, m := range modNames {
		// Skip the right-hand variants unless the right-hand bit is set, and
		// vice versa, so each bit is emitted exactly once.
		if m.bits&modRight != mods&modRight {
			continue
		}
		if mods&m.bits&^modRight != 0 {
			result = fmt.Sprintf("%s(%s)", m.name, result)
			applied = true
		}
	}
	return result, applied
}
