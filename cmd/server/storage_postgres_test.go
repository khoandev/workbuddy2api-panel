package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/misakano7545/workbuddy2api-panel/internal/auth"
	"github.com/misakano7545/workbuddy2api-panel/internal/livecfg"
	"github.com/misakano7545/workbuddy2api-panel/internal/panel"
	"github.com/misakano7545/workbuddy2api-panel/internal/pool"
	"github.com/misakano7545/workbuddy2api-panel/internal/scheduler"
	"github.com/misakano7545/workbuddy2api-panel/internal/storage"
	"github.com/misakano7545/workbuddy2api-panel/internal/taskhist"
	"github.com/misakano7545/workbuddy2api-panel/internal/upstream"
	"github.com/misakano7545/workbuddy2api-panel/internal/usage"
)

func dsnWithSearchPath(raw, schema string) (string, error) {
	if strings.HasPrefix(raw, "postgres://") || strings.HasPrefix(raw, "postgresql://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", err
		}
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		return u.String(), nil
	}
	return raw + " search_path=" + schema, nil
}

// initTestPostgresStorage creates an isolated schema and points the storage
// package at it through WB2A_POSTGRES_URI. It restores env and closes storage.
func initTestPostgresStorage(t *testing.T) {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("WB2A_TEST_POSTGRES_URI"))
	if raw == "" {
		t.Skip("WB2A_TEST_POSTGRES_URI not set")
	}
	oldEnv, hadEnv := os.LookupEnv("WB2A_POSTGRES_URI")
	t.Cleanup(func() {
		if hadEnv {
			_ = os.Setenv("WB2A_POSTGRES_URI", oldEnv)
		} else {
			_ = os.Unsetenv("WB2A_POSTGRES_URI")
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	adminCfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatalf("parse WB2A_TEST_POSTGRES_URI: %v", err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		t.Fatalf("connect test postgres: %v", err)
	}
	schema := fmt.Sprintf("wb2a_srv_test_%d_%d", os.Getpid(), time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer dropCancel()
		_, _ = admin.Exec(dropCtx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	dsn, err := dsnWithSearchPath(raw, schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Setenv("WB2A_POSTGRES_URI", dsn); err != nil {
		t.Fatal(err)
	}
	if err := storage.InitFromEnv(); err != nil {
		t.Fatalf("storage.InitFromEnv: %v", err)
	}
	t.Cleanup(func() { _ = storage.Close() })
}

func TestPostgresBackendIntegration(t *testing.T) {
	initTestPostgresStorage(t)
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	authDir := filepath.Join(tmp, "auths")
	stateFile := filepath.Join(tmp, "data", "state.json")

	// WriteExclusive + Load.
	cfg := Default()
	cfg.APIKey = "sk-pg-test"
	cfg.AuthDir = authDir
	cfg.StateFile = stateFile
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	rawCfg, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.WriteExclusive(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatalf("WriteExclusive config: %v", err)
	}
	if err := storage.WriteExclusive(cfgPath, rawCfg, 0o600); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("WriteExclusive duplicate err = %v", err)
	}
	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.APIKey != "sk-pg-test" || loaded.AuthDir != authDir || loaded.StateFile != stateFile {
		t.Fatalf("Load mismatch: api=%q auth=%q state=%q", loaded.APIKey, loaded.AuthDir, loaded.StateFile)
	}
	if got := storage.DisplayPath(cfgPath); !strings.HasPrefix(got, "postgres:") {
		t.Fatalf("DisplayPath = %q", got)
	}

	// WriteDefault in a separate path.
	defPath := filepath.Join(tmp, "default", "config.json")
	key, err := WriteDefault(defPath)
	if err != nil {
		t.Fatalf("WriteDefault: %v", err)
	}
	defCfg, err := Load(defPath)
	if err != nil || defCfg.APIKey != key {
		t.Fatalf("Load default = %v key=%q want %q", err, defCfg.APIKey, key)
	}

	// Auth round-trip + save.
	authPath := filepath.Join(authDir, "workbuddy-uid1.json")
	authRaw := `{"auth":{"accessToken":"at","refreshToken":"rt","expiresAt":1,"domain":""},"account":{"uid":"uid1","nickname":"nick"}}`
	if err := storage.WriteFile(authPath, []byte(authRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	auths, err := auth.LoadDir(authDir)
	if err != nil || len(auths) != 1 {
		t.Fatalf("auth.LoadDir = %d, %v", len(auths), err)
	}
	a := auths[0]
	if a.UID != "uid1" || a.AccessToken != "at" {
		t.Fatalf("auth = uid %q token %q", a.UID, a.AccessToken)
	}
	a.Lock()
	a.AccessToken = "at-updated"
	a.Unlock()
	if err := a.SaveAtomic(); err != nil {
		t.Fatalf("SaveAtomic: %v", err)
	}
	if raw, err := storage.ReadSafe(authPath, nil); err != nil || !strings.Contains(string(raw), "at-updated") {
		t.Fatalf("saved auth = %s, %v", raw, err)
	}

	// Pool state round-trip.
	p := pool.New(stateFile)
	p.Add(a)
	p.Flush()
	p.Close()
	if _, err := storage.Stat(stateFile); err != nil {
		t.Fatalf("state.json stat: %v", err)
	}
	p2 := pool.New(stateFile)
	if got := len(p2.List()); got != 1 {
		t.Fatalf("pool reloaded %d accounts want 1", got)
	}
	p2.Close()

	// saveConfig writes through storage and keeps .bak.
	up := upstream.New()
	sch := scheduler.New(scheduler.Config{Pool: p2, Upstream: up})
	live := livecfg.New(livecfg.Snapshot{ModelFallback: cfg.Pool.ModelFallback})
	if _, err := saveConfig([]byte(`{"api_key":"sk-pg-saved"}`), cfgPath, live, p2, up, sch, nil, nil, loaded); err != nil {
		t.Fatalf("saveConfig: %v", err)
	}
	reloaded, err := Load(cfgPath)
	if err != nil || reloaded.APIKey != "sk-pg-saved" {
		t.Fatalf("Load after save = %q, %v", reloaded.APIKey, err)
	}
	if _, err := storage.Stat(cfgPath + ".bak"); err != nil {
		t.Fatalf("config backup missing: %v", err)
	}
	p2.Close()

	// Usage round-trip.
	usagePath := filepath.Join(tmp, "data", "usage.json")
	u := usage.New(usagePath)
	u.Add(time.Now(), "cn", "uid1", "model-x", usage.Delta{
		PromptTokens: 2, HasPromptTokens: true,
		CompletionTokens: 3, HasCompletion: true,
		TotalTokens: 5, HasTotal: true,
	}, true)
	u.Save()
	u2 := usage.New(usagePath)
	if snap := u2.Snapshot(24, nil); snap.Totals.Requests != 1 || snap.Totals.TotalTokens != 5 {
		t.Fatalf("usage reload = %+v", snap.Totals)
	}

	// Panel log store round-trip.
	store := panel.NewLogStore(filepath.Join(tmp, "panel-logs"), 7, 0)
	if store == nil {
		t.Fatal("NewLogStore nil")
	}
	now := time.Now()
	store.AppendBatch([]panel.LogEntry{
		{TS: now.Add(-time.Second), Seq: 1, Ch: panel.ChTask, Text: "first line"},
		{TS: now, Seq: 2, Ch: panel.ChSys, Text: "second line"},
	})
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	again := panel.NewLogStore(filepath.Join(tmp, "panel-logs"), 7, 0)
	if got := again.Backfill(10); len(got) != 2 || got[0].Text != "first line" || got[1].Text != "second line" {
		t.Fatalf("logstore backfill = %+v", got)
	}

	// Task history round-trip.
	histDir := filepath.Join(tmp, "task-history")
	th := taskhist.Open(histDir, 30, 100)
	if err := th.Record(taskhist.Entry{
		Time: now.Format(time.RFC3339), UID: "uid1", Task: taskhist.TaskCheckin,
		Status: taskhist.StatusOK, OK: true, Note: "ok",
	}); err != nil {
		t.Fatalf("taskhist.Record: %v", err)
	}
	if err := th.Close(); err != nil {
		t.Fatal(err)
	}
	th2 := taskhist.Open(histDir, 30, 100)
	entries, err := th2.Read(taskhist.Filter{Limit: 10})
	if err != nil || len(entries) != 1 || entries[0].UID != "uid1" {
		t.Fatalf("taskhist.Read = %+v, %v", entries, err)
	}
}

func TestPostgresBootstrapImport(t *testing.T) {
	initTestPostgresStorage(t)
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	authDir := filepath.Join(tmp, "auths")
	stateDir := filepath.Join(tmp, "data")
	stateFile := filepath.Join(stateDir, "state.json")

	cfg := Default()
	cfg.APIKey = "sk-import"
	cfg.AuthDir = authDir
	cfg.StateFile = stateFile
	cfg.Admin.AuditFile = filepath.Join(stateDir, "admin_audit.log")
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	rawCfg, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(authDir, "workbuddy-uid1.json")
	authRaw := []byte(`{"auth":{"accessToken":"at","refreshToken":"rt","expiresAt":1,"domain":""},"account":{"uid":"uid1"}}`)
	usagePath := filepath.Join(stateDir, "usage.json")
	histRel := filepath.Join("task-history", "2026-12-23.jsonl")
	histPath := filepath.Join(stateDir, histRel)
	reqRel := filepath.Join("request-logs", "requests-2026-12-23.jsonl")
	reqPath := filepath.Join(stateDir, reqRel)
	panelRel := filepath.Join("panel-logs", "panel-2026-12-23.jsonl")
	panelPath := filepath.Join(stateDir, panelRel)
	probePath := filepath.Join(stateDir, "output_probes.json")

	writes := map[string][]byte{
		cfgPath:   rawCfg,
		authPath:  authRaw,
		stateFile: []byte(`{"accounts":{}}`),
		usagePath: []byte(`{"version":1,"buckets":[]}`),
		histPath:  []byte(`{"uid":"uid1"}` + "\n"),
		reqPath:   []byte(`{"req":"1"}` + "\n"),
		panelPath: []byte(`{"ch":"sys","text":"x"}` + "\n"),
		probePath: []byte(`{"probe":true}`),
	}
	for path, body := range writes {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(authPath, filepath.Join(stateDir, "link.json")); err != nil {
		t.Logf("symlink skipped: %v", err)
	}

	st, err := beginLocalImport(cfgPath)
	if err != nil {
		t.Fatalf("beginLocalImport: %v", err)
	}
	if !st.started {
		t.Fatal("import not started")
	}
	if _, err := storage.Stat(cfgPath); err != nil {
		t.Fatalf("config not imported: %v", err)
	}
	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.APIKey != "sk-import" {
		t.Fatalf("loaded api key %q", loaded.APIKey)
	}
	if err := finishLocalImport(st, cfgPath, loaded); err != nil {
		t.Fatalf("finishLocalImport: %v", err)
	}
	if marker, ok, err := storage.MetaGet(localImportMetaKey); err != nil || !ok || marker != "done" {
		t.Fatalf("import marker = %q %v %v", marker, ok, err)
	}

	for _, path := range []string{authPath, stateFile, usagePath, histPath, reqPath, panelPath} {
		got, err := storage.ReadFile(path)
		if err != nil {
			t.Fatalf("imported %s missing: %v", path, err)
		}
		if !bytes.Equal(got, writes[path]) {
			t.Fatalf("imported %s mismatch", path)
		}
	}
	if _, err := storage.Stat(probePath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("output_probes.json should not be imported: %v", err)
	}
	// Local fixtures are untouched.
	for path, body := range writes {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("local fixture changed %s: %v", path, err)
		}
	}

	// A second start does not overwrite PostgreSQL from modified local files.
	modifiedCfg := bytes.Replace(rawCfg, []byte("sk-import"), []byte("sk-local-changed"), 1)
	if err := os.WriteFile(cfgPath, modifiedCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, []byte(`{"local":"changed"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st2, err := beginLocalImport(cfgPath)
	if err != nil {
		t.Fatalf("beginLocalImport rerun: %v", err)
	}
	if st2.started || st2.markDoneAfterLoad {
		t.Fatalf("import restarted after done: %+v", st2)
	}
	loaded2, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load rerun: %v", err)
	}
	if loaded2.APIKey != "sk-import" {
		t.Fatalf("rerun overwrote config: %q", loaded2.APIKey)
	}
	if err := finishLocalImport(st2, cfgPath, loaded2); err != nil {
		t.Fatal(err)
	}
	if got, err := storage.ReadFile(stateFile); err != nil || string(got) != `{"accounts":{}}` {
		t.Fatalf("rerun overwrote state: %q %v", got, err)
	}

	// Simulate a restart with the local fixture deleted.
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(tmp); err != nil {
		t.Fatal(err)
	}
	if err := storage.InitFromEnv(); err != nil {
		t.Fatalf("re-init storage: %v", err)
	}
	st3, err := beginLocalImport(cfgPath)
	if err != nil || st3.started {
		t.Fatalf("beginLocalImport after restart = %+v, %v", st3, err)
	}
	loaded3, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load after restart: %v", err)
	}
	if loaded3.APIKey != "sk-import" {
		t.Fatalf("api key after restart = %q", loaded3.APIKey)
	}
	auths, err := auth.LoadDir(loaded3.AuthDir)
	if err != nil || len(auths) != 1 || auths[0].UID != "uid1" {
		t.Fatalf("auth after restart = %+v, %v", auths, err)
	}
	if got, err := storage.ReadFile(stateFile); err != nil || string(got) != `{"accounts":{}}` {
		t.Fatalf("state after restart = %q %v", got, err)
	}
	if _, err := os.Stat(tmp); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("local dir recreated after restart: %v", err)
	}
}
