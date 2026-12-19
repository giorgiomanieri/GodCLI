package browser

import (
	"net/http"
	"strings"
)

const (
	modAlt   = 1
	modCtrl  = 2
	modMeta  = 4
	modShift = 8
)

type keyDef struct {
	key, code, text string
	vk              int
}

var namedKeys = map[string]keyDef{
	"enter":      {"Enter", "Enter", "\r", 13},
	"tab":        {"Tab", "Tab", "", 9},
	"escape":     {"Escape", "Escape", "", 27},
	"esc":        {"Escape", "Escape", "", 27},
	"backspace":  {"Backspace", "Backspace", "", 8},
	"delete":     {"Delete", "Delete", "", 46},
	"insert":     {"Insert", "Insert", "", 45},
	"space":      {" ", "Space", " ", 32},
	"arrowup":    {"ArrowUp", "ArrowUp", "", 38},
	"arrowdown":  {"ArrowDown", "ArrowDown", "", 40},
	"arrowleft":  {"ArrowLeft", "ArrowLeft", "", 37},
	"arrowright": {"ArrowRight", "ArrowRight", "", 39},
	"home":       {"Home", "Home", "", 36},
	"end":        {"End", "End", "", 35},
	"pageup":     {"PageUp", "PageUp", "", 33},
	"pagedown":   {"PageDown", "PageDown", "", 34},
}

func init() {
	for i := 1; i <= 12; i++ {
		n := "F" + itoa(i)
		namedKeys[strings.ToLower(n)] = keyDef{n, n, "", 111 + i}
	}
}

var modNames = map[string]int{"alt": modAlt, "control": modCtrl, "ctrl": modCtrl, "meta": modMeta, "cmd": modMeta, "command": modMeta, "shift": modShift}

var errKey = errf(http.StatusBadRequest, "INVALID_KEY", "a key is like Enter, Tab, Escape, ArrowDown, a, Control+A or Shift+Tab")

// parseKey reads "Control+Shift+A": the key and the modifier bits.
func parseKey(spec string) (keyDef, int, error) {
	if spec == "" || len(spec) > 40 {
		return keyDef{}, 0, errKey
	}
	parts := strings.Split(spec, "+")
	if strings.HasSuffix(spec, "++") || spec == "+" { // the "+" key itself
		parts = append(parts[:len(parts)-2], "+")
	}
	mods := 0
	for _, m := range parts[:len(parts)-1] {
		bit, ok := modNames[strings.ToLower(strings.TrimSpace(m))]
		if !ok {
			return keyDef{}, 0, errKey
		}
		mods |= bit
	}
	last := parts[len(parts)-1]
	if k, ok := namedKeys[strings.ToLower(last)]; ok {
		return k, mods, nil
	}
	r := []rune(last)
	if len(r) != 1 || r[0] < 0x20 || r[0] == 0x7f {
		return keyDef{}, 0, errKey
	}
	c := r[0]
	k := keyDef{key: last, text: last}
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		up := strings.ToUpper(last)
		k.code, k.vk = "Key"+up, int(up[0])
		k.key, k.text = strings.ToLower(last), strings.ToLower(last)
		if c >= 'A' && c <= 'Z' && mods == 0 {
			k.key, k.text = last, last
		}
	case c >= '0' && c <= '9':
		k.code, k.vk = "Digit"+last, int(c)
	}
	return k, mods, nil
}
