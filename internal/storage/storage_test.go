package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// newTestBackend activates a fresh local directory or an isolated PostgreSQL
// schema (when WB2A_TEST_POSTGRES_URI is set) and returns the test root key.
func newTestBackend(t *testing.T) (string, bool) {
	t.Helper()
	uri := strings.TrimSpace(os.Getenv("WB2A_TEST_POSTGRES_URI"))
	if uri == "" {
		setBackend(localBackend{})
		t.Cleanup(func() { setBackend(localBackend{}) })
		return t.TempDir(), false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	adminCfg, err := pgxpool.ParseConfig(uri)
	if err != nil {
		t.Fatalf("parse WB2A_TEST_POSTGRES_URI: %v", err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		t.Fatalf("connect test postgres: %v", err)
	}
	schema := fmt.Sprintf("wb2a_test_%d_%d", os.Getpid(), time.Now().UnixNano())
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
	cfg, err := pgxpool.ParseConfig(uri)
	if err != nil {
		t.Fatalf("parse test uri: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	b, err := newPostgresBackendWithConfig(cfg, collectSecrets(uri, cfg))
	if err != nil {
		t.Fatalf("init postgres backend: %v", err)
	}
	setBackend(b)
	t.Cleanup(func() {
		setBackend(localBackend{})
		_ = b.close()
	})
	return "work", true
}

func runBothBackends(t *testing.T, fn func(t *testing.T, base string, pg bool)) {
	t.Helper()
	t.Run("local", func(t *testing.T) {
		base, pg := newTestBackend(t)
		fn(t, base, pg)
	})
	t.Run("postgres", func(t *testing.T) {
		if strings.TrimSpace(os.Getenv("WB2A_TEST_POSTGRES_URI")) == "" {
			t.Skip("WB2A_TEST_POSTGRES_URI not set")
		}
		base, pg := newTestBackend(t)
		fn(t, base, pg)
	})
}

func TestStorageFiles(t *testing.T) {
	runBothBackends(t, func(t *testing.T, base string, pg bool) {
		path := filepath.Join(base, "a", "b", "file.txt")
		data := bytes.Repeat([]byte("0123456789abcdef"), (pgChunkSize+3000)/16+1)
		if err := WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		got, err := ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("ReadFile mismatch: len=%d want %d", len(got), len(data))
		}
		fi, err := Stat(path)
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if fi.Size() != int64(len(data)) || fi.IsDir() {
			t.Fatalf("Stat = size %d dir %v", fi.Size(), fi.IsDir())
		}
		if fi.ModTime().IsZero() {
			t.Fatal("ModTime is zero")
		}

		rc, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		streamed, err := io.ReadAll(io.LimitReader(rc, int64(len(data))+1))
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if err := rc.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if !bytes.Equal(streamed, data) {
			t.Fatalf("Open mismatch: len=%d", len(streamed))
		}

		// Empty file keeps an object row.
		empty := filepath.Join(base, "empty")
		if err := WriteFile(empty, nil, 0o600); err != nil {
			t.Fatalf("WriteFile empty: %v", err)
		}
		got, err = ReadFile(empty)
		if err != nil || len(got) != 0 {
			t.Fatalf("ReadFile empty = %q, %v", got, err)
		}
		if fi, err := Stat(empty); err != nil || fi.Size() != 0 {
			t.Fatalf("Stat empty = %v, %v", fi, err)
		}
		if err := Append(empty, nil); err != nil {
			t.Fatalf("Append empty bytes: %v", err)
		}

		// Append ordering and chunk boundaries.
		if err := Append(empty, []byte("start\n")); err != nil {
			t.Fatalf("Append: %v", err)
		}
		if err := Append(empty, []byte("one\n")); err != nil {
			t.Fatalf("Append: %v", err)
		}
		big := bytes.Repeat([]byte("Z"), pgChunkSize+10)
		if err := Append(empty, big); err != nil {
			t.Fatalf("Append big: %v", err)
		}
		want := append([]byte("start\none\n"), big...)
		got, err = ReadFile(empty)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("ReadFile append mismatch: len=%d want %d err=%v", len(got), len(want), err)
		}
		if fi, err := Stat(empty); err != nil || fi.Size() != int64(len(want)) {
			t.Fatalf("Stat appended = %v, %v", fi, err)
		}

		// WriteExclusive never overwrites.
		excl := filepath.Join(base, "exclusive")
		old := []byte(`{"old":true}`)
		if err := WriteExclusive(excl, old, 0o600); err != nil {
			t.Fatalf("WriteExclusive: %v", err)
		}
		if err := WriteExclusive(excl, []byte(`{"new":true}`), 0o600); err == nil {
			t.Fatal("WriteExclusive duplicate succeeded")
		} else if !errors.Is(err, fs.ErrExist) || !os.IsExist(err) {
			t.Fatalf("WriteExclusive duplicate err = %v", err)
		}
		if got, err := ReadFile(excl); err != nil || !bytes.Equal(got, old) {
			t.Fatalf("WriteExclusive modified old content: %q %v", got, err)
		}

		// Missing file errors satisfy both errors.Is and os.IsNotExist.
		missing := filepath.Join(base, "missing")
		if _, err := ReadFile(missing); err == nil || !errors.Is(err, fs.ErrNotExist) || !os.IsNotExist(err) {
			t.Fatalf("ReadFile missing err = %v", err)
		}
		if _, err := Stat(missing); err == nil || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Stat missing err = %v", err)
		}
		if _, err := Open(missing); err == nil || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Open missing err = %v", err)
		}
	})
}

