package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// crudTimeout bounds every non-streaming storage operation.
	crudTimeout = 15 * time.Second
	// pgChunkSize is the maximum size of one wb2api_chunks row.
	pgChunkSize = 1 << 20
	// schemaLockKey serializes idempotent schema creation across processes.
	schemaLockKey int64 = 0x77623261 // "wb2a"
)

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS wb2api_objects (
		path TEXT PRIMARY KEY,
		size BIGINT NOT NULL CHECK (size >= 0),
		next_seq BIGINT NOT NULL CHECK (next_seq >= 0),
		updated_at TIMESTAMPTZ NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS wb2api_chunks (
		path TEXT NOT NULL REFERENCES wb2api_objects(path) ON DELETE CASCADE,
		seq BIGINT NOT NULL,
		data BYTEA NOT NULL,
		PRIMARY KEY (path, seq)
	)`,
	`CREATE TABLE IF NOT EXISTS wb2api_dirs (
		path TEXT PRIMARY KEY,
		updated_at TIMESTAMPTZ NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS wb2api_meta (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
}

// pgBackend stores logical files as chunk rows in PostgreSQL.
type pgBackend struct {
	pool    *pgxpool.Pool
	secrets []string
}

// newPostgresBackend parses the DSN, connects and ensures the schema.
func newPostgresBackend(dsn string) (*pgBackend, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("storage: invalid WB2A_POSTGRES_URI: %s",
			redactText(err.Error(), collectSecrets(dsn, nil)))
	}
	return newPostgresBackendWithConfig(cfg, collectSecrets(dsn, cfg))
}

func newPostgresBackendWithConfig(cfg *pgxpool.Config, secrets []string) (*pgBackend, error) {
	cfg.MaxConns = 8
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "wb2api-panel"
	ctx, cancel := context.WithTimeout(context.Background(), crudTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("storage: connect postgres: %s", redactText(err.Error(), secrets))
	}
	b := &pgBackend{pool: pool, secrets: secrets}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("storage: ping postgres: %s", redactText(err.Error(), secrets))
	}
	if err := b.ensureSchema(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("storage: init schema: %s", redactText(err.Error(), secrets))
	}
	return b, nil
}

// collectSecrets gathers strings that must never appear in logs or errors.
func collectSecrets(dsn string, cfg *pgxpool.Config) []string {
	var out []string
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	add(dsn)
	if cfg != nil && cfg.ConnConfig != nil {
		add(cfg.ConnConfig.Password)
	}
	if u, err := url.Parse(dsn); err == nil && u.User != nil {
		if pw, ok := u.User.Password(); ok {
			add(pw)
			add(url.QueryEscape(pw))
			add(url.PathEscape(pw))
		}
	}
	for _, field := range strings.Fields(dsn) {
		parts := strings.SplitN(field, "=", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "password") {
			add(parts[1])
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func redactText(msg string, secrets []string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "***")
		}
	}
	return msg
}

func (b *pgBackend) cleanErr(err error) error {
	if err == nil {
		return nil
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return err
	}
	return errors.New(redactText(err.Error(), b.secrets))
}

func (b *pgBackend) ensureSchema(ctx context.Context) error {
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, schemaLockKey); err != nil {
		return err
	}
	for _, stmt := range schemaStatements {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (b *pgBackend) close() error {
	if b.pool != nil {
		b.pool.Close()
		b.pool = nil
	}
	return nil
}

func (b *pgBackend) postgres() bool { return true }

func (b *pgBackend) display(path string) string {
	if key, err := normalizeKey(path); err == nil {
		return "postgres:" + key
	}
	return "postgres:" + filepath.ToSlash(filepath.Clean(path))
}

func crudCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), crudTimeout)
}

// normalizeKey canonicalizes a logical path to a slash-separated key.
func normalizeKey(path string) (string, error) {
	if path == "" {
		return "", &fs.PathError{Op: "storage", Path: path, Err: fs.ErrInvalid}
	}
	if strings.ContainsRune(path, 0) {
		return "", &fs.PathError{Op: "storage", Path: path, Err: fs.ErrInvalid}
	}
	key := filepath.ToSlash(filepath.Clean(path))
	if key == "" {
		key = "."
	}
	return key, nil
}

