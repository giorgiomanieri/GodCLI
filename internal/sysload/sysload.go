// Package sysload measures how busy this computer is: CPU, GPU and memory, as percentages.
// A sampler runs only while someone asks: it stops a while after the last request.
package sysload

import (
	"sync"
	"time"
)

// Load is the computer's load, each value from 0 to 100. GPU is nil when no GPU can be read.
type Load struct {
	CPU     float64  `json:"cpu"`
	RAM     float64  `json:"ram"`
	GPU     *float64 `json:"gpu"`
	GPUName string   `json:"gpuName,omitempty"`
	// RAMUsed and RAMTotal are bytes.
	RAMUsed  uint64 `json:"ramUsed"`
	RAMTotal uint64 `json:"ramTotal"`
	// OK is false where this system cannot be measured.
	OK bool `json:"ok"`
}

// every is how often the sampler measures; idleStop is when it stops without requests.
const (
	every    = time.Second
	idleStop = 30 * time.Second
)

var (
	mu      sync.Mutex
	last    Load
	asked   time.Time
	running bool
)

// Current returns the latest measure and keeps the sampler running for a while.
func Current() Load {
	mu.Lock()
	asked = time.Now()
	if !running {
		running = true
		last = measureNow(nil)
		go loop()
	}
	l := last
	mu.Unlock()
	return l
}

func loop() {
	var prev *cpuTimes
	if t, ok := readCPUTimes(); ok {
		prev = &t
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for range tick.C {
		mu.Lock()
		if time.Since(asked) > idleStop {
			running = false
			mu.Unlock()
			return
		}
		mu.Unlock()
		l := measureNow(prev)
		if t, ok := readCPUTimes(); ok {
			prev = &t
		}
		mu.Lock()
		last = l
		mu.Unlock()
	}
}

// cpuTimes are the system's idle and busy times, in any unit, since boot.
type cpuTimes struct{ idle, total uint64 }

// cpuBetween is the busy share between two readings, 0 to 100.
func cpuBetween(a, b cpuTimes) float64 {
	dt := b.total - a.total
	if b.total <= a.total || dt == 0 {
		return 0
	}
	di := b.idle - a.idle
	if b.idle < a.idle || di > dt {
		di = dt
	}
	return clamp(100 * float64(dt-di) / float64(dt))
}

func clamp(v float64) float64 {
	switch {
	case v < 0:
		return 0
	case v > 100:
		return 100
	}
	return v
}

// measureNow reads memory and GPU, and the CPU since prev (nil: a short wait on its own).
func measureNow(prev *cpuTimes) Load {
	l := Load{}
	if prev == nil {
		if a, ok := readCPUTimes(); ok {
			time.Sleep(200 * time.Millisecond)
			if b, ok := readCPUTimes(); ok {
				l.CPU, l.OK = cpuBetween(a, b), true
			}
		}
	} else if b, ok := readCPUTimes(); ok {
		l.CPU, l.OK = cpuBetween(*prev, b), true
	}
	if used, total, ok := readMemory(); ok && total > 0 {
		l.RAMUsed, l.RAMTotal = used, total
		l.RAM = clamp(100 * float64(used) / float64(total))
	}
	if g, name, ok := readGPU(); ok {
		l.GPU, l.GPUName = &g, name
	}
	return l
}
