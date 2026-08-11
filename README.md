# qmk-mcp

A local MCP server that exposes any QMK/VIA-capable keyboard over stdio, so an MCP client
can read and change its lighting, key mappings, and macros.

It talks the VIA protocol over QMK's raw-HID interface — the same channel VIA, Vial, and
vendor configurators such as Keychron Launcher use.

```
you  →  "make F13 open my terminal, and set the backlight to a dim amber"
        ↓
    MCP client  →  qmk-mcp  →  raw HID  →  QMK firmware
```

**No vendor is privileged.** Discovery keys off the vendor-defined usage page QMK reserves
for raw HID (`0xFF60`/`0x61`), which is identical on every QMK board, rather than a
product-ID allowlist. Any keyboard running VIA-enabled QMK firmware works — Keychron, ZSA,
Wooting, Keebio, a hand-wired board you flashed yourself — with no per-vendor table to
maintain and nothing to add for a board this project has never seen.

---

## Contents

- [Requirements](#requirements)
- [Install](#install)
- [Register with an MCP client](#register-with-an-mcp-client)
- [Flags](#flags)
- [Tools](#tools)
- [Keycode syntax](#keycode-syntax)
- [Macros](#macros)
- [Three things this cannot know](#three-things-this-cannot-know)
- [Development](#development)
- [Releasing](#releasing)
- [Layout](#layout)
- [References](#references)

---

## Requirements

- Go 1.25+ with cgo enabled — hidapi is a C library, vendored by the HID package, so there
  is nothing to install separately on macOS or Windows
- On Linux: `libudev` headers (`sudo apt install libudev-dev`, or `systemd-devel` on Fedora)
- A QMK/VIA-capable keyboard, **connected by USB cable**

### The keyboard must be on USB, not Bluetooth

QMK exposes the raw-HID endpoint that carries VIA only over the USB interface. On wireless
boards the Bluetooth module does not pass it through. If the keyboard is paired over
Bluetooth, every tool will report that no device was found.

Plug in the USB cable, and on boards with a wireless/wired selector, set it to **Cable**.

---

## Install

**Homebrew** (macOS):

```sh
brew install --cask yindia/yindia/qmk-mcp
```

**Script** (macOS, Linux, Windows) — verifies the release checksum before installing:

```sh
curl -sSfL https://raw.githubusercontent.com/yindia/qmkmcp/master/install.sh | sh -s -- -b /usr/local/bin
```

Pass a tag as the last argument to pin a version; the default is the latest release.

**From source:**

```sh
make install          # build and install to ~/.local/bin/qmk-mcp
make list             # confirm your keyboard is visible
make mcp-claude       # register with Claude Code
```

`make` on its own lists every target.

To verify the keyboard is reachable before involving an MCP client:

```sh
$ make list
Keychron Keychron K6 Pro  vid=0x3434 pid=0x0260  serial=
  path: DevSrvsID:4294972522
```

An empty list almost always means the keyboard is on Bluetooth rather than its cable.

---

## Register with an MCP client

Every target below registers the installed binary under the name `qmk`. Re-running one
updates the existing entry instead of adding a duplicate.

Registered automatically through the client's own CLI:

| Client | Target | Uses |
| --- | --- | --- |
| Claude Code | `make mcp-claude` | `claude mcp add` (user scope) |
| Codex CLI | `make mcp-codex` | `codex mcp add` |
| VS Code | `make mcp-vscode` | `code --add-mcp` |
| Cursor | `make mcp-cursor` | `cursor --add-mcp` |
| Gemini CLI | `make mcp-gemini` | `gemini mcp add` (user scope) |

These three expose no scriptable way to register a server — `opencode mcp add` is an
interactive prompt, and Claude Desktop and Windsurf ship no CLI at all. Their targets print
the config path and a ready-to-paste snippet instead of editing anything:

| Client | Target | Config file |
| --- | --- | --- |
| opencode | `make mcp-opencode` | `~/.config/opencode/opencode.json` |
| Claude Desktop | `make mcp-claude-desktop` | `claude_desktop_config.json` |
| Windsurf | `make mcp-windsurf` | `~/.codeium/windsurf/mcp_config.json` |

```sh
$ make mcp-opencode

opencode has no scriptable CLI — add this entry by hand.

  file:  /Users/you/.config/opencode/opencode.json
  under: "mcp"

  "qmk": { "type": "local", "command": ["/Users/you/.local/bin/qmk-mcp"], "enabled": true }
```

For any other client, `make mcp-print` shows both config shapes with your paths filled in.

### Enabling writes

Registration is read-only by default. To register the tools that modify the keyboard:

```sh
make mcp-claude MCP_FLAGS=--allow-write
```

### Overrides

| Variable | Default | Purpose |
| --- | --- | --- |
| `MCP_NAME` | `qmk` | Name the server is registered under |
| `MCP_BIN` | `$(PREFIX)/bin/qmk-mcp` | Absolute path to the binary |
| `MCP_FLAGS` | — | Flags passed to the server, e.g. `--allow-write` |
| `PREFIX` | `~/.local` | Install prefix |

`make mcp-remove` unregisters from every client at once.

---

## Flags

| Flag | Default | Purpose |
| --- | --- | --- |
| `--allow-write` | off | Register the tools that modify the keyboard |
| `--vendor` | `any` | Narrow discovery when several QMK keyboards are attached |
| `--serial` | — | Pin to one keyboard by USB serial number |
| `--matrix-rows` | `5` | Switch matrix rows, for full-layer keymap reads |
| `--matrix-cols` | `16` | Switch matrix columns, for full-layer keymap reads |
| `--list` | — | List attached keyboards and exit |

### Selecting among several keyboards

`--vendor` only matters when more than one QMK board is plugged in; the default matches all
of them and takes the first. It accepts:

| Value | Meaning |
| --- | --- |
| `any` (or omitted) | Match every attached QMK keyboard |
| `0x3434` | Match a USB vendor ID — the `0x` prefix is required |
| `keychron`, `wooting`, … | Match the manufacturer string the keyboard reports, case-insensitively, as a substring |

Names are matched against what the device says about itself, so every vendor works without
this program shipping a table of vendor IDs. `--list` shows the manufacturer string and
vendor ID of each attached board, which is the easiest way to find the right value.

For an exact single board, `--serial` is more precise than either.

---

## Tools

Read-only, always registered:

| Tool | Purpose |
| --- | --- |
| `qmk_list_devices` | List attached QMK raw-HID interfaces |
| `qmk_device_info` | Protocol and firmware version, layer count, macro capacity, lighting channel |
| `qmk_switch_matrix` | Which switches are held right now — the practical way to find a key's row/col |
| `qmk_get_lighting` | Brightness, effect, speed, color |
| `qmk_get_keymap` | Every keycode on one layer, as a grid |
| `qmk_get_keycode` | One keycode at one matrix position |
| `qmk_list_keycodes` | Browse the QMK keycode names, with an optional filter |
| `qmk_get_macros` | All macros, decoded into readable actions |

Registered only with `--allow-write`:

| Tool | Purpose |
| --- | --- |
| `qmk_set_lighting` | Change brightness, effect, speed, or color, and save |
| `qmk_set_keycode` | Remap one key on one layer |
| `qmk_set_keymap` | Replace a whole layer in one call |
| `qmk_copy_layer` | Copy one layer onto another |
| `qmk_set_macro` | Replace one macro slot |
| `qmk_reset_keymap` | Restore the firmware's built-in keymap |
| `qmk_reset_macros` | Erase all macros |
| `qmk_factory_reset` | Erase everything; requires `confirm: true` |

Read-only is the default deliberately: a bad write to layer 0 can leave you unable to type,
and recovering means re-flashing or a factory reset. A tool a client cannot see is a tool it
cannot call.

### Bulk layer edits

`qmk_set_keycode` writes one key per call, which is fine for a single remap but wasteful for
anything larger — an agent changing a layer would spend 75 round trips on it. `qmk_set_keymap`
and `qmk_copy_layer` go through VIA's buffer command instead, so a whole layer costs about six
HID reports:

```
qmk_copy_layer(from: 4, to: 3)     75 keys, one call, ~30ms
```

`qmk_set_keymap` takes the same grid shape `qmk_get_keymap` returns, so read → edit → write
round-trips without reshaping. The grid is validated and fully parsed before anything is
written, so a bad keycode fails cleanly rather than leaving the layer half-updated.

---

## Keycode syntax

Accepted anywhere a keycode is taken:

- QMK names and aliases — `KC_A`, `KC_LEFT_CTRL`, `KC_LCTL`, `KC_MUTE`
- Layer helpers — `MO(1)`, `TO(2)`, `TG(1)`, `DF(0)`, `OSL(1)`, `TT(1)`, `LT(1,KC_SPACE)`
- Modifier wrappers — `LCTL(KC_A)`, `LSFT(LCTL(KC_A))`, `MT(LCTL,KC_ESC)`
- Raw numbers — `0x0004`, `4`

Keycodes outside these ranges are reported as hex (`0x7C10`) rather than guessed at.

The basic keycode table is generated from
[QMK's `data/constants/keycodes`](https://github.com/qmk/qmk_firmware/tree/master/data/constants/keycodes),
so names match the firmware exactly.

---

## Macros

A macro is an ordered list of actions:

```json
[
  {"type": "down",  "key": "KC_LEFT_GUI"},
  {"type": "tap",   "key": "KC_SPACE"},
  {"type": "up",    "key": "KC_LEFT_GUI"},
  {"type": "delay", "delay_ms": 250},
  {"type": "text",  "text": "hello"}
]
```

Notes:

- Every `down` needs a matching `up`, or the key stays held after the macro ends.
- Macros carry basic keycodes only — `MO(1)`-style helpers are rejected.
- Text must be printable ASCII (plus tab and newline); anything else cannot be replayed.
- All macros share one byte buffer. `qmk_device_info` reports its size.
- Storing a macro does not bind it to a key; that is a separate keymap change.

---

## Three things this cannot know

These are limits of the VIA protocol, not gaps in the implementation:

1. **Matrix geometry.** VIA never reports how many rows and columns the switch matrix has,
   so full-layer keymap reads use `--matrix-rows`/`--matrix-cols`. The 5×15 default is the
   common 65% layout, verified against a Keychron K6 Pro, but boards differ — if
   `qmk_get_keymap` comes back misaligned, check your keyboard's QMK definition and pass the
   real values. A wrong column count is easy to spot: rows shift, so `Tab` lands at the end
   of the first row instead of the start of the second. Single-key reads and writes are
   unaffected.

2. **Effect names.** Each board compiles in its own subset of animations, so effect index 5
   means different things on different firmware. Only the number is reported. Effect 0 is
   always off and effect 1 is always a solid color; discover the rest by stepping through
   indices.

3. **Which lighting channel exists.** Detected by probing RGB matrix, then rgblight, then
   LED matrix, then backlight, and caching whichever answers.

---

## Development

```sh
make check     # gofmt, vet, and tests with -race — run before pushing
make test      # tests only
make cover     # coverage report in a browser
```

Coverage: `internal/via` ~80%, `internal/mcpserver` ~85%. `internal/device` and
`cmd/qmk-mcp` are lower because the remainder is hidapi calls and signal/flag wiring that
needs real hardware to exercise.

Protocol behavior is verified against fake transports that mirror the firmware — including
buffer paging, the macro escape format, and the read-back checks that catch a keyboard
silently rejecting a write. The suite needs no keyboard attached.

### A note on locales

hidapi returns wide-character strings, and the C library cannot convert them under the
default `C` locale — the first non-ASCII byte makes `wcstombs` fail, which the HID binding
turns into a panic rather than an error. Since discovery walks every HID device on the
machine, one peripheral named with a curly apostrophe ("Alex's Magic Mouse") is enough to
hit it. `device.Init` installs a UTF-8 `LC_CTYPE` before enumerating, and `Discover`
recovers if no UTF-8 locale is available, so a stray device name cannot take down a running
server. This matters most for MCP servers, which clients often launch with no `LANG` set.

---

## Releasing

Tag and push; the [release workflow](.github/workflows/release.yml) does the rest.

```sh
make release TAG=v1.2.3
```

Binaries are published for macOS (amd64, arm64), Linux (amd64, arm64), and Windows (amd64),
with a `checksums.txt` covering all of them.

To rehearse locally without publishing:

```sh
make release-check      # validate .goreleaser.yaml
make release-snapshot   # build artifacts into dist/
```

### Why the pipeline looks the way it does

qmk-mcp links against hidapi, so `CGO_ENABLED=1` is mandatory, and that rules out
cross-compiling every target from one machine: macOS needs the IOKit and CoreFoundation
frameworks, Linux needs libudev, Windows needs its own toolchain. GoReleaser's built-in
answer to this is the Pro-only split-and-merge feature.

Instead, each platform is built on a runner of its own OS. A single `.goreleaser.yaml`
serves them all: every build carries a `skip` template keyed on `.Runtime.Goos`/`.Goarch`,
so on any given runner only the matching builds execute. A final job collects the
per-runner artifacts, computes one combined checksum file, and publishes the release.

macOS is the one runner that covers two architectures, since Xcode ships both SDKs and an
arm64 runner can produce a darwin/amd64 binary natively.

---

## Layout

```
cmd/qmk-mcp/          flags, HID lifecycle, stdio serving
internal/device/      raw-HID discovery, connection, auto-reconnect
internal/via/         VIA protocol: commands, keymap, macros, lighting, keycodes
internal/mcpserver/   MCP tool definitions and handlers
```

---

## References

- [QMK `quantum/via.h`](https://github.com/qmk/qmk_firmware/blob/master/quantum/via.h) — command, channel, and value IDs
- [QMK `quantum/send_string`](https://github.com/qmk/qmk_firmware/tree/master/quantum/send_string) — macro escape format
- [QMK keycode constants](https://github.com/qmk/qmk_firmware/tree/master/data/constants/keycodes) — keycode names and ranges
- [Model Context Protocol](https://modelcontextprotocol.io) — the protocol this server speaks
