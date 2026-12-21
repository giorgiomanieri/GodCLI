package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/update"
)

func TestUpdateStatusLocal(t *testing.T) {
	st := update.Status{Current: "0.7.68", State: "idle", Enabled: true}
	r := httptest.NewRequest("GET", "/api/update", nil)
	if !updateStatusFor(st, r).Local {
		t.Fatal("the computer's own window must be local")
	}
	phone := r.WithContext(context.WithValue(r.Context(), tunnelKey{}, true))
	got := updateStatusFor(st, phone)
	if got.Local {
		t.Fatal("a request through the tunnel must not be local")
	}
	b, _ := json.Marshal(got)
	for _, want := range []string{`"current":"0.7.68"`, `"state":"idle"`, `"local":false`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("%s missing in %s", want, b)
		}
	}
}
