package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
)

func TestOpenMissingFileStartsEmpty(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.View(func(s *State) {
		if s.Version != Version || s.Sent == nil || s.KnownItems == nil {
			t.Errorf("空の状態が正しくない: %+v", s)
		}
	})
}

func TestSaveAndReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "state.json") // フォルダが無くても作る
	st, _ := Open(path)
	now := time.Date(2026, 11, 28, 22, 40, 0, 0, time.FixedZone("JST", 9*3600))
	a := hope.Assignment{EventID: 1, CMID: 101, Name: "レポート課題3", Course: "情報システム論", Due: now.Add(time.Hour), URL: "https://x"}

	err := st.Update(func(s *State) error {
		s.HopeCache = HopeCache{FetchedAt: now, Assignments: []hope.Assignment{a}}
		s.MarkSent("line", "deadline:1:2:1h", now)
		s.HopeToken.LastValidAt = now
		s.KnownItems["assign:10"] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("パーミッション = %v", info.Mode().Perm())
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "sub", "*.tmp-*")); len(m) != 0 {
		t.Errorf("一時ファイルが残っている: %v", m)
	}

	st2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st2.View(func(s *State) {
		if !s.HopeCache.FetchedAt.Equal(now) || len(s.HopeCache.Assignments) != 1 {
			t.Errorf("キャッシュが戻らない: %+v", s.HopeCache)
		}
		got := s.HopeCache.Assignments[0]
		if got.Name != a.Name || !got.Due.Equal(a.Due) || got.CMID != 101 {
			t.Errorf("課題が戻らない: %+v", got)
		}
		if !s.WasSent("line", "deadline:1:2:1h") || s.WasSent("discord", "deadline:1:2:1h") {
			t.Error("送信済みは送り先ごと")
		}
		if !s.KnownItems["assign:10"] || !s.HopeToken.LastValidAt.Equal(now) {
			t.Error("その他の項目が戻らない")
		}
	})
}

func TestUpdateErrorRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, _ := Open(path)
	st.Update(func(s *State) error { s.TokenAlerted = true; return nil })

	err := st.Update(func(s *State) error {
		s.TokenAlerted = false
		s.KnownItems["x"] = true
		return errors.New("途中で失敗")
	})
	if err == nil {
		t.Fatal("エラーが返るはず")
	}
	st.View(func(s *State) {
		if !s.TokenAlerted || s.KnownItems["x"] {
			t.Error("失敗した変更はメモリにも残らない")
		}
	})
	st2, _ := Open(path)
	st2.View(func(s *State) {
		if !s.TokenAlerted {
			t.Error("ファイルも元のまま")
		}
	})
}

func TestSaveFailureKeepsOldFileAndMemory(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root では書き込み禁止にできない")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, _ := Open(path)
	st.Update(func(s *State) error { s.TokenAlerted = true; return nil })
	before, _ := os.ReadFile(path)

	os.Chmod(dir, 0o500) // 書き込み禁止にして保存を失敗させる
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	err := st.Update(func(s *State) error { s.TokenAlerted = false; return nil })
	if err == nil {
		t.Fatal("保存に失敗するはず")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Error("元のファイルが変わった")
	}
	st.View(func(s *State) {
		if !s.TokenAlerted {
			t.Error("保存に失敗した変更はメモリにも残らない")
		}
	})
}

func TestOpenBrokenFiles(t *testing.T) {
	tests := map[string]string{
		"壊れた JSON":   `{"version":1,`,
		"version なし": `{"sent":{}}`,
		"知らない版":      `{"version":99}`,
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			os.WriteFile(path, []byte(content), 0o600)
			_, err := Open(path)
			if err == nil {
				t.Fatal("エラーになるはず")
			}
			if !strings.Contains(err.Error(), "state.json") {
				t.Errorf("どのファイルか分かるように: %v", err)
			}
			b, _ := os.ReadFile(path)
			if string(b) != content {
				t.Error("壊れたファイルを勝手に書き換えない")
			}
		})
	}
}

func TestPrune(t *testing.T) {
	now := time.Now()
	s := New()
	s.MarkSent("discord", "old", now.Add(-SentRetention-time.Hour))
	s.MarkSent("discord", "new", now.Add(-time.Hour))
	s.MarkSent("line", "old", now.Add(-SentRetention-time.Hour))
	s.Prune(now)
	if s.WasSent("discord", "old") || !s.WasSent("discord", "new") {
		t.Error("古いものだけ消す")
	}
	if _, ok := s.Sent["line"]; ok {
		t.Error("空になった送り先は消す")
	}
}

func TestConcurrentUpdates(t *testing.T) {
	st, _ := Open(filepath.Join(t.TempDir(), "state.json"))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			st.Update(func(s *State) error {
				s.KnownItems[string(rune('a'+i))] = true
				return nil
			})
		}(i)
	}
	wg.Wait()
	st.View(func(s *State) {
		if len(s.KnownItems) != 20 {
			t.Errorf("同時に更新しても失われない: %d", len(s.KnownItems))
		}
	})
}
