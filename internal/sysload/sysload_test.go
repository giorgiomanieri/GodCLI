package sysload

import "testing"

func TestCPUBetween(t *testing.T) {
	for _, c := range []struct {
		a, b cpuTimes
		want float64
	}{
		{cpuTimes{100, 1000}, cpuTimes{150, 1100}, 50},
		{cpuTimes{100, 1000}, cpuTimes{200, 1100}, 0},
		{cpuTimes{100, 1000}, cpuTimes{100, 1100}, 100},
		{cpuTimes{100, 1000}, cpuTimes{100, 1000}, 0}, // no time passed
		{cpuTimes{100, 1000}, cpuTimes{90, 900}, 0},   // counters went back
	} {
		if got := cpuBetween(c.a, c.b); got != c.want {
			t.Errorf("%v → %v: %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestParseNvidiaSMI(t *testing.T) {
	v, name, ok := parseNvidiaSMI("37, NVIDIA GeForce RTX 5070 Ti\n")
	if !ok || v != 37 || name != "NVIDIA GeForce RTX 5070 Ti" {
		t.Fatalf("%v %q %v", v, name, ok)
	}
	if v, _, _ := parseNvidiaSMI("12, A\n80, B\n"); v != 80 {
		t.Fatalf("busiest: %v", v)
	}
	if _, _, ok := parseNvidiaSMI("[N/A], X\n"); ok {
		t.Fatal("not a number")
	}
}

// TestMeasureHere reads this computer: CPU and memory must come out in range.
func TestMeasureHere(t *testing.T) {
	l := measureNow(nil)
	if !l.OK {
		t.Skip("not measurable here")
	}
	if l.CPU < 0 || l.CPU > 100 || l.RAM <= 0 || l.RAM > 100 || l.RAMTotal == 0 {
		t.Fatalf("%+v", l)
	}
	if l.GPU != nil {
		t.Logf("GPU %s: %.0f%%", l.GPUName, *l.GPU)
	}
	t.Logf("CPU %.0f%%, RAM %.0f%% of %d MB", l.CPU, l.RAM, l.RAMTotal>>20)
}
