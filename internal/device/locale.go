package device

/*
#include <locale.h>
#include <stdlib.h>
*/
import "C"

import "unsafe"

// utf8LocaleCandidates are tried in order until one gives a multi-byte
// character encoding. The empty name adopts the process environment, which is
// correct whenever LC_ALL/LC_CTYPE/LANG are set; the rest are fallbacks for the
// common case of an MCP server launched from a client with a minimal
// environment, where none of those variables are present. The spellings differ
// by platform, so several are attempted: "C.UTF-8" exists on glibc, macOS
// offers "UTF-8" and named locales, and Windows spells it ".UTF-8".
var utf8LocaleCandidates = []string{"", "C.UTF-8", "UTF-8", ".UTF-8", "en_US.UTF-8"}

// ensureUTF8Locale gives the C library a locale that can encode non-ASCII text.
//
// hidapi returns wide-character strings, which go-hid converts with wcstombs.
// In the default "C" locale MB_CUR_MAX is 1, so that conversion fails on the
// first non-ASCII byte and go-hid panics rather than returning an error. A
// device named with a curly apostrophe or an accent is enough to trigger it,
// and enumerating without a vendor filter walks every HID device on the machine
// — mice, trackpads, headsets — so the odds of meeting one are high.
//
// Only LC_CTYPE is changed, since that is the single category governing
// multibyte conversion; leaving LC_NUMERIC and friends alone avoids disturbing
// formatting elsewhere in the process.
func ensureUTF8Locale() {
	for _, name := range utf8LocaleCandidates {
		cname := C.CString(name)
		C.setlocale(C.LC_CTYPE, cname)
		C.free(unsafe.Pointer(cname))

		if C.MB_CUR_MAX > 1 {
			return
		}
	}
	// Every candidate failed. Discover still recovers from the resulting panic,
	// so this degrades to a clear error instead of a crash.
}
