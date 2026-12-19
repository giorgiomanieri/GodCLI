package envpath

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// registryPath is the PATH Windows gives new programs: machine, then user.
func registryPath() []string {
	var out []string
	read := func(root registry.Key, path string) {
		k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
		if err != nil {
			return
		}
		defer k.Close()
		v, _, err := k.GetStringValue("Path")
		if err != nil {
			return
		}
		if x, err := registry.ExpandString(v); err == nil {
			v = x
		}
		out = append(out, strings.Split(v, ";")...)
	}
	read(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`)
	read(registry.CURRENT_USER, `Environment`)
	return out
}
