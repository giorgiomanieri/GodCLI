package plugins

import (
	"runtime"
	"strings"
)

// hostVars are the only variables a plugin's programs get from GodCLI's
// environment: enough to find programs and a temporary folder, nothing that
// could carry a token or a key.
var hostVars = []string{"PATH", "PATHEXT", "SystemRoot", "SystemDrive", "windir", "ComSpec", "TEMP", "TMP"}

// pluginEnv is the environment of a plugin's build and server: hostVars,
// HOME and USERPROFILE set to the plugin's own data folder, and its name.
func pluginEnv(name, home string, getenv func(string) string) []string {
	env := make([]string, 0, len(hostVars)+3)
	for _, k := range hostVars {
		if runtime.GOOS != "windows" && k != "PATH" && k != "TEMP" && k != "TMP" {
			continue
		}
		if v := getenv(k); v != "" && !strings.ContainsRune(v, 0) {
			env = append(env, k+"="+v)
		}
	}
	return append(env, "HOME="+home, "USERPROFILE="+home, "GODCLI_PLUGIN_NAME="+name)
}
