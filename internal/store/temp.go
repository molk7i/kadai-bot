package store

import (
	"errors"
	"os"
	"path/filepath"
)

// OpenCopy は src の状態ファイルを一時フォルダにコピーして開く（-dry-run 用）。
// 書き込みはコピーにだけ行われ、本物の状態ファイルは変わらない。cleanup で一時フォルダを消す。
func OpenCopy(src string) (st *Store, cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "kadai-bot-dryrun-*")
	if err != nil {
		return nil, nil, err
	}
	cleanup = func() { os.RemoveAll(dir) }
	dst := filepath.Join(dir, "state.json")
	b, err := os.ReadFile(src)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		cleanup()
		return nil, nil, err
	default:
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			cleanup()
			return nil, nil, err
		}
	}
	st, err = Open(dst)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return st, cleanup, nil
}
