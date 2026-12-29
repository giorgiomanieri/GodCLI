package cloudrun

import (
	"strings"
	"testing"
)

func TestReportLeavesWarningsOut(t *testing.T) {
	r := Run{ID: "ab", State: Done, Seconds: 427, Command: "make test", Output: "start\nprova/A.cs(60,28): warning CS0219: The variable 'x' is never used\nsrc/B.cs(1,2): error CS1002: ; expected\nC.cs(19,51): warning CS0649: Field 'y' is never assigned to\ngreen\n"}
	got := Report(r)
	if strings.Contains(got, "CS0219") || strings.Contains(got, "CS0649") || !strings.Contains(got, "left out: 2") || !strings.HasSuffix(got, "start\nsrc/B.cs(1,2): error CS1002: ; expected\ngreen") {
		t.Fatal(got)
	}
}
