// Package settings holds the user's settings (docs/SETTINGS.md): one object
// per user, kept on the server so it follows the user on every device.
package settings

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strings"
)

// Appearance is how the interface looks.
type Appearance struct {
	Theme     string `json:"theme"`
	Palette   string `json:"palette"`
	Accent    string `json:"accent"`
	UIFont    string `json:"uiFont"`
	MonoFont  string `json:"monoFont"`
	TextSize  int    `json:"textSize"`
	ChatWidth string `json:"chatWidth"`
	ShowUsage bool   `json:"showUsage"`
}

// Notifications says where notifications go and for which events.
type Notifications struct {
	Desktop    bool `json:"desktop"`
	Phone      bool `json:"phone"`
	Permission bool `json:"permission"`
	Attention  bool `json:"attention"`
	TurnDone   bool `json:"turnDone"`
	Sound      bool `json:"sound"`
}

// Desktop is how the Windows window behaves.
type Desktop struct {
	CloseToTray      bool `json:"closeToTray"`
	StartWithWindows bool `json:"startWithWindows"`
}

// Settings is the whole settings object.
type Settings struct {
	Appearance    Appearance    `json:"appearance"`
	Notifications Notifications `json:"notifications"`
	Desktop       Desktop       `json:"desktop"`
}

// Default is what a new user starts with.
func Default() Settings {
	return Settings{
		Appearance: Appearance{Theme: "system", Palette: "violet", Accent: "", UIFont: "system", MonoFont: "cascadia",
			TextSize: 14, ChatWidth: "normal", ShowUsage: true},
		Notifications: Notifications{Desktop: true, Phone: true, Permission: true, Attention: true, TurnDone: true, Sound: true},
		Desktop:       Desktop{CloseToTray: true, StartWithWindows: false},
	}
}

// Event kinds a notification can be about (see internal/notify).
const (
	KindPermission = "permission"
	KindAttention  = "attention"
	KindTurnDone   = "turnDone"
)

// Wants reports whether the user wants notifications for this kind of event.
func (n Notifications) Wants(kind string) bool {
	switch kind {
	case KindPermission:
		return n.Permission
	case KindAttention:
		return n.Attention
	case KindTurnDone:
		return n.TurnDone
	}
	return false
}

var (
	themes     = []string{"system", "light", "dark"}
	palettes   = []string{"violet", "ivory", "graphite", "sage", "night"}
	uiFonts    = []string{"system", "inter", "plex-sans", "source-serif"}
	monoFonts  = []string{"cascadia", "jetbrains", "plex-mono", "consolas"}
	chatWidths = []string{"narrow", "normal", "wide"}
	accentRe   = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

const minTextSize, maxTextSize = 13, 18

func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func choice(dst *string, v any, allowed []string) {
	if s, ok := v.(string); ok && slices.Contains(allowed, s) {
		*dst = s
	}
}

func boolean(dst *bool, v any) {
	if b, ok := v.(bool); ok {
		*dst = b
	}
}

// FromMap reads a decoded JSON object: unknown keys are dropped and wrong
// values fall back to the default.
func FromMap(m map[string]any) Settings {
	s := Default()
	a := object(m["appearance"])
	choice(&s.Appearance.Theme, a["theme"], themes)
	choice(&s.Appearance.Palette, a["palette"], palettes)
	if v, ok := a["accent"].(string); ok && (v == "" || accentRe.MatchString(v)) {
		s.Appearance.Accent = strings.ToLower(v)
	}
	choice(&s.Appearance.UIFont, a["uiFont"], uiFonts)
	choice(&s.Appearance.MonoFont, a["monoFont"], monoFonts)
	if f, ok := a["textSize"].(float64); ok && f == math.Trunc(f) && f >= minTextSize && f <= maxTextSize {
		s.Appearance.TextSize = int(f)
	}
	choice(&s.Appearance.ChatWidth, a["chatWidth"], chatWidths)
	boolean(&s.Appearance.ShowUsage, a["showUsage"])

	n := object(m["notifications"])
	boolean(&s.Notifications.Desktop, n["desktop"])
	boolean(&s.Notifications.Phone, n["phone"])
	boolean(&s.Notifications.Permission, n["permission"])
	boolean(&s.Notifications.Attention, n["attention"])
	boolean(&s.Notifications.TurnDone, n["turnDone"])
	boolean(&s.Notifications.Sound, n["sound"])

	d := object(m["desktop"])
	boolean(&s.Desktop.CloseToTray, d["closeToTray"])
	boolean(&s.Desktop.StartWithWindows, d["startWithWindows"])
	return s
}

// Parse reads stored settings; anything unreadable is the default.
func Parse(data []byte) Settings {
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return Default()
	}
	return FromMap(m)
}

func (s Settings) asMap() map[string]any {
	data, _ := json.Marshal(s)
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	return m
}

// Merge applies a partial settings object to cur: nested objects are merged,
// unknown keys dropped, wrong values set back to the default.
func Merge(cur Settings, patch map[string]any) Settings {
	m := cur.asMap()
	mergeInto(m, patch)
	return FromMap(m)
}

func mergeInto(dst, src map[string]any) {
	for k, v := range src {
		if sv, ok := v.(map[string]any); ok {
			if dv, ok := dst[k].(map[string]any); ok {
				mergeInto(dv, sv)
				continue
			}
		}
		dst[k] = v
	}
}