func isRootKey(key string) bool {
	if key == "." || key == "/" {
		return true
	}
	// Windows drive root such as "C:/" or bare "C:".
	if len(key) == 2 && key[1] == ':' {
		return true
	}
	if len(key) == 3 && key[1] == ':' && key[2] == '/' {
		return true
	}
	return false
}

func slashDir(key string) string {
	if isRootKey(key) {
		return key
	}
	i := strings.LastIndexByte(key, '/')
	if i < 0 {
		return "."
	}
	if i == 0 {
		return "/"
	}
	return key[:i]
}

func baseName(key string) string {
	if key == "." || key == "/" {
		return key
	}
	if i := strings.LastIndexByte(key, '/'); i >= 0 {
		return key[i+1:]
	}
	return key
}

// ancestors returns all parent directory keys of key, nearest first, excluding
// root markers.
func ancestors(key string) []string {
	var out []string
	d := slashDir(key)
	for !isRootKey(d) && d != "" && d != "." {
		out = append(out, d)
		next := slashDir(d)
		if next == d {
			break
		}
		d = next
	}
	return out
}

func prefixForDir(key string) string {
	if key == "." {
		return ""
	}
	if key == "/" {
		return "/"
	}
	return key + "/"
}

func joinKey(dirKey, name string) string {
	if dirKey == "." {
		return name
	}
	if dirKey == "/" {
		return "/" + name
	}
	return dirKey + "/" + name
}

func execBatch(ctx context.Context, tx pgx.Tx, batch *pgx.Batch) error {
	br := tx.SendBatch(ctx, batch)
	for range batch.Len() {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return err
		}
	}
	return br.Close()
}

func insertChunks(ctx context.Context, tx pgx.Tx, key string, startSeq int64, data []byte) (int64, error) {
	if len(data) == 0 {
		return 0, nil
	}
	batch := &pgx.Batch{}
	seq := startSeq
	for off := 0; off < len(data); off += pgChunkSize {
		end := off + pgChunkSize
		if end > len(data) {
			end = len(data)
		}
		batch.Queue(`INSERT INTO wb2api_chunks(path, seq, data) VALUES ($1, $2, $3)`, key, seq, data[off:end])
		seq++
	}
	if err := execBatch(ctx, tx, batch); err != nil {
		return 0, err
	}
	return int64(batch.Len()), nil
}

// ensureParents creates missing parent directory rows and rejects an ancestor
// that exists as a file.
func ensureParents(ctx context.Context, tx pgx.Tx, key string) error {
	anc := ancestors(key)
	if len(anc) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT path FROM wb2api_objects WHERE path = ANY($1)`, anc)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		return &fs.PathError{Op: "mkdir", Path: p, Err: syscall.ENOTDIR}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	now := time.Now()
	batch := &pgx.Batch{}
	for _, d := range anc {
		batch.Queue(`INSERT INTO wb2api_dirs(path, updated_at) VALUES ($1, $2) ON CONFLICT (path) DO NOTHING`, d, now)
	}
	return execBatch(ctx, tx, batch)
}

type pgFileInfo struct {
	name string
	size int64
	mode fs.FileMode
	mod  time.Time
}

func (fi pgFileInfo) Name() string       { return fi.name }
func (fi pgFileInfo) Size() int64        { return fi.size }
func (fi pgFileInfo) Mode() fs.FileMode  { return fi.mode }
func (fi pgFileInfo) ModTime() time.Time { return fi.mod }
func (fi pgFileInfo) IsDir() bool        { return fi.mode.IsDir() }
func (fi pgFileInfo) Sys() any           { return nil }

func (b *pgBackend) dirExists(ctx context.Context, key string) (bool, error) {
	if isRootKey(key) {
		return true, nil
	}
	prefix := prefixForDir(key)
	var exists bool
	err := b.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM wb2api_dirs WHERE path = $1)
		    OR EXISTS(SELECT 1 FROM wb2api_objects WHERE starts_with(path, $2))
		    OR EXISTS(SELECT 1 FROM wb2api_dirs WHERE starts_with(path, $2))`,
		key, prefix).Scan(&exists)
	return exists, err
}

