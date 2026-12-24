package panel

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReloadSkipsParsingWhenDirSignatureUnchanged(t *testing.T) {
	e := newReloadEnv(t)
	now := time.Now().Add(24 * time.Hour).Unix()

	e.writeAuth("keep", "at-keep", now)
	e.writeAuth("u1", "at1", now)
	if res, err := e.panel.reloadIfChanged("poll"); err != nil {
		t.Fatal(err)
	} else if res.Added != 2 {
		t.Fatalf("准备阶段 added=%d want 2", res.Added)
	}

	path := filepath.Join(e.dir, "workbuddy-u1.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.Repeat([]byte("x"), len(raw))
	if err := os.WriteFile(path, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}

	res, err := e.panel.reloadIfChanged("poll")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Skipped || res.Reason != "目录未变化" || res.ParseErrors != 0 {
		t.Fatalf("结果 = %+v, want skipped with no parse errors", res)
	}
	if !e.poolUIDs()["u1"] {
		t.Fatal("u1 被误移出池")
	}
}
