package fetch

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/store"
	"github.com/molk7i/kadai-bot/internal/token"
)

type fakeSource struct {
	list     []hope.Assignment
	err      error
	from, to time.Time
	modules  []string
}

func (f *fakeSource) Assignments(_ context.Context, from, to time.Time, modules []string) ([]hope.Assignment, error) {
	f.from, f.to, f.modules = from, to, modules
	return f.list, f.err
}

type env struct {
	f   *Fetcher
	src *fakeSource
	now *time.Time
}

func newEnv(t *testing.T) env {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	src := &fakeSource{}
	return env{
		f: &Fetcher{Source: src, Store: st, TokenFile: token.File{Path: filepath.Join(dir, "secrets", "hope_token")},
			Modules: []string{"assign"}, Now: func() time.Time { return now }},
		src: src, now: &now,
	}
}

func (e env) state() (s store.State) {
	e.f.Store.View(func(st *store.State) { s = *st })
	return
}

func TestFetchUpdatesCache(t *testing.T) {
	e := newEnv(t)
	e.src.list = []hope.Assignment{{EventID: 1, Name: "課題A"}, {EventID: 2, Name: "課題B"}}
	res, err := e.f.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Assignments != 2 || res.Token != TokenNoChange {
		t.Errorf("res = %+v", res)
	}
	if !e.src.from.Equal(*e.now) || e.src.to.Sub(e.src.from) != Horizon || e.src.modules[0] != "assign" {
		t.Errorf("取得範囲: %s〜%s %v", e.src.from, e.src.to, e.src.modules)
	}
	s := e.state()
	if len(s.HopeCache.Assignments) != 2 || !s.HopeCache.FetchedAt.Equal(*e.now) || !s.HopeToken.LastValidAt.Equal(*e.now) {
		t.Errorf("state = %+v", s)
	}
}

func TestTokenExpiredOnceThenRecovered(t *testing.T) {
	e := newEnv(t)
	e.f.TokenFile.WriteMeta(token.Meta{ObtainedAt: e.now.Add(-45 * 24 * time.Hour)})

	// 1 回目：有効
	e.src.list = []hope.Assignment{{EventID: 1}}
	e.f.Fetch(context.Background())

	// 2 回目：失効 → TokenExpired、キャッシュは前回のまま
	*e.now = e.now.Add(20 * time.Minute)
	e.src.list, e.src.err = nil, fmt.Errorf("x: %w", hope.ErrInvalidToken)
	res, err := e.f.Fetch(context.Background())
	if !errors.Is(err, hope.ErrInvalidToken) || res.Token != TokenExpired {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	s := e.state()
	if !s.TokenAlerted || !s.HopeToken.ExpiredAt.Equal(*e.now) || len(s.HopeCache.Assignments) != 1 {
		t.Errorf("state = %+v", s)
	}
	if math.Abs(s.HopeToken.LifetimeDays-45.0139) > 0.01 {
		t.Errorf("寿命 = %v 日", s.HopeToken.LifetimeDays)
	}

	// 3 回目：まだ無効 → 二度目の TokenExpired は出ない
	*e.now = e.now.Add(20 * time.Minute)
	res, _ = e.f.Fetch(context.Background())
	if res.Token != TokenNoChange {
		t.Errorf("失効の通知は 1 回だけ: %v", res.Token)
	}
	if !e.state().HopeToken.ExpiredAt.Equal(e.now.Add(-20 * time.Minute)) {
		t.Error("失効日時は最初に検知した日時のまま")
	}

	// 4 回目：取り直して有効 → TokenRecovered
	*e.now = e.now.Add(time.Hour)
	e.src.list, e.src.err = []hope.Assignment{{EventID: 9}}, nil
	res, err = e.f.Fetch(context.Background())
	if err != nil || res.Token != TokenRecovered {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	s = e.state()
	if s.TokenAlerted || s.HopeCache.Assignments[0].EventID != 9 {
		t.Errorf("state = %+v", s)
	}
}

func TestNoTokenCountsAsExpired(t *testing.T) {
	e := newEnv(t)
	e.src.err = hope.ErrNoToken
	res, _ := e.f.Fetch(context.Background())
	if res.Token != TokenExpired {
		t.Errorf("トークン未設定も知らせる: %v", res.Token)
	}
	if e.state().HopeToken.LifetimeDays != 0 {
		t.Error("取得日時が分からなければ寿命は記録しない")
	}
}

func TestNetworkErrorChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.src.list = []hope.Assignment{{EventID: 1}}
	e.f.Fetch(context.Background())
	before := e.state()

	*e.now = e.now.Add(20 * time.Minute)
	e.src.list, e.src.err = nil, errors.New("connection refused")
	res, err := e.f.Fetch(context.Background())
	if err == nil || res.Token != TokenNoChange {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	after := e.state()
	if after.TokenAlerted || !after.HopeCache.FetchedAt.Equal(before.HopeCache.FetchedAt) || len(after.HopeCache.Assignments) != 1 {
		t.Error("通信エラーでは状態を変えない")
	}
}
