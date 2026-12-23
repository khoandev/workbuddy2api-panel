package storage

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/misakano7545/workbuddy2api-panel/internal/safefile"
)

// localBackend wraps the operating system and safefile, preserving the
// pre-PostgreSQL behavior of the server.
type localBackend struct{}

// ensureLocalDir creates missing parent directories with 0755 so local writes
// match the PostgreSQL backend's implicit parent creation.
func ensureLocalDir(path string) {
	dir := filepath.Dir(path)
	if dir == "" || dir == "." || dir == string(filepath.Separator) {
		return
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		_ = os.MkdirAll(dir, 0o755)
	}
}

func (localBackend) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (localBackend) Open(path string) (io.ReadCloser, error) { return os.Open(path) }

func (localBackend) ReadDir(path string) ([]fs.DirEntry, error) { return os.ReadDir(path) }

func (localBackend) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

func (localBackend) WriteFile(path string, b []byte, perm fs.FileMode) error {
	ensureLocalDir(path)
	return safefile.Write(path, b, perm)
}

func (localBackend) WriteExclusive(path string, b []byte, perm fs.FileMode) error {
	ensureLocalDir(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func (localBackend) Append(path string, b []byte) error {
	ensureLocalDir(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if len(b) > 0 {
		if _, err := f.Write(b); err != nil {
			_ = f.Close()
			return err
		}
	}
	return f.Close()
}

func (localBackend) Remove(path string) error { return os.Remove(path) }

func (localBackend) RemoveAll(path string) error { return os.RemoveAll(path) }

func (localBackend) MkdirAll(path string, perm fs.FileMode) error { return os.MkdirAll(path, perm) }

func (localBackend) Mkdir(path string, perm fs.FileMode) error { return os.Mkdir(path, perm) }

func (localBackend) Chmod(path string, mode fs.FileMode) error { return os.Chmod(path, mode) }

func (localBackend) MetaGet(string) (string, bool, error) { return "", false, nil }

func (localBackend) MetaSet(string, string) error { return nil }

func (localBackend) display(path string) string { return path }

func (localBackend) postgres() bool { return false }

func (localBackend) close() error { return nil }
