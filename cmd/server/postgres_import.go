package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/misakano7545/workbuddy2api-panel/internal/panel"
	"github.com/misakano7545/workbuddy2api-panel/internal/storage"
)

const localImportMetaKey = "local_import_v1"

// postgresImportState tracks the one-time local disk import across Load.
type postgresImportState struct {
	started           bool
	markDoneAfterLoad bool
}

// beginLocalImport prepares the one-time import before configuration is loaded.
func beginLocalImport(configPath string) (postgresImportState, error) {
	if !storage.IsPostgres() {
		return postgresImportState{}, nil
	}
	marker, _, err := storage.MetaGet(localImportMetaKey)
	if err != nil {
		return postgresImportState{}, fmt.Errorf("read import marker: %w", err)
	}
	switch marker {
	case "done":
		return postgresImportState{}, nil
	case "started":
		st := postgresImportState{started: true}
		if err := copyLocalConfig(configPath); err != nil {
			return st, err
		}
		return st, nil
	}
	hasObject, err := postgresObjectExists(configPath)
	if err != nil {
		return postgresImportState{}, err
	}
	if hasObject {
		return postgresImportState{}, storage.MetaSet(localImportMetaKey, "done")
	}
	hasLocal, err := localRegularFile(configPath)
	if err != nil {
		return postgresImportState{}, err
	}
	if !hasLocal {
		return postgresImportState{markDoneAfterLoad: true}, nil
	}
	if err := storage.MetaSet(localImportMetaKey, "started"); err != nil {
		return postgresImportState{}, err
	}
	st := postgresImportState{started: true}
	if err := copyLocalConfig(configPath); err != nil {
		return st, err
	}
	return st, nil
}

// finishLocalImport imports local state after Load succeeds and marks the import done.
func finishLocalImport(st postgresImportState, configPath string, cfg *Config) error {
	if !storage.IsPostgres() {
		return nil
	}
	if st.markDoneAfterLoad {
		return storage.MetaSet(localImportMetaKey, "done")
	}
	if !st.started {
		return nil
	}
	hasLocal, err := localRegularFile(configPath)
	if err != nil {
		return err
	}
	if hasLocal {
		n, err := importLocalTree(cfg, configPath)
		if err != nil {
			return err
		}
		log.Printf("[storage] imported %d local file(s) into PostgreSQL", n)
	}
	return storage.MetaSet(localImportMetaKey, "done")
}

func postgresObjectExists(path string) (bool, error) {
	_, err := storage.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func localRegularFile(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return fi.Mode().IsRegular(), nil
}

// copyLocalConfig copies the local config into PostgreSQL when the object is missing.
func copyLocalConfig(configPath string) error {
	hasObject, err := postgresObjectExists(configPath)
	if err != nil {
		return fmt.Errorf("stat config object: %w", err)
	}
	if hasObject {
		return nil
	}
	hasLocal, err := localRegularFile(configPath)
	if err != nil {
		return fmt.Errorf("stat local config: %w", err)
	}
	if !hasLocal {
		return nil
	}
	return importLocalFile(configPath, configPath)
}

func importLocalFile(localPath, logicalPath string) error {
	raw, err := os.ReadFile(localPath)
	if err != nil {
		return fmt.Errorf("read local file: %w", err)
	}
	dir := filepath.Dir(logicalPath)
	if dir != "" && dir != "." {
		if err := storage.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("mkdir storage dir: %w", err)
		}
	}
	if err := storage.WriteExclusive(logicalPath, raw, 0o600); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return fmt.Errorf("write storage object: %w", err)
	}
	return nil
}

