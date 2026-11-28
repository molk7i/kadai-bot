package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Store は state.json の読み書きを担当する。複数のゴルーチンから使ってよい。
type Store struct {
	path string
	mu   sync.Mutex
	s    *State
}

// Open は path の状態ファイルを読む。無ければ空の状態で始める。
// 壊れている・知らない版のときはエラーにする（勝手に初期化しない）。
func Open(path string) (*Store, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Store{path: path, s: New()}, nil
	}
	if err != nil {
		return nil, err
	}
	s, err := decode(b)
	if err != nil {
		return nil, fmt.Errorf("%s を読めません: %w（中身を確認するか、退避してから起動し直してください）", path, err)
	}
	return &Store{path: path, s: s}, nil
}

func decode(b []byte) (*State, error) {
	var s State
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&s); err != nil {
		return nil, err
	}
	switch s.Version {
	case Version:
	case 0:
		return nil, errors.New("version がありません")
	default:
		return nil, fmt.Errorf("知らない版です（version %d、このプログラムは %d）", s.Version, Version)
	}
	s.ensure()
	return &s, nil
}

// Path は状態ファイルの場所。
func (st *Store) Path() string { return st.path }

// View は状態を読むだけのときに使う。fn の中で状態を書き換えないこと。
func (st *Store) View(fn func(s *State)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	fn(st.s)
}

// Update は状態を書き換えて保存する。fn がエラーを返したとき・保存に失敗したときは、変更を取り消す。
func (st *Store) Update(fn func(s *State) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	work, err := clone(st.s)
	if err != nil {
		return err
	}
	if err := fn(work); err != nil {
		return err
	}
	if err := writeAtomic(st.path, work); err != nil {
		return err
	}
	st.s = work
	return nil
}

// clone は状態のコピーを作る（JSON を経由。データは小さい）。
func clone(s *State) (*State, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return decode(b)
}

// writeAtomic は一時ファイルに書いてから置き換える。途中で止まっても元のファイルは残る（NFR-REL-02）。
func writeAtomic(path string, s *State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	// 置き換えたことをディスクに確定させる（失敗しても内容は正しいので無視）
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
