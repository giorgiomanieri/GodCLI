//go:build !windows

package sysload

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

var gpuToolPaths = []string{"/usr/bin/nvidia-smi"}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func hideWindow(*exec.Cmd) {}

// readCPUTimes reads the first line of /proc/stat (Linux); elsewhere it is not available.
func readCPUTimes() (cpuTimes, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return cpuTimes{}, false
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuTimes{}, false
	}
	var t cpuTimes
	for i, s := range fields[1:] {
		v, _ := strconv.ParseUint(s, 10, 64)
		t.total += v
		if i == 3 || i == 4 { // idle, iowait
			t.idle += v
		}
	}
	return t, true
}

// readMemory reads /proc/meminfo (Linux).
func readMemory() (used, total uint64, ok bool) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	var avail uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), ":")
		n, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		switch k {
		case "MemTotal":
			total = n * 1024
		case "MemAvailable":
			avail = n * 1024
		}
	}
	if total == 0 {
		return 0, 0, false
	}
	return total - avail, total, true
}