// importLocalTree copies every owned local file into PostgreSQL. Existing objects
// are left untouched so the import can be retried after a failure.
func importLocalTree(cfg *Config, configPath string) (int, error) {
	imported := 0
	seen := map[string]bool{}
	addFile := func(localPath, logicalPath string) error {
		key := logicalPath
		if seen[key] {
			return nil
		}
		seen[key] = true
		before, err := postgresObjectExists(logicalPath)
		if err != nil {
			return err
		}
		if before {
			return nil
		}
		if err := importLocalFile(localPath, logicalPath); err != nil {
			return err
		}
		imported++
		return nil
	}

	// Config file.
	if ok, err := localRegularFile(configPath); err != nil {
		return imported, err
	} else if ok {
		if err := addFile(configPath, configPath); err != nil {
			return imported, err
		}
	}

	// Auth directory: top-level workbuddy*.json and their .bak files.
	if entries, err := os.ReadDir(cfg.AuthDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if !authImportName(name) {
				continue
			}
			local := filepath.Join(cfg.AuthDir, name)
			if ok, err := localRegularFile(local); err != nil {
				return imported, err
			} else if ok {
				if err := addFile(local, local); err != nil {
					return imported, err
				}
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return imported, fmt.Errorf("read auth dir: %w", err)
	}

	// Transfer backup tree.
	backupRoot := panel.TransferBackupRoot(cfg.AuthDir)
	if err := walkRegularFiles(backupRoot, func(local string) error {
		return addFile(local, local)
	}); err != nil {
		return imported, err
	}

	// State directory tree, excluding external or diagnostic files.
	stateDir := filepath.Dir(cfg.StateFile)
	if stateDir == "" {
		stateDir = "."
	}
	excludes := stateImportExcludes(cfg, configPath, stateDir)
	if err := walkRegularFiles(stateDir, func(local string) error {
		abs, err := filepath.Abs(local)
		if err != nil {
			return err
		}
		abs = filepath.Clean(abs)
		for _, ex := range excludes.files {
			if abs == ex {
				return nil
			}
		}
		for _, ex := range excludes.dirs {
			if withinDir(abs, ex) {
				return nil
			}
		}
		return addFile(local, local)
	}); err != nil {
		return imported, err
	}

	// Admin audit log outside the state tree.
	if cfg.Admin.AuditFile != "" {
		auditAbs, err := filepath.Abs(cfg.Admin.AuditFile)
		if err != nil {
			return imported, err
		}
		stateAbs, err := filepath.Abs(stateDir)
		if err != nil {
			return imported, err
		}
		if !withinDir(filepath.Clean(auditAbs), filepath.Clean(stateAbs)) {
			if ok, err := localRegularFile(cfg.Admin.AuditFile); err != nil {
				return imported, err
			} else if ok {
				if err := addFile(cfg.Admin.AuditFile, cfg.Admin.AuditFile); err != nil {
					return imported, err
				}
			}
		}
	}
	return imported, nil
}

type stateExcludes struct {
	files []string
	dirs  []string
}

func stateImportExcludes(cfg *Config, configPath, stateDir string) stateExcludes {
	var ex stateExcludes
	addFile := func(p string) {
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			ex.files = append(ex.files, filepath.Clean(abs))
		}
	}
	addDir := func(p string) {
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			ex.dirs = append(ex.dirs, filepath.Clean(abs))
		}
	}
	addFile(configPath)
	addFile(filepath.Join(stateDir, "output_probes.json"))
	addFile(cfg.Prompt.File)
	addFile(cfg.Upstream.DeviceTokenFile)
	addDir(cfg.Upstream.DumpDir)
	addDir(os.Getenv("WB2API_CAPTURE_DIR"))
	return ex
}

func walkRegularFiles(root string, fn func(string) error) error {
	info, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if info.Mode().IsRegular() {
			return fn(root)
		}
		return nil
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return fn(path)
	})
}

func withinDir(absFile, absDir string) bool {
	rel, err := filepath.Rel(absDir, absFile)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func authImportName(name string) bool {
	base := name
	if strings.HasSuffix(base, ".bak") {
		base = strings.TrimSuffix(base, ".bak")
	}
	ok, err := filepath.Match("workbuddy*.json", base)
	return err == nil && ok
}
