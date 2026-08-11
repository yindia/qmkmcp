// Package via implements the VIA raw-HID protocol spoken by QMK keyboards.
//
// Command, channel, and value identifiers mirror quantum/via.h in the QMK
// firmware tree.
package via

// VIA command identifiers.
const (
	CmdGetProtocolVersion      byte = 0x01
	CmdGetKeyboardValue        byte = 0x02
	CmdSetKeyboardValue        byte = 0x03
	CmdDynamicKeymapGetKeycode byte = 0x04
	CmdDynamicKeymapSetKeycode byte = 0x05
	CmdDynamicKeymapReset      byte = 0x06
	CmdCustomSetValue          byte = 0x07
	CmdCustomGetValue          byte = 0x08
	CmdCustomSave              byte = 0x09
	CmdEEPROMReset             byte = 0x0A
	CmdBootloaderJump          byte = 0x0B
	CmdMacroGetCount           byte = 0x0C
	CmdMacroGetBufferSize      byte = 0x0D
	CmdMacroGetBuffer          byte = 0x0E
	CmdMacroSetBuffer          byte = 0x0F
	CmdMacroReset              byte = 0x10
	CmdDynamicKeymapLayerCount byte = 0x11
	CmdDynamicKeymapGetBuffer  byte = 0x12
	CmdDynamicKeymapSetBuffer  byte = 0x13
	CmdDynamicKeymapGetEncoder byte = 0x14
	CmdDynamicKeymapSetEncoder byte = 0x15
	CmdUnhandled               byte = 0xFF
)

// Keyboard value identifiers used with CmdGetKeyboardValue.
const (
	ValUptime            byte = 0x01
	ValLayoutOptions     byte = 0x02
	ValSwitchMatrixState byte = 0x03
	ValFirmwareVersion   byte = 0x04
	ValDeviceIndication  byte = 0x05
	ValKeycodesVersion   byte = 0x06
)

// Lighting channel identifiers used with the custom-value commands.
const (
	ChannelCustom    byte = 0
	ChannelBacklight byte = 1
	ChannelRGBLight  byte = 2
	ChannelRGBMatrix byte = 3
	ChannelAudio     byte = 4
	ChannelLEDMatrix byte = 5
)

// Lighting value identifiers. Brightness, effect, and speed share numbering
// across every lighting channel; only color is channel-dependent.
const (
	ValBrightness  byte = 1
	ValEffect      byte = 2
	ValEffectSpeed byte = 3
	ValColor       byte = 4
)

// MaxPayload is the largest block that a buffer get/set command can carry. The
// four leading bytes are the command, a two-byte offset, and the length.
const MaxPayload = 28
