package main

import (
	"log"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

const (
	cgroupV2MemoryMax  = "/sys/fs/cgroup/memory.max"
	cgroupV1MemoryMax  = "/sys/fs/cgroup/memory/memory.limit_in_bytes"
	memoryLimitPercent = 85
)

func parseCgroupMemoryLimit(raw []byte) (int64, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "max" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 || v >= 1<<60 {
		return 0, false
	}
	return v, true
}

func resolveRuntimeMemoryLimit(env string, read func(string) ([]byte, error)) int64 {
	if strings.TrimSpace(env) != "" {
		return 0 // explicit GOMEMLIMIT always wins
	}
	for _, path := range []string{cgroupV2MemoryMax, cgroupV1MemoryMax} {
		raw, err := read(path)
		if err != nil {
			continue
		}
		if v, ok := parseCgroupMemoryLimit(raw); ok {
			soft := v / 100 * memoryLimitPercent
			if soft > 0 {
				return soft
			}
		}
	}
	return 0
}

func applyRuntimeMemoryLimit() {
	if limit := resolveRuntimeMemoryLimit(os.Getenv("GOMEMLIMIT"), os.ReadFile); limit > 0 {
		debug.SetMemoryLimit(limit)
		log.Printf("[runtime] applying GOMEMLIMIT soft limit %d bytes (85%% of container memory limit)", limit)
	}
}