func TestStorageDirTree(t *testing.T) {
	runBothBackends(t, func(t *testing.T, base string, pg bool) {
		dir := filepath.Join(base, "a", "b")
		if err := MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := Mkdir(filepath.Join(dir, "c"), 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		if err := Mkdir(filepath.Join(dir, "c"), 0o755); err == nil || !errors.Is(err, fs.ErrExist) {
			t.Fatalf("Mkdir duplicate err = %v", err)
		}
		if err := Mkdir(filepath.Join(base, "nope", "child"), 0o755); err == nil || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Mkdir missing parent err = %v", err)
		}
		file := filepath.Join(dir, "f.txt")
		payload := []byte(`{"hello":"world"}`)
		if err := WriteFile(file, payload, 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := WriteFile(dir, payload, 0o600); err == nil {
			t.Fatal("WriteFile on directory succeeded")
		} else if pg && !errors.Is(err, syscall.EISDIR) {
			t.Fatalf("WriteFile on directory err = %v", err)
		}
		if err := WriteExclusive(dir, payload, 0o600); err == nil || !errors.Is(err, fs.ErrExist) {
			t.Fatalf("WriteExclusive on directory err = %v", err)
		}
		if err := Append(dir, payload); err == nil {
			t.Fatal("Append on directory succeeded")
		} else if pg && !errors.Is(err, syscall.EISDIR) {
			t.Fatalf("Append on directory err = %v", err)
		}
		blocker := filepath.Join(base, "blocker")
		if err := WriteFile(blocker, payload, 0o600); err != nil {
			t.Fatalf("WriteFile blocker: %v", err)
		}
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"WriteFile under file", WriteFile(filepath.Join(blocker, "x"), payload, 0o600)},
			{"WriteExclusive under file", WriteExclusive(filepath.Join(blocker, "x"), payload, 0o600)},
			{"Append under file", Append(filepath.Join(blocker, "x"), payload)},
			{"MkdirAll under file", MkdirAll(filepath.Join(blocker, "x"), 0o755)},
			{"Mkdir under file", Mkdir(filepath.Join(blocker, "x"), 0o755)},
		} {
			if tc.err == nil {
				t.Fatalf("%s succeeded", tc.name)
			}
			if pg && !errors.Is(tc.err, syscall.ENOTDIR) {
				t.Fatalf("%s err = %v, want ENOTDIR", tc.name, tc.err)
			}
		}
		if _, err := Stat(filepath.Join(blocker, "x")); err == nil {
			t.Fatal("dir row created under file object")
		}

		entries, err := ReadDir(filepath.Join(base, "a"))
		if err != nil {
			t.Fatalf("ReadDir a: %v", err)
		}
		if len(entries) != 1 || entries[0].Name() != "b" || !entries[0].IsDir() {
			t.Fatalf("ReadDir a = %+v", entries)
		}
		entries, err = ReadDir(dir)
		if err != nil {
			t.Fatalf("ReadDir b: %v", err)
		}
		if len(entries) != 2 || entries[0].Name() != "c" || !entries[0].IsDir() || entries[1].Name() != "f.txt" || entries[1].IsDir() {
			t.Fatalf("ReadDir b = %+v", entries)
		}
		info, err := entries[1].Info()
		if err != nil || info.Size() != int64(len(payload)) {
			t.Fatalf("DirEntry.Info f.txt = %v, %v", info, err)
		}
		if fi, err := Stat(dir); err != nil || !fi.IsDir() {
			t.Fatalf("Stat dir = %v, %v", fi, err)
		}
		if _, err := ReadFile(dir); err == nil {
			t.Fatal("ReadFile on directory succeeded")
		}
		if _, err := ReadDir(file); err == nil {
			t.Fatal("ReadDir on file succeeded")
		}
		if err := Remove(file); err != nil {
			t.Fatalf("Remove file: %v", err)
		}
		if err := Remove(file); err == nil || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Remove missing err = %v", err)
		}
		if err := Remove(dir); err == nil {
			t.Fatal("Remove non-empty directory succeeded")
		}
		if err := Remove(filepath.Join(dir, "c")); err != nil {
			t.Fatalf("Remove empty dir: %v", err)
		}
		if err := Remove(dir); err != nil {
			t.Fatalf("Remove now-empty dir: %v", err)
		}

		// RemoveAll deletes descendants and cascades chunk rows.
		if err := MkdirAll(filepath.Join(base, "tree", "d"), 0o755); err != nil {
			t.Fatalf("MkdirAll tree: %v", err)
		}
		deep := filepath.Join(base, "tree", "d", "deep.dat")
		if err := WriteFile(deep, bytes.Repeat([]byte("x"), pgChunkSize+5), 0o600); err != nil {
			t.Fatalf("WriteFile deep: %v", err)
		}
		if err := RemoveAll(filepath.Join(base, "tree")); err != nil {
			t.Fatalf("RemoveAll: %v", err)
		}
		if _, err := Stat(deep); err == nil || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Stat after RemoveAll err = %v", err)
		}

		// Prefix matching respects path boundaries for ReadDir/RemoveAll.
		sibDir := filepath.Join(base, "data")
		sibFile := filepath.Join(sibDir, "inside")
		if err := WriteFile(sibFile, payload, 0o600); err != nil {
			t.Fatalf("WriteFile sibFile: %v", err)
		}
		sibSibling := filepath.Join(base, "database.json")
		if err := WriteFile(sibSibling, payload, 0o600); err != nil {
			t.Fatalf("WriteFile sibSibling: %v", err)
		}
		entries, err = ReadDir(sibDir)
		if err != nil || len(entries) != 1 || entries[0].Name() != "inside" {
			t.Fatalf("ReadDir sibling prefix = %+v, %v", entries, err)
		}
		backup1 := filepath.Join(base, "auths", ".transfer-backups", "a.json")
		backup2 := filepath.Join(base, "auths", ".transfer-backups2", "b.json")
		if err := WriteFile(backup1, payload, 0o600); err != nil {
			t.Fatalf("WriteFile backup1: %v", err)
		}
		if err := WriteFile(backup2, payload, 0o600); err != nil {
			t.Fatalf("WriteFile backup2: %v", err)
		}
		if err := RemoveAll(filepath.Join(base, "auths", ".transfer-backups")); err != nil {
			t.Fatalf("RemoveAll backup1: %v", err)
		}
		if _, err := Stat(backup1); err == nil || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("backup1 still exists: %v", err)
		}
		if _, err := Stat(backup2); err != nil {
			t.Fatalf("RemoveAll deleted sibling prefix: %v", err)
		}
		if pg {
			b := current().(*pgBackend)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var n int
			if err := b.pool.QueryRow(ctx, `SELECT count(*) FROM wb2api_chunks WHERE starts_with(path, $1)`, filepath.ToSlash(filepath.Join(base, "tree"))+"/").Scan(&n); err != nil {
				t.Fatalf("count chunks: %v", err)
			}
			if n != 0 {
				t.Fatalf("orphan chunks after RemoveAll = %d", n)
			}
			if err := RemoveAll("."); err == nil {
				t.Fatal("RemoveAll(.) on PostgreSQL succeeded")
			}
		}
	})
}

