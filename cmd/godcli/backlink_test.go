package main

import (
	"strings"
	"testing"
)

func TestBackLinkScript(t *testing.T) {
	js := backLinkScript("http://127.0.0.1:3021/?launch=secret-token")
	if !strings.Contains(js, `var home = "http://127.0.0.1:3021";`) {
		t.Fatalf("home origin missing: %s", js)
	}
	if strings.Contains(js, "secret-token") || strings.Contains(js, "launch=") {
		t.Fatal("the start address's query must not reach other sites")
	}
	if !strings.Contains(js, "location.origin === home") {
		t.Fatal("GodCLI's own pages must be left alone")
	}
	for _, bad := range []string{"", "not a url", "/relative"} {
		if backLinkScript(bad) != "" {
			t.Fatalf("%q: want no script", bad)
		}
	}
}
