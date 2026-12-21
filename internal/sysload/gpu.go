package sysload

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The GPU is read from nvidia-smi (NVIDIA's driver tools); its answer is kept a couple of seconds.
var (
	gpuMu    sync.Mutex
	gpuAt    time.Time
	gpuVal   float64
	gpuName  string
	gpuOK    bool
	gpuNever bool // nvidia-smi is not there: not looked for again
)

func readGPU() (float64, string, bool) {
	gpuMu.Lock()
	defer gpuMu.Unlock()
	if gpuNever {
		return 0, "", false
	}
	if time.Since(gpuAt) < 1500*time.Millisecond {
		return gpuVal, gpuName, gpuOK
	}
	gpuAt = time.Now()
	exe := nvidiaSMI()
	if exe == "" {
		gpuNever = true
		return 0, "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--query-gpu=utilization.gpu,name", "--format=csv,noheader,nounits")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		gpuOK = false
		return 0, "", false
	}
	gpuVal, gpuName, gpuOK = parseNvidiaSMI(string(out))
	return gpuVal, gpuName, gpuOK
}

// parseNvidiaSMI reads "37, NVIDIA GeForce RTX 5070 Ti" lines: the busiest GPU wins.
func parseNvidiaSMI(out string) (float64, string, bool) {
	best, name, ok := -1.0, "", false
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		pct, rest, found := strings.Cut(line, ",")
		if !found {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(pct), 64)
		if err != nil {
			continue
		}
		if v > best {
			best, name, ok = v, strings.TrimSpace(rest), true
		}
	}
	if !ok {
		return 0, "", false
	}
	return clamp(best), name, true
}

func nvidiaSMI() string {
	if p, err := exec.LookPath("nvidia-smi"); err == nil {
		return p
	}
	for _, p := range gpuToolPaths {
		if p != "" && fileExists(p) {
			return p
		}
	}
	return ""
}
