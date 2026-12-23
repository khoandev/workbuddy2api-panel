// Package storage abstracts the server's logical file operations.
//
// When WB2A_POSTGRES_URI is set, objects live in PostgreSQL; otherwise the
// backend is the local filesystem and behaves exactly like os + safefile.
package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// backend is the storage engine behind the package-level wrappers.
type backend interface {
	ReadFile(path string) ([]byte, error)
	Open(path string) (io.ReadCloser, error)
	ReadDir(path string) ([]fs.DirEntry, error)
	Stat(path string) (fs.FileInfo, error)

	WriteFile(path string, b []byte, perm fs.FileMode) error
	WriteExclusive(path string, b []byte, perm fs.FileMode) error
	Append(path string, b []byte) error
	Remove(path string) error
	RemoveAll(path string) error
	MkdirAll(path string, perm fs.FileMode) error
	Mkdir(path string, perm fs.FileMode) error
	Chmod(path string, mode fs.FileMode) error

	MetaGet(key string) (string, bool, error)
	MetaSet(key, value string) error

	display(path string) string
	postgres() bool
	close() error
}

var (
	backendMu sync.RWMutex
	active    backend = localBackend{}
)

func current() backend {
	backendMu.RLock()
	defer backendMu.RUnlock()
	return active
}

func setBackend(b backend) {
	backendMu.Lock()
	active = b
	backendMu.Unlock()
}

// InitFromEnv selects the backend from WB2A_POSTGRES_URI. An empty value keeps
// the local filesystem backend. Any PostgreSQL error is fatal for the caller:
// there is deliberately no fallback to local disk.
func InitFromEnv() error {
	uri := strings.TrimSpace(os.Getenv("WB2A_POSTGRES_URI"))
	if uri == "" {
		setBackend(localBackend{})
		return nil
	}
	b, err := newPostgresBackend(uri)
	if err != nil {
		return err
	}
	setBackend(b)
	return nil
}

// Close releases backend resources and restores the local backend.
func Close() error {
	backendMu.Lock()
	b := active
	active = localBackend{}
	backendMu.Unlock()
	if b == nil {
		return nil
	}
	return b.close()
}

// IsPostgres reports whether the active backend stores objects in PostgreSQL.
func IsPostgres() bool { return current().postgres() }

// DisplayPath returns a safe user-facing path: the raw path on local disk,
// "postgres:<key>" in PostgreSQL mode (never the URI, host or credentials).
func DisplayPath(path string) string { return current().display(path) }

// ReadFile reads the whole object.
func ReadFile(path string) ([]byte, error) { return current().ReadFile(path) }

// Open opens an object for streaming reads.
func Open(path string) (io.ReadCloser, error) { return current().Open(path) }

// ReadDir lists direct children of a directory.
func ReadDir(path string) ([]fs.DirEntry, error) { return current().ReadDir(path) }

// Stat returns file info for an object or directory.
func Stat(path string) (fs.FileInfo, error) { return current().Stat(path) }

// WriteFile atomically replaces an object.
func WriteFile(path string, b []byte, perm fs.FileMode) error {
	return current().WriteFile(path, b, perm)
}

// WriteExclusive creates an object, failing with fs.ErrExist if it exists.
func WriteExclusive(path string, b []byte, perm fs.FileMode) error {
	return current().WriteExclusive(path, b, perm)
}

// Append appends bytes to an object, creating it when missing.
func Append(path string, b []byte) error { return current().Append(path, b) }

// Remove deletes a single object (or an empty directory).
func Remove(path string) error { return current().Remove(path) }

// RemoveAll deletes an object or directory tree.
func RemoveAll(path string) error { return current().RemoveAll(path) }

// MkdirAll creates a directory and its parents.
func MkdirAll(path string, perm fs.FileMode) error { return current().MkdirAll(path, perm) }

// Mkdir creates a single directory.
func Mkdir(path string, perm fs.FileMode) error { return current().Mkdir(path, perm) }

// Chmod changes permissions when the backend supports it (no-op on PostgreSQL).
func Chmod(path string, mode fs.FileMode) error { return current().Chmod(path, mode) }

// MetaGet reads a bootstrap metadata key. The local backend does not persist it.
func MetaGet(key string) (string, bool, error) { return current().MetaGet(key) }

// MetaSet writes a bootstrap metadata key. The local backend ignores it.
func MetaSet(key, value string) error { return current().MetaSet(key, value) }

// Bak returns the backup path for path.
func Bak(path string) string { return path + ".bak" }

// ReadSafe reads path and falls back to <path>.bak when validation fails.
// Semantics and messages match internal/safefile.Read.
func ReadSafe(path string, valid func([]byte) bool) ([]byte, error) {
	if valid == nil {
		valid = json.Valid
	}
	b, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	b = stripBOM(b)
	if valid(b) {
		return b, nil
	}
	why := describe(b)
	if bak, bakErr := ReadFile(Bak(path)); bakErr == nil && valid(bak) {
		log.Printf("WARN: safefile: %s %s，已回退到 %s（原文件保持不动，下次写入前会另存 .bad）",
			DisplayPath(path), why, DisplayPath(Bak(path)))
		return bak, nil
	}
	return nil, fmt.Errorf("%s %s，且没有可用的 %s", DisplayPath(path), why, filepath.Base(Bak(path)))
}

// WriteKeep replaces path like WriteFile, keeping the previous valid content
// in <path>.bak and saving corrupt content to <path>.bad-<timestamp>.
// Semantics and messages match internal/safefile.WriteKeep.
func WriteKeep(path string, b []byte, perm fs.FileMode) error {
	if err := keep(path, perm); err != nil {
		return err
	}
	return WriteFile(path, b, perm)
}

func keep(path string, perm fs.FileMode) error {
	prev, err := ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	prev = stripBOM(prev)
	if !json.Valid(prev) {
		bad := path + ".bad-" + time.Now().Format("20060102-150405")
		if err := WriteFile(bad, prev, perm); err != nil {
			return err
		}
		log.Printf("WARN: safefile: %s %s，已另存 %s", DisplayPath(path), describe(prev), DisplayPath(bad))
		return nil
	}
	if old, err := ReadFile(Bak(path)); err == nil && bytes.Equal(old, prev) {
		return nil
	}
	return WriteFile(Bak(path), prev, perm)
}

func stripBOM(b []byte) []byte {
	return bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
}

func describe(b []byte) string {
	switch {
	case len(b) == 0:
		return "是空文件"
	case len(bytes.Trim(b, "\x00")) == 0:
		return strconv.Itoa(len(b)) + " 字节全为 0"
	case len(bytes.TrimSpace(b)) == 0:
		return "只有空白字符"
	}
	return "不是合法 JSON"
}
