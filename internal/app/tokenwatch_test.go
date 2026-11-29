package app

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
	"github.com/molk7i/kadai-bot/internal/token"
)

func newWatch(t *testing.T) (*TokenWatch, time.Time) {
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "state.json"))
	obtained := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	tf := token.File{Path: filepath.Join(dir, "secrets", "hope_token")}
	tf.WriteMeta(token.Meta{ObtainedAt: obtained, UserName: "未来 太郎"})
	return &TokenWatch{File: tf, Store: st, Location: time.UTC,
		LaunchURL: func() (string, error) { return "https://hope/launch?passport=x", nil }}, obtained
}

func TestTokenAgeNoticeWhileLifetimeUnknown(t *testing.T) {
	w, obtained := newWatch(t)
	if ns := w.Check(obtained.Add(29 * 24 * time.Hour)); len(ns) != 0 {
		t.Errorf("30 日までは何もしない: %+v", ns)
	}
	ns := w.Check(obtained.Add(31 * 24 * time.Hour))
	if len(ns) != 1 || ns[0].OnlyTo != notify.Discord || !strings.Contains(ns[0].Title, "31 日") {
		t.Fatalf("30 日ごとに Discord へ: %+v", ns)
	}
	if ns := w.Check(obtained.Add(32 * 24 * time.Hour)); len(ns) != 0 {
		t.Error("同じ 30 日の区切りでは 1 回だけ")
	}
	if ns := w.Check(obtained.Add(61 * 24 * time.Hour)); len(ns) != 1 || ns[0].Key == "" {
		t.Error("60 日でもう一度")
	}
}

func TestTokenExpiringNotice(t *testing.T) {
	w, obtained := newWatch(t)
	w.Store.Update(func(s *store.State) error { s.HopeToken.LifetimeDays = 90; return nil })
	end := obtained.Add(90 * 24 * time.Hour)
	if ns := w.Check(end.Add(-8 * 24 * time.Hour)); len(ns) != 0 {
		t.Errorf("8 日前はまだ: %+v", ns)
	}
	ns := w.Check(end.Add(-7 * 24 * time.Hour))
	if len(ns) != 1 || ns[0].Kind != "token_expiring" || ns[0].OnlyTo != "" {
		t.Fatalf("7 日前に予告（LINE にも）: %+v", ns)
	}
	body := strings.Join(ns[0].Lines, "\n")
	if !strings.Contains(body, "90 日で切れました") || !strings.Contains(body, "https://hope/launch?passport=x") {
		t.Errorf("lines = %q", ns[0].Lines)
	}
	if ns := w.Check(end.Add(-6 * 24 * time.Hour)); len(ns) != 0 {
		t.Error("予告は 1 回だけ")
	}
}

func TestTokenWatchQuietWhenExpiredOrUnknown(t *testing.T) {
	w, obtained := newWatch(t)
	w.Store.Update(func(s *store.State) error { s.TokenAlerted = true; return nil })
	if ns := w.Check(obtained.Add(100 * 24 * time.Hour)); len(ns) != 0 {
		t.Error("切れているあいだは予告しない（切れた通知が出ている）")
	}
	empty := &TokenWatch{File: token.File{Path: filepath.Join(t.TempDir(), "none")}, Store: w.Store, Location: time.UTC}
	if ns := empty.Check(time.Now()); len(ns) != 0 {
		t.Error("取得日時が分からなければ何もしない")
	}
}

func TestPrintTokenStatus(t *testing.T) {
	w, obtained := newWatch(t)
	w.Store.Update(func(s *store.State) error {
		s.HopeToken = store.TokenState{LastValidAt: obtained.Add(time.Hour), ExpiredAt: obtained.Add(-time.Hour), LifetimeDays: 90}
		return nil
	})
	st, _ := w.Status()
	var out bytes.Buffer
	PrintTokenStatus(st, w.File.Path, time.UTC, obtained.Add(10*24*time.Hour), &out)
	for _, want := range []string{"状態        : 有効", "未来 太郎", "（10 日前）", "寿命（実績）: 90.0 日", "切れる見込み: 11/30(月) 10:00"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q が無い:\n%s", want, out.String())
		}
	}
	out.Reset()
	PrintTokenStatus(TokenStatus{}, "/data/secrets/hope_token", time.UTC, time.Now(), &out)
	if !strings.Contains(out.String(), "まだ取得していません") {
		t.Errorf("未取得: %s", out.String())
	}
}
