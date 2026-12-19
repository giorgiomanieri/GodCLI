package terminals

import (
	"runtime"
	"strings"
)

// mergeEnv is base with extra applied: a variable set more than once keeps its
// last value, in the place it first had. Names are compared ignoring case on
// Windows, as Windows does, so an account profile's CLAUDE_CONFIG_DIR replaces
// the one GodCLI was started with instead of sitting next to it.
func mergeEnv(base, extra []string) []string {
	fold := runtime.GOOS == "windows"
	name := func(kv string) string {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(kv, "=") {
			// Windows keeps per-drive folders as "=C:=C:\\..."
			if i := strings.IndexByte(kv[1:], '='); i >= 0 {
				k = kv[:i+1]
			}
		}
		if fold {
			return strings.ToUpper(k)
		}
		return k
	}
	out := make([]string, 0, len(base)+len(extra))
	at := make(map[string]int, len(base)+len(extra))
	for _, list := range [][]string{base, extra} {
		for _, kv := range list {
			if !strings.Contains(kv, "=") {
				continue
			}
			k := name(kv)
			if i, ok := at[k]; ok {
				out[i] = kv
				continue
			}
			at[k] = len(out)
			out = append(out, kv)
		}
	}
	return out
}