func (b *pgBackend) objectExists(ctx context.Context, key string) (bool, error) {
	var exists bool
	err := b.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wb2api_objects WHERE path = $1)`, key).Scan(&exists)
	return exists, err
}

// txDirExists reports whether key is a directory, including virtual directories
// implied by child objects or directories. Must run inside the caller's tx.
func (b *pgBackend) txDirExists(ctx context.Context, tx pgx.Tx, key string) (bool, error) {
	prefix := prefixForDir(key)
	var exists bool
	err := tx.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM wb2api_dirs WHERE path = $1)
		    OR EXISTS(SELECT 1 FROM wb2api_objects WHERE starts_with(path, $2))
		    OR EXISTS(SELECT 1 FROM wb2api_dirs WHERE starts_with(path, $2))`,
		key, prefix).Scan(&exists)
	return exists, err
}

func (b *pgBackend) WriteFile(path string, data []byte, perm fs.FileMode) error {
	key, err := normalizeKey(path)
	if err != nil {
		return err
	}
	if isRootKey(key) {
		return &fs.PathError{Op: "write", Path: path, Err: syscall.EISDIR}
	}
	ctx, cancel := crudCtx()
	defer cancel()
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return b.cleanErr(err)
	}
	defer tx.Rollback(ctx)
	if err := ensureParents(ctx, tx, key); err != nil {
		return b.cleanErr(err)
	}
	isDir, err := b.txDirExists(ctx, tx, key)
	if err != nil {
		return b.cleanErr(err)
	}
	if isDir {
		return &fs.PathError{Op: "write", Path: path, Err: syscall.EISDIR}
	}
	nChunks := int64((len(data) + pgChunkSize - 1) / pgChunkSize)
	if _, err := tx.Exec(ctx,
		`INSERT INTO wb2api_objects(path, size, next_seq, updated_at) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (path) DO UPDATE SET size = EXCLUDED.size, next_seq = EXCLUDED.next_seq, updated_at = EXCLUDED.updated_at`,
		key, int64(len(data)), nChunks, time.Now()); err != nil {
		return b.cleanErr(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM wb2api_chunks WHERE path = $1`, key); err != nil {
		return b.cleanErr(err)
	}
	if _, err := insertChunks(ctx, tx, key, 0, data); err != nil {
		return b.cleanErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return b.cleanErr(err)
	}
	return nil
}

func (b *pgBackend) WriteExclusive(path string, data []byte, perm fs.FileMode) error {
	key, err := normalizeKey(path)
	if err != nil {
		return err
	}
	if isRootKey(key) {
		return &fs.PathError{Op: "create", Path: path, Err: fs.ErrExist}
	}
	ctx, cancel := crudCtx()
	defer cancel()
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return b.cleanErr(err)
	}
	defer tx.Rollback(ctx)
	if err := ensureParents(ctx, tx, key); err != nil {
		return b.cleanErr(err)
	}
	isDir, err := b.txDirExists(ctx, tx, key)
	if err != nil {
		return b.cleanErr(err)
	}
	if isDir {
		return &fs.PathError{Op: "create", Path: path, Err: fs.ErrExist}
	}
	nChunks := int64((len(data) + pgChunkSize - 1) / pgChunkSize)
	ct, err := tx.Exec(ctx,
		`INSERT INTO wb2api_objects(path, size, next_seq, updated_at) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (path) DO NOTHING`,
		key, int64(len(data)), nChunks, time.Now())
	if err != nil {
		return b.cleanErr(err)
	}
	if ct.RowsAffected() == 0 {
		return &fs.PathError{Op: "create", Path: path, Err: fs.ErrExist}
	}
	if _, err := insertChunks(ctx, tx, key, 0, data); err != nil {
		return b.cleanErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return b.cleanErr(err)
	}
	return nil
}

func (b *pgBackend) Append(path string, data []byte) error {
	key, err := normalizeKey(path)
	if err != nil {
		return err
	}
	if isRootKey(key) {
		return &fs.PathError{Op: "append", Path: path, Err: syscall.EISDIR}
	}
	ctx, cancel := crudCtx()
	defer cancel()
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return b.cleanErr(err)
	}
	defer tx.Rollback(ctx)
	if err := ensureParents(ctx, tx, key); err != nil {
		return b.cleanErr(err)
	}
	isDir, err := b.txDirExists(ctx, tx, key)
	if err != nil {
		return b.cleanErr(err)
	}
	if isDir {
		return &fs.PathError{Op: "append", Path: path, Err: syscall.EISDIR}
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO wb2api_objects(path, size, next_seq, updated_at) VALUES ($1, 0, 0, $2)
		 ON CONFLICT (path) DO NOTHING`, key, time.Now()); err != nil {
		return b.cleanErr(err)
	}
	var nextSeq, size int64
	if err := tx.QueryRow(ctx,
		`SELECT next_seq, size FROM wb2api_objects WHERE path = $1 FOR UPDATE`, key).Scan(&nextSeq, &size); err != nil {
		return b.cleanErr(err)
	}
	added, err := insertChunks(ctx, tx, key, nextSeq, data)
	if err != nil {
		return b.cleanErr(err)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE wb2api_objects SET size = $2, next_seq = $3, updated_at = $4 WHERE path = $1`,
		key, size+int64(len(data)), nextSeq+added, time.Now()); err != nil {
		return b.cleanErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return b.cleanErr(err)
	}
	return nil
}

func (b *pgBackend) ReadFile(path string) ([]byte, error) {
	key, err := normalizeKey(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := crudCtx()
	defer cancel()
	tx, err := b.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, b.cleanErr(err)
	}
	defer tx.Rollback(ctx)
	var size int64
	err = tx.QueryRow(ctx, `SELECT size FROM wb2api_objects WHERE path = $1`, key).Scan(&size)
	if errors.Is(err, pgx.ErrNoRows) {
		exists, derr := b.txDirExists(ctx, tx, key)
		if derr != nil {
			return nil, b.cleanErr(derr)
		}
		if exists {
			return nil, &fs.PathError{Op: "read", Path: path, Err: syscall.EISDIR}
		}
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	if err != nil {
		return nil, b.cleanErr(err)
	}
	capHint := size
	if capHint > 64<<20 {
		capHint = 64 << 20
	}
	buf := make([]byte, 0, capHint)
	rows, err := tx.Query(ctx, `SELECT data FROM wb2api_chunks WHERE path = $1 ORDER BY seq`, key)
	if err != nil {
		return nil, b.cleanErr(err)
	}
	for rows.Next() {
		var chunk []byte
		if err := rows.Scan(&chunk); err != nil {
			rows.Close()
			return nil, b.cleanErr(err)
		}
		buf = append(buf, chunk...)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, b.cleanErr(err)
	}
	rows.Close()
	return buf, nil
}

// pgReader streams chunks of one object without loading the whole file.
type pgReader struct {
	b      *pgBackend
	ctx    context.Context
	cancel context.CancelFunc
	tx     pgx.Tx
	rows   pgx.Rows
	cur    []byte
	off    int
	err    error
	closed bool
}

func (r *pgReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if r.off < len(r.cur) {
			n := copy(p, r.cur[r.off:])
			r.off += n
			return n, nil
		}
		if r.closed {
			if r.err != nil {
				return 0, r.err
			}
			return 0, io.EOF
		}
		if r.err != nil {
			return 0, r.err
		}
		if !r.rows.Next() {
			if err := r.rows.Err(); err != nil {
				r.err = r.b.cleanErr(err)
				_ = r.Close()
				return 0, r.err
			}
			_ = r.Close()
			r.err = io.EOF
			return 0, io.EOF
		}
		var data []byte
		if err := r.rows.Scan(&data); err != nil {
			r.err = r.b.cleanErr(err)
			_ = r.Close()
			return 0, r.err
		}
		r.cur = data
		r.off = 0
	}
}

func (r *pgReader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	if r.rows != nil {
		r.rows.Close()
		r.rows = nil
	}
	if r.tx != nil {
		ctx, cancel := context.WithTimeout(context.Background(), crudTimeout)
		_ = r.tx.Rollback(ctx)
		cancel()
		r.tx = nil
	}
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	return nil
}

func (b *pgBackend) Open(path string) (io.ReadCloser, error) {
	key, err := normalizeKey(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	tx, err := b.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		cancel()
		return nil, b.cleanErr(err)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wb2api_objects WHERE path = $1)`, key).Scan(&exists); err != nil {
		_ = tx.Rollback(ctx)
		cancel()
		return nil, b.cleanErr(err)
	}
	if !exists {
		var dirOK bool
		if isRootKey(key) {
			dirOK = true
		} else {
			prefix := prefixForDir(key)
			qerr := tx.QueryRow(ctx,
				`SELECT EXISTS(SELECT 1 FROM wb2api_dirs WHERE path = $1)
				    OR EXISTS(SELECT 1 FROM wb2api_objects WHERE starts_with(path, $2))
				    OR EXISTS(SELECT 1 FROM wb2api_dirs WHERE starts_with(path, $2))`,
				key, prefix).Scan(&dirOK)
			if qerr != nil {
				_ = tx.Rollback(ctx)
				cancel()
				return nil, b.cleanErr(qerr)
			}
		}
		_ = tx.Rollback(ctx)
		cancel()
		if dirOK {
			return nil, &fs.PathError{Op: "open", Path: path, Err: syscall.EISDIR}
		}
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	rows, err := tx.Query(ctx, `SELECT data FROM wb2api_chunks WHERE path = $1 ORDER BY seq`, key)
	if err != nil {
		_ = tx.Rollback(ctx)
		cancel()
		return nil, b.cleanErr(err)
	}
	return &pgReader{b: b, ctx: ctx, cancel: cancel, tx: tx, rows: rows}, nil
}

type pgDirEntry struct {
	b    *pgBackend
	key  string
	name string
	dir  bool
}

func (e pgDirEntry) Name() string { return e.name }
func (e pgDirEntry) IsDir() bool  { return e.dir }
func (e pgDirEntry) Type() fs.FileMode {
	if e.dir {
		return fs.ModeDir
	}
	return 0
}
func (e pgDirEntry) Info() (fs.FileInfo, error) { return e.b.Stat(e.key) }

func (b *pgBackend) ReadDir(path string) ([]fs.DirEntry, error) {
	key, err := normalizeKey(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := crudCtx()
	defer cancel()
	if !isRootKey(key) {
		ok, derr := b.dirExists(ctx, key)
		if derr != nil {
			return nil, b.cleanErr(derr)
		}
		if !ok {
			if obj, oerr := b.objectExists(ctx, key); oerr == nil && obj {
				return nil, &fs.PathError{Op: "readdirent", Path: path, Err: syscall.ENOTDIR}
			}
			return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		}
	}
	prefix := prefixForDir(key)
	var rows pgx.Rows
	if key == "." {
		rows, err = b.pool.Query(ctx,
			`SELECT path, false FROM wb2api_objects WHERE NOT starts_with(path, '/')
			 UNION ALL
			 SELECT path, true FROM wb2api_dirs WHERE NOT starts_with(path, '/')`)
	} else {
		rows, err = b.pool.Query(ctx,
			`SELECT path, false FROM wb2api_objects WHERE starts_with(path, $1)
			 UNION ALL
			 SELECT path, true FROM wb2api_dirs WHERE starts_with(path, $1)`, prefix)
	}
	if err != nil {
		return nil, b.cleanErr(err)
	}
	defer rows.Close()
	objNames := map[string]bool{}
	dirNames := map[string]bool{}
	for rows.Next() {
		var p string
		var isDirRow bool
		if err := rows.Scan(&p, &isDirRow); err != nil {
			return nil, b.cleanErr(err)
		}
		rest := strings.TrimPrefix(p, prefix)
		if rest == "" || rest == p && prefix != "" {
			continue
		}
		name := rest
		deeper := false
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			name = rest[:i]
			deeper = true
		}
		if name == "" {
			continue
		}
		if deeper || isDirRow {
			dirNames[name] = true
		} else {
			objNames[name] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, b.cleanErr(err)
	}
	names := make([]string, 0, len(objNames)+len(dirNames))
	for name := range objNames {
		names = append(names, name)
	}
	for name := range dirNames {
		if !objNames[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	out := make([]fs.DirEntry, 0, len(names))
	for _, name := range names {
		out = append(out, pgDirEntry{
			b:    b,
			key:  joinKey(key, name),
			name: name,
			dir:  !objNames[name] && dirNames[name],
		})
	}
	return out, nil
}

func (b *pgBackend) Stat(path string) (fs.FileInfo, error) {
	key, err := normalizeKey(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := crudCtx()
	defer cancel()
	if isRootKey(key) {
		return pgFileInfo{name: baseName(key), mode: 0o755 | fs.ModeDir, mod: time.Now()}, nil
	}
	var size int64
	var updated time.Time
	err = b.pool.QueryRow(ctx, `SELECT size, updated_at FROM wb2api_objects WHERE path = $1`, key).Scan(&size, &updated)
	if err == nil {
		return pgFileInfo{name: baseName(key), size: size, mode: 0o600, mod: updated}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, b.cleanErr(err)
	}
	var dirMod time.Time
	err = b.pool.QueryRow(ctx, `SELECT updated_at FROM wb2api_dirs WHERE path = $1`, key).Scan(&dirMod)
	if err == nil {
		return pgFileInfo{name: baseName(key), mode: 0o755 | fs.ModeDir, mod: dirMod}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, b.cleanErr(err)
	}
	prefix := prefixForDir(key)
	var exists bool
	err = b.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM wb2api_objects WHERE starts_with(path, $1))
		    OR EXISTS(SELECT 1 FROM wb2api_dirs WHERE starts_with(path, $1))`, prefix).Scan(&exists)
	if err != nil {
		return nil, b.cleanErr(err)
	}
	if !exists {
		return nil, &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
	}
	var mod time.Time
	err = b.pool.QueryRow(ctx,
		`SELECT COALESCE(max(u), now()) FROM (
			SELECT updated_at AS u FROM wb2api_objects WHERE starts_with(path, $1)
			UNION ALL
			SELECT updated_at AS u FROM wb2api_dirs WHERE starts_with(path, $1)
		) t`, prefix).Scan(&mod)
	if err != nil {
		return nil, b.cleanErr(err)
	}
	return pgFileInfo{name: baseName(key), mode: 0o755 | fs.ModeDir, mod: mod}, nil
}

func (b *pgBackend) Remove(path string) error {
	key, err := normalizeKey(path)
	if err != nil {
		return err
	}
	if isRootKey(key) {
		return &fs.PathError{Op: "remove", Path: path, Err: syscall.EISDIR}
	}
	ctx, cancel := crudCtx()
	defer cancel()
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return b.cleanErr(err)
	}
	defer tx.Rollback(ctx)
	ct, err := tx.Exec(ctx, `DELETE FROM wb2api_objects WHERE path = $1`, key)
	if err != nil {
		return b.cleanErr(err)
	}
	if ct.RowsAffected() > 0 {
		if err := tx.Commit(ctx); err != nil {
			return b.cleanErr(err)
		}
		return nil
	}
	prefix := prefixForDir(key)
	var children bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM wb2api_objects WHERE starts_with(path, $1))
		    OR EXISTS(SELECT 1 FROM wb2api_dirs WHERE starts_with(path, $1))`, prefix).Scan(&children); err != nil {
		return b.cleanErr(err)
	}
	if children {
		return &fs.PathError{Op: "remove", Path: path, Err: syscall.ENOTEMPTY}
	}
	ct, err = tx.Exec(ctx, `DELETE FROM wb2api_dirs WHERE path = $1`, key)
	if err != nil {
		return b.cleanErr(err)
	}
	if ct.RowsAffected() == 0 {
		return &fs.PathError{Op: "remove", Path: path, Err: fs.ErrNotExist}
	}
	if err := tx.Commit(ctx); err != nil {
		return b.cleanErr(err)
	}
	return nil
}

func (b *pgBackend) RemoveAll(path string) error {
	key, err := normalizeKey(path)
	if err != nil {
		return err
	}
	if isRootKey(key) {
		return &fs.PathError{Op: "removeall", Path: path, Err: fs.ErrInvalid}
	}
	ctx, cancel := crudCtx()
	defer cancel()
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return b.cleanErr(err)
	}
	defer tx.Rollback(ctx)
	prefix := prefixForDir(key)
	if _, err := tx.Exec(ctx, `DELETE FROM wb2api_objects WHERE path = $1 OR starts_with(path, $2)`, key, prefix); err != nil {
		return b.cleanErr(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM wb2api_dirs WHERE path = $1 OR starts_with(path, $2)`, key, prefix); err != nil {
		return b.cleanErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return b.cleanErr(err)
	}
	return nil
}

func (b *pgBackend) MkdirAll(path string, perm fs.FileMode) error {
	key, err := normalizeKey(path)
	if err != nil {
		return err
	}
	if isRootKey(key) {
		return nil
	}
	ctx, cancel := crudCtx()
	defer cancel()
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return b.cleanErr(err)
	}
	defer tx.Rollback(ctx)
	chain := append([]string{key}, ancestors(key)...)
	rows, err := tx.Query(ctx, `SELECT path FROM wb2api_objects WHERE path = ANY($1)`, chain)
	if err != nil {
		return b.cleanErr(err)
	}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return b.cleanErr(err)
		}
		rows.Close()
		return &fs.PathError{Op: "mkdir", Path: p, Err: syscall.ENOTDIR}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return b.cleanErr(err)
	}
	rows.Close()
	now := time.Now()
	batch := &pgx.Batch{}
	for _, d := range chain {
		batch.Queue(`INSERT INTO wb2api_dirs(path, updated_at) VALUES ($1, $2) ON CONFLICT (path) DO NOTHING`, d, now)
	}
	if err := execBatch(ctx, tx, batch); err != nil {
		return b.cleanErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return b.cleanErr(err)
	}
	return nil
}

func (b *pgBackend) Mkdir(path string, perm fs.FileMode) error {
	key, err := normalizeKey(path)
	if err != nil {
		return err
	}
	if isRootKey(key) {
		return &fs.PathError{Op: "mkdir", Path: path, Err: fs.ErrExist}
	}
	ctx, cancel := crudCtx()
	defer cancel()
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return b.cleanErr(err)
	}
	defer tx.Rollback(ctx)
	prefix := prefixForDir(key)
	var exists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM wb2api_objects WHERE path = $1)
		    OR EXISTS(SELECT 1 FROM wb2api_dirs WHERE path = $1)
		    OR EXISTS(SELECT 1 FROM wb2api_objects WHERE starts_with(path, $2))
		    OR EXISTS(SELECT 1 FROM wb2api_dirs WHERE starts_with(path, $2))`, key, prefix).Scan(&exists); err != nil {
		return b.cleanErr(err)
	}
	if exists {
		return &fs.PathError{Op: "mkdir", Path: path, Err: fs.ErrExist}
	}
	parent := slashDir(key)
	if !isRootKey(parent) && parent != "." {
		var parentObj, parentOK bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM wb2api_objects WHERE path = $1)`,
			parent).Scan(&parentObj); err != nil {
			return b.cleanErr(err)
		}
		if parentObj {
			return &fs.PathError{Op: "mkdir", Path: path, Err: syscall.ENOTDIR}
		}
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM wb2api_dirs WHERE path = $1)
			    OR EXISTS(SELECT 1 FROM wb2api_objects WHERE starts_with(path, $2))
			    OR EXISTS(SELECT 1 FROM wb2api_dirs WHERE starts_with(path, $2))`,
			parent, prefixForDir(parent)).Scan(&parentOK); err != nil {
			return b.cleanErr(err)
		}
		if !parentOK {
			return &fs.PathError{Op: "mkdir", Path: path, Err: fs.ErrNotExist}
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO wb2api_dirs(path, updated_at) VALUES ($1, $2)`, key, time.Now()); err != nil {
		return b.cleanErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return b.cleanErr(err)
	}
	return nil
}

func (b *pgBackend) Chmod(path string, mode fs.FileMode) error { return nil }

func (b *pgBackend) MetaGet(key string) (string, bool, error) {
	ctx, cancel := crudCtx()
	defer cancel()
	var value string
	err := b.pool.QueryRow(ctx, `SELECT value FROM wb2api_meta WHERE key = $1`, key).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, b.cleanErr(err)
	}
	return value, true, nil
}

func (b *pgBackend) MetaSet(key, value string) error {
	ctx, cancel := crudCtx()
	defer cancel()
	_, err := b.pool.Exec(ctx,
		`INSERT INTO wb2api_meta(key, value) VALUES ($1, $2)
		 ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, key, value)
	return b.cleanErr(err)
}
