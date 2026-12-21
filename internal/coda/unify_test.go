package coda

import "testing"

func TestUnifyKeepsTheNewestOfEachName(t *testing.T) {
	in := []Entry{
		{SessionID: "a", Name: "Regia", Modified: 1},
		{SessionID: "b", Name: "Session 24db8242", Modified: 2},
		{SessionID: "c", Name: "regia ", Modified: 5},
		{SessionID: "d", Name: "Prove", Modified: 3},
		{SessionID: "e", Name: "Session 3d033cef", Modified: 1},
		{SessionID: "f", Name: "", Modified: 1},
	}
	got := Unify(in, func(e Entry) string { return e.Name })
	ids := ""
	for _, e := range got {
		ids += e.SessionID
	}
	if ids != "bcdef" {
		t.Fatalf("kept %q", ids)
	}
	// A name given elsewhere (the session's title) joins a placeholder with its role.
	got = Unify(in, func(e Entry) string {
		if e.SessionID == "b" {
			return "Prove"
		}
		return e.Name
	})
	ids = ""
	for _, e := range got {
		ids += e.SessionID
	}
	if ids != "cdef" {
		t.Fatalf("with titles kept %q", ids)
	}
}
