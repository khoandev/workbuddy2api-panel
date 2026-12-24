package main

import (
	"errors"
	"testing"
)

func TestResolveRuntimeMemoryLimit(t *testing.T) {
	readFrom := func(files map[string]string) func(string) ([]byte, error) {
		return func(path string) ([]byte, error) {
			s, ok := files[path]
			if !ok {
				return nil, errors.New("not found")
			}
			return []byte(s), nil
		}
	}
	called := false
	readSpy := func(path string) ([]byte, error) {
		called = true
		return nil, errors.New("should not be called")
	}

	if got := resolveRuntimeMemoryLimit("400MiB", readSpy); got != 0 {
		t.Fatalf("explicit env limit = %d, want 0", got)
	}
	if called {
		t.Fatal("explicit GOMEMLIMIT should not read cgroup files")
	}

	if got := resolveRuntimeMemoryLimit("", readFrom(map[string]string{
		cgroupV2MemoryMax: "536870912\n",
	})); got != 456340265 {
		t.Fatalf("v2 limit = %d, want 456340265", got)
	}

	if got := resolveRuntimeMemoryLimit("", readFrom(map[string]string{
		cgroupV2MemoryMax: "max\n",
		cgroupV1MemoryMax: "536870912\n",
	})); got != 456340265 {
		t.Fatalf("v1 fallback limit = %d, want 456340265", got)
	}

	for _, files := range []map[string]string{
		{cgroupV1MemoryMax: "9223372036854771712\n"},
		{},
		{cgroupV2MemoryMax: "\n"},
		{cgroupV2MemoryMax: "0\n"},
		{cgroupV2MemoryMax: "garbage\n"},
	} {
		if got := resolveRuntimeMemoryLimit("", readFrom(files)); got != 0 {
			t.Fatalf("files %v = %d, want 0", files, got)
		}
	}

	if got := resolveRuntimeMemoryLimit("", readFrom(map[string]string{
		cgroupV2MemoryMax: "1099511627776\n",
	})); got != 934584883545 {
		t.Fatalf("1 TiB limit = %d, want 934584883545", got)
	}
}
