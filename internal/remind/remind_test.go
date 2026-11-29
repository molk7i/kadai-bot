package remind

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/store"
)

func open(t *testing.T) *store.Store {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

var t0 = time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)

func rem(user, content string, at time.Time) store.Reminder {
	return store.Reminder{Source: "discord", UserID: user, ChannelID: "c", Content: content, At: at}
}

func TestAddListChangeDelete(t *testing.T) {
	st := open(t)
	a, _ := Add(st, rem("u1", "B", t0.Add(2*time.Hour)))
	b, _ := Add(st, rem("u1", "A", t0.Add(time.Hour)))
	Add(st, rem("u2", "他人", t0.Add(time.Hour)))
	if a.ID != 1 || b.ID != 2 {
		t.Errorf("番号: %d %d", a.ID, b.ID)
	}
	l := List(st, "discord", "u1")
	if len(l) != 2 || l[0].Content != "A" {
		t.Errorf("自分の予約だけ時刻順: %+v", l)
	}
	if _, err := Change(st, "discord", "u2", 1, t0); !errors.Is(err, ErrNotFound) {
		t.Error("他人の予約は変更できない")
	}
	if c, err := Change(st, "discord", "u1", 1, t0.Add(30*time.Minute)); err != nil || !c.At.Equal(t0.Add(30*time.Minute)) {
		t.Errorf("変更: %+v %v", c, err)
	}
	if _, err := Delete(st, "discord", "u1", 99); !errors.Is(err, ErrNotFound) {
		t.Error("無い番号")
	}
	if d, err := Delete(st, "discord", "u1", 2); err != nil || d.Content != "A" {
		t.Errorf("削除: %+v %v", d, err)
	}
	if len(List(st, "discord", "u1")) != 1 {
		t.Error("1 件残る")
	}
}

func TestLimits(t *testing.T) {
	st := open(t)
	if _, err := Add(st, rem("u", strings.Repeat("あ", MaxContent+1), t0)); err == nil {
		t.Error("長すぎる内容")
	}
	for i := 0; i < MaxPerUser; i++ {
		Add(st, rem("u", "x", t0))
	}
	if _, err := Add(st, rem("u", "x", t0)); !errors.Is(err, ErrTooMany) {
		t.Errorf("上限: %v", err)
	}
}

func TestFire(t *testing.T) {
	st := open(t)
	now := t0
	var posted []string
	fail := false
	d := &Dispatcher{Store: st, Location: time.UTC, Now: func() time.Time { return now },
		Post: func(_ context.Context, r store.Reminder, text string) (string, error) {
			if fail {
				return "", errors.New("Discord が落ちている")
			}
			posted = append(posted, text)
			return "msg-" + r.Content, nil
		}}
	Add(st, rem("u", "今", t0))
	Add(st, rem("u", "遅れ", t0.Add(-10*time.Minute)))
	Add(st, rem("u", "未来", t0.Add(time.Hour)))

	d.Fire(context.Background())
	if len(posted) != 2 || !strings.HasPrefix(posted[0], "⏰ リマインド: 遅れ") || !strings.Contains(posted[0], "遅れて通知しています") {
		t.Fatalf("posted = %q", posted)
	}
	if strings.Contains(posted[1], "遅れて") {
		t.Error("時刻どおりなら遅れの注記なし")
	}
	if len(List(st, "discord", "u")) != 1 {
		t.Error("送った予約は消える")
	}
	if f, ok := Fired(st, "msg-今"); !ok || f.Content != "今" {
		t.Error("スヌーズ用に残す")
	}

	// 送れなければ残して次の分に再送
	now = t0.Add(time.Hour)
	fail = true
	d.Fire(context.Background())
	if len(List(st, "discord", "u")) != 1 {
		t.Error("送れなければ残す")
	}
	// 1 日送れなければ諦める
	now = t0.Add(26 * time.Hour)
	d.Fire(context.Background())
	if len(List(st, "discord", "u")) != 0 {
		t.Error("1 日たったら諦める")
	}
	// スヌーズ用の記録は 3 日で消える
	if _, ok := Fired(st, "msg-今"); !ok {
		t.Error("まだ残っている")
	}
	now = t0.Add(FiredKeep + 2*time.Hour)
	fail = false
	Add(st, rem("u", "掃除のきっかけ", now))
	d.Fire(context.Background())
	if _, ok := Fired(st, "msg-今"); ok {
		t.Error("3 日たったら消す")
	}
}
