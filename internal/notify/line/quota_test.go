package line

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

func TestClientQuota(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v2/bot/message/quota":
			io.WriteString(w, `{"type":"limited","value":200}`)
		case "/v2/bot/message/quota/consumption":
			io.WriteString(w, `{"totalUsage":87}`)
		}
	}))
	defer srv.Close()
	c := NewClient(testToken)
	c.BaseURL = srv.URL
	q, err := c.Quota(context.Background())
	if err != nil || q.Limit != 200 || q.Usage != 87 {
		t.Errorf("q=%+v err=%v", q, err)
	}
	c.Token = "wrong"
	if _, err := c.Quota(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("認証エラー: %v", err)
	}
}

func TestClientQuotaUnlimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/bot/message/quota" {
			io.WriteString(w, `{"type":"none"}`)
			return
		}
		io.WriteString(w, `{"totalUsage":3}`)
	}))
	defer srv.Close()
	c := NewClient(testToken)
	c.BaseURL = srv.URL
	if q, _ := c.Quota(context.Background()); q.Limit != -1 {
		t.Errorf("上限なしは -1: %+v", q)
	}
}

type fakeQuota struct {
	info QuotaInfo
	err  error
}

func (f *fakeQuota) Quota(context.Context) (QuotaInfo, error) { return f.info, f.err }

type budgetEnv struct {
	b   *Budget
	q   *fakeQuota
	now *time.Time
}

func newBudget(t *testing.T) budgetEnv {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	q := &fakeQuota{info: QuotaInfo{Limit: 200}}
	return budgetEnv{
		b: &Budget{Store: st, Client: q, Threshold: 30, Essential: []string{"deadline_1h", "token_expired"},
			Location: time.UTC, Now: func() time.Time { return now }},
		q: q, now: &now,
	}
}

type allKinds struct{}

func (allKinds) Has(string) bool { return true }

func TestBudgetModes(t *testing.T) {
	e := newBudget(t)
	f := e.b.Filter(allKinds{})
	if e.b.Mode() != ModeNormal || !f.Has("digest_morning") {
		t.Fatal("最初は通常")
	}
	if _, ok := e.b.Notice(); ok {
		t.Error("通常のままなら知らせない")
	}

	// LINE 側の使用数 175 → 残り 25 → 節約
	e.q.info.Usage = 175
	e.b.Refresh(context.Background())
	if e.b.Mode() != ModeSaving || f.Has("digest_morning") || !f.Has("deadline_1h") || !f.Has("token_expired") {
		t.Errorf("節約モード: %s", e.b.Mode())
	}
	n, ok := e.b.Notice()
	if !ok || n.OnlyTo != notify.Discord || !strings.Contains(n.Title, "節約モード") || !strings.Contains(strings.Join(n.Lines, ""), "25 通") {
		t.Errorf("節約の通知: %+v", n)
	}
	if _, ok := e.b.Notice(); ok {
		t.Error("同じモードは 1 回だけ知らせる")
	}

	// アプリの記録のほうが多ければそちらを使う
	for i := 0; i < 200; i++ {
		e.b.RecordPush(*e.now)
	}
	if e.b.Mode() != ModeStopped || f.Has("deadline_1h") {
		t.Errorf("使い切ったら停止: %s", e.b.Mode())
	}
	n, _ = e.b.Notice()
	if !strings.Contains(n.Title, "上限に達しました") || n.Level != notify.High {
		t.Errorf("停止の通知: %+v", n)
	}

	// 月が替わったら通常に戻り、再開を知らせる
	*e.now = time.Date(2026, 12, 1, 0, 5, 0, 0, time.UTC)
	if e.b.Mode() != ModeNormal || !f.Has("digest_morning") {
		t.Errorf("翌月は通常: %s", e.b.Mode())
	}
	n, ok = e.b.Notice()
	if !ok || !strings.Contains(n.Title, "再開") || n.Key != "quota:normal:2026-12" {
		t.Errorf("再開の通知: %+v %v", n, ok)
	}
}

func TestBudgetFilterRespectsBase(t *testing.T) {
	e := newBudget(t)
	f := e.b.Filter(kindsOnly{"deadline_1h": true})
	if f.Has("digest_morning") || !f.Has("deadline_1h") {
		t.Error("LINE_EVENTS に無いものは送らない")
	}
}

type kindsOnly map[string]bool

func (k kindsOnly) Has(kind string) bool { return k[kind] }

func TestBudgetUnknownOrUnlimited(t *testing.T) {
	e := newBudget(t)
	e.q.info = QuotaInfo{Limit: -1, Usage: 10000}
	e.b.Refresh(context.Background())
	if e.b.Mode() != ModeNormal {
		t.Error("上限なしは通常")
	}
	e.q.err = errors.New("LINE が落ちている")
	if err := e.b.Refresh(context.Background()); err == nil || e.b.Mode() != ModeNormal {
		t.Error("確認できなくてもモードは変えない")
	}
}

func TestSenderQuotaErrorStops(t *testing.T) {
	le := newEnv(t)
	be := newBudget(t)
	be.b.Store = le.s.Store
	le.s.OnQuota = be.b.MarkExhausted
	le.s.OnPush = be.b.RecordPush
	le.f.respond(429, `{"message":"You have reached your monthly limit."}`)
	le.s.Send(context.Background(), []notify.Notification{note("a", 0)})
	if be.b.Mode() != ModeStopped {
		t.Errorf("上限の 429 で停止: %s", be.b.Mode())
	}
}

func TestSenderCountsPushes(t *testing.T) {
	le := newEnv(t)
	be := newBudget(t)
	be.b.Store = le.s.Store
	le.s.OnPush = be.b.RecordPush
	le.s.Send(context.Background(), []notify.Notification{note("a", 0), note("b", 0)})
	var u store.LineUsage
	le.s.Store.View(func(s *store.State) { u = s.LineUsage })
	if u.Count != 1 {
		t.Errorf("まとめて送ったら 1 通: %d", u.Count)
	}
}
