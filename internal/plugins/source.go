package plugins

import (
	"net/url"
	"strings"
)

// CleanURL is the URL without user and password, as it is shown and stored.
func CleanURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		// Not a URL: drop anything up to the last "@" of the authority.
		if i := strings.Index(raw, "://"); i >= 0 {
			rest := raw[i+3:]
			end := len(rest)
			if e := strings.IndexAny(rest, "/?#"); e >= 0 {
				end = e
			}
			if j := strings.LastIndex(rest[:end], "@"); j >= 0 {
				return raw[:i+3] + rest[j+1:]
			}
		}
		return raw
	}
	if u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

// checkSource accepts only https URLs with a host, no fragment, no spaces or control characters.
func checkSource(raw string) error {
	if len(raw) > 2048 || strings.ContainsAny(raw, " \t\r\n\x00\\") {
		return errf(400, "BAD_URL", "the address must be an https git URL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Opaque != "" || u.Fragment != "" || strings.HasPrefix(u.Host, "-") {
		return errf(400, "BAD_URL", "the address must be an https git URL")
	}
	return nil
}
