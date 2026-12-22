package chromeext

import (
	"strings"
	"testing"
)

// The worker and the panel's settings carry the manifest's version: without it a worker Chrome had stored
// would go on running after an update.
func TestTheScriptsCarryTheManifestVersion(t *testing.T) {
	for _, name := range []string{"background.js", "settings.js"} {
		b, err := files.ReadFile("files/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "const VERSION = '"+Version()+"';") {
			t.Errorf("%s does not carry version %s", name, Version())
		}
	}
}
