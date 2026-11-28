package token

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Meta はトークンについて token コマンドが書く情報（常駐側の state.json とは別ファイルにして、同時書き込みを避ける）。
type Meta struct {
	ObtainedAt        time.Time `json:"obtained_at,omitzero"`         // トークンを保存した日時
	UserName          string    `json:"user_name,omitempty"`          // 確認できた名前
	Passport          string    `json:"passport,omitempty"`           // 最後に作ったログイン URL の passport
	PassportCreatedAt time.Time `json:"passport_created_at,omitzero"` // その作成日時
}

// File はトークンの保存場所。Path にトークン、Path+".json" に Meta を置く。
type File struct {
	Path string
}

// MetaPath は Meta の保存場所。
func (f File) MetaPath() string { return f.Path + ".json" }

// Read は保存されたトークンを返す。まだ無ければ空文字。
func (f File) Read() (string, error) {
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// Write はトークンを保存する（600）。
func (f File) Write(token string) error {
	return writeFile(f.Path, []byte(token+"\n"))
}

// ReadMeta は Meta を返す。まだ無ければ空。
func (f File) ReadMeta() (Meta, error) {
	var m Meta
	b, err := os.ReadFile(f.MetaPath())
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(b, &m)
	return m, err
}

// WriteMeta は Meta を保存する（600）。
func (f File) WriteMeta(m Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(f.MetaPath(), append(b, '\n'))
}

// Provider はファイルのトークンを毎回読み、無ければ fallback（.env の MOODLE_TOKEN）を返す関数を作る（FR-56）。
func (f File) Provider(fallback string) func() (string, error) {
	return func() (string, error) {
		t, err := f.Read()
		if err != nil {
			return "", err
		}
		if t == "" {
			return fallback, nil
		}
		return t, nil
	}
}

// writeFile は一時ファイルに書いてから置き換える。フォルダは 700、ファイルは 600。
func writeFile(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // 置き換えに成功していれば何もしない
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