func TestStorageReadSafeWriteKeep(t *testing.T) {
	runBothBackends(t, func(t *testing.T, base string, pg bool) {
		path := filepath.Join(base, "state.json")
		bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"a":1}`)...)
		if err := WriteFile(path, bom, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadSafe(path, nil)
		if err != nil || string(got) != `{"a":1}` {
			t.Fatalf("ReadSafe BOM = %q, %v", got, err)
		}

		if err := WriteKeep(path, []byte(`{"a":2}`), 0o600); err != nil {
			t.Fatalf("WriteKeep 1: %v", err)
		}
		got, err = ReadFile(Bak(path))
		if err != nil || string(got) != `{"a":1}` {
			t.Fatalf("bak = %q, %v", got, err)
		}
		if got, err := ReadFile(path); err != nil || string(got) != `{"a":2}` {
			t.Fatalf("path after WriteKeep = %q, %v", got, err)
		}

		// .bak already equal to previous content: do not rewrite it.
		if err := WriteFile(path, []byte(`{"a":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
		bakInfo, err := Stat(Bak(path))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		if err := WriteKeep(path, []byte(`{"a":3}`), 0o600); err != nil {
			t.Fatalf("WriteKeep 2: %v", err)
		}
		bakInfo2, err := Stat(Bak(path))
		if err != nil {
			t.Fatal(err)
		}
		if !bakInfo.ModTime().Equal(bakInfo2.ModTime()) {
			t.Fatalf("bak rewritten despite identical content: %v -> %v", bakInfo.ModTime(), bakInfo2.ModTime())
		}

		// Corrupt primary: ReadSafe falls back to .bak; WriteKeep stores .bad-*.
		zeros := make([]byte, 8)
		if err := WriteFile(path, zeros, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err = ReadSafe(path, nil)
		if err != nil || string(got) != `{"a":1}` {
			t.Fatalf("ReadSafe fallback = %q, %v", got, err)
		}
		if err := WriteKeep(path, []byte(`{"a":4}`), 0o600); err != nil {
			t.Fatalf("WriteKeep corrupt: %v", err)
		}
		entries, err := ReadDir(base)
		if err != nil {
			t.Fatal(err)
		}
		badName := ""
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "state.json.bad-") {
				badName = e.Name()
			}
		}
		if badName == "" {
			t.Fatal("missing .bad-* file after WriteKeep of corrupt primary")
		}
		if raw, err := ReadFile(filepath.Join(base, badName)); err != nil || !bytes.Equal(raw, zeros) {
			t.Fatalf(".bad file = %v, %v", raw, err)
		}
		if got, err := ReadFile(Bak(path)); err != nil || string(got) != `{"a":1}` {
			t.Fatalf("bak polluted by corrupt primary: %q, %v", got, err)
		}

		// Missing primary must not be resurrected from .bak.
		missing := filepath.Join(base, "gone.json")
		if err := WriteFile(Bak(missing), []byte(`{"ok":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSafe(missing, nil); err == nil || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("ReadSafe missing with bak err = %v", err)
		}

		// Both primary and .bak corrupt: descriptive error.
		both := filepath.Join(base, "both.json")
		if err := WriteFile(both, zeros, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := WriteFile(Bak(both), []byte("not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSafe(both, nil); err == nil || !strings.Contains(err.Error(), "且没有可用的") {
			t.Fatalf("ReadSafe both corrupt err = %v", err)
		}

		// Custom validator.
		custom := filepath.Join(base, "custom.txt")
		if err := WriteFile(custom, []byte("ok"), 0o600); err != nil {
			t.Fatal(err)
		}
		if raw, err := ReadSafe(custom, func(b []byte) bool { return string(b) == "ok" }); err != nil || string(raw) != "ok" {
			t.Fatalf("ReadSafe custom = %q, %v", raw, err)
		}

		// WriteKeep on a missing primary simply creates it.
		fresh := filepath.Join(base, "fresh.json")
		if err := WriteKeep(fresh, []byte(`{}`), 0o600); err != nil {
			t.Fatalf("WriteKeep fresh: %v", err)
		}

		display := DisplayPath(path)
		if pg {
			if !strings.HasPrefix(display, "postgres:") {
				t.Fatalf("DisplayPath = %q", display)
			}
		} else if display != path {
			t.Fatalf("local DisplayPath = %q want %q", display, path)
		}
	})
}

func TestStorageMetaAndRedaction(t *testing.T) {
	runBothBackends(t, func(t *testing.T, base string, pg bool) {
		if _, ok, err := MetaGet("nope"); err != nil || ok {
			t.Fatalf("MetaGet missing = %v, %v", ok, err)
		}
		if err := MetaSet("k", "v1"); err != nil {
			t.Fatal(err)
		}
		if err := MetaSet("k", "v2"); err != nil {
			t.Fatal(err)
		}
		got, ok, err := MetaGet("k")
		if err != nil {
			t.Fatalf("MetaGet: %v", err)
		}
		if pg {
			if !ok || got != "v2" {
				t.Fatalf("MetaGet = %q %v want v2", got, ok)
			}
		} else if ok || got != "" {
			t.Fatalf("local MetaGet = %q %v want not persisted", got, ok)
		}
	})
	_, err := newPostgresBackend("postgres://user:supersecret@bad host/db")
	if err == nil {
		t.Fatal("invalid DSN accepted")
	}
	if strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("error leaked password: %v", err)
	}
}

func TestStorageConcurrentAppend(t *testing.T) {
	runBothBackends(t, func(t *testing.T, base string, pg bool) {
		path := filepath.Join(base, "concurrent.log")
		const workers, perWorker = 8, 10
		var wg sync.WaitGroup
		errs := make(chan error, workers*perWorker)
		for w := range workers {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for i := range perWorker {
					line := fmt.Sprintf("%02d-%02d\n", w, i)
					if err := Append(path, []byte(line)); err != nil {
						errs <- err
						return
					}
				}
			}(w)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("Append: %v", err)
		}
		raw, err := ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		if len(lines) != workers*perWorker {
			t.Fatalf("lines = %d want %d", len(lines), workers*perWorker)
		}
		seen := map[string]bool{}
		for _, ln := range lines {
			if len(ln) != 5 || seen[ln] {
				t.Fatalf("bad/duplicate line %q", ln)
			}
			seen[ln] = true
		}

		// Atomic replace: readers never observe a partial payload.
		target := filepath.Join(base, "atomic.json")
		payloadA := bytes.Repeat([]byte("A"), 64<<10)
		payloadB := bytes.Repeat([]byte("B"), 64<<10)
		if err := WriteFile(target, payloadA, 0o600); err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		readerErr := make(chan error, 1)
		go func() {
			for {
				select {
				case <-stop:
					readerErr <- nil
					return
				default:
				}
				raw, err := ReadFile(target)
				if err != nil {
					readerErr <- err
					return
				}
				if !bytes.Equal(raw, payloadA) && !bytes.Equal(raw, payloadB) {
					readerErr <- fmt.Errorf("partial read len=%d", len(raw))
					return
				}
			}
		}()
		for i := range 20 {
			p := payloadA
			if i%2 == 1 {
				p = payloadB
			}
			if err := WriteFile(target, p, 0o600); err != nil {
				close(stop)
				<-readerErr
				t.Fatalf("WriteFile: %v", err)
			}
		}
		close(stop)
		if err := <-readerErr; err != nil {
			t.Fatalf("concurrent reader: %v", err)
		}
	})
}
