package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/config"
	"github.com/molk7i/kadai-bot/internal/fetch"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/judge"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
	"github.com/molk7i/kadai-bot/internal/token"
)

type fakeHOPE struct {
	list    []hope.Assignment
	err     error
	fetches int
}

func (f *fakeHOPE) Assignments(context.Context, time.Time, time.Time, []string) ([]hope.Assignment, error) {
	f.fetches++
	return f.list, f.err
}
func (f *fakeHOPE) Submitted(context.Context, int) (bool, error) { return false, nil }

type recSender struct {
	got  []notify.Notification
	fail bool
}

func (r *recSender) Name() string { return notify.Discord }
func (r *recSender) Send(_ context.Context, ns []notify.Notification) ([]string, error) {
	if r.fail {
		return nil, errors.New("Discord が落ちている")
	}
	var keys []string
	for _, n := range ns {
		r.got = append(r.got, n)
		keys = append(keys, n.Key)
	}
	return keys, nil
}

func (r *recSender) titles() []string {
	var t []string
	for _, n := range r.got {
		t = append(t, n.Title)
	}
	return t
}

type allEvents struct{}

func (allEvents) Has(string) bool { return true }

type runEnv struct {
	r      *Runner
	hope   *fakeHOPE
	sender *recSender
	now    *time.Time
}

func newRunEnv(t *testing.T) runEnv {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	h := &fakeHOPE{}
	snd := &recSender{}
	router := &notify.Router{Routes: []notify.Route{{Sender: snd, Events: allEvents{}}}, Store: st, Now: nowFn}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := &Runner{
		Fetcher: &fetch.Fetcher{Source: h, Store: st, TokenFile: token.File{Path: filepath.Join(dir, "tok")}, Modules: []string{"assign"}, Now: nowFn},
		Judge: &judge.Judge{Store: st, Router: router, Checker: h, Thresholds: []time.Duration{24 * time.Hour, time.Hour},
			Location: time.UTC, Now: nowFn, Log: log},
		Router: router, Store: st, FetchInterval: 20 * time.Minute, Now: nowFn, Log: log,
	}
	r.Setup()
	return runEnv{r: r, hope: h, sender: snd, now: &now}
}

func (e runEnv) advance(d time.Duration) { *e.now = e.now.Add(d) }

func TestFetchEveryIntervalJudgeEveryMinute(t *testing.T) {
	e := newRunEnv(t)
	e.hope.list = []hope.Assignment{{EventID: 1, InstanceID: 10, Name: "課題", Due: e.now.Add(61 * time.Minute)}}
	e.r.Cycle(context.Background())
	if e.hope.fetches != 1 || len(e.sender.got) != 1 || e.sender.got[0].Kind != "deadline_24h" {
		t.Fatalf("最初は取得して判定: fetches=%d got=%v", e.hope.fetches, e.sender.titles())
	}
	e.advance(time.Minute)
	e.r.Cycle(context.Background())
	if e.hope.fetches != 1 {
		t.Errorf("20 分たつまで取得しない: %d", e.hope.fetches)
	}
	if len(e.sender.got) != 2 || e.sender.got[1].Kind != "deadline_1h" {
		t.Errorf("キャッシュだけで 1 時間前を判定: %v", e.sender.titles())
	}
	e.advance(19 * time.Minute)
	e.r.Cycle(context.Background())
	if e.hope.fetches != 2 {
		t.Errorf("20 分たったら取得: %d", e.hope.fetches)
	}
}

func TestTokenExpiredNoticeOnceAndRetried(t *testing.T) {
	e := newRunEnv(t)
	e.hope.err = fmt.Errorf("x: %w", hope.ErrInvalidToken)
	e.sender.fail = true // 最初の送信は失敗
	e.r.Cycle(context.Background())
	if len(e.r.pending) != 1 {
		t.Fatalf("送れなかった通知は持っておく: %d", len(e.r.pending))
	}
	e.sender.fail = false
	e.advance(time.Minute)
	e.r.Cycle(context.Background())
	if len(e.sender.got) != 1 || !strings.Contains(e.sender.got[0].Title, "トークンが切れました") {
		t.Fatalf("次の分に再送: %v", e.sender.titles())
	}
	if len(e.r.pending) != 0 {
		t.Error("送れたら外す")
	}
	e.advance(20 * time.Minute)
	e.r.Cycle(context.Background())
	if len(e.sender.got) != 1 {
		t.Errorf("切れたままでも通知は 1 回だけ: %v", e.sender.titles())
	}
	// 取り直した
	e.hope.err = nil
	e.advance(20 * time.Minute)
	e.r.Cycle(context.Background())
	if len(e.sender.got) != 2 || !strings.Contains(e.sender.got[1].Title, "有効になりました") {
		t.Errorf("復旧の通知: %v", e.sender.titles())
	}
}

func TestNetworkErrorKeepsJudging(t *testing.T) {
	e := newRunEnv(t)
	e.hope.list = []hope.Assignment{{EventID: 1, InstanceID: 10, Due: e.now.Add(2 * time.Hour)}}
	e.r.Cycle(context.Background())
	e.hope.err = errors.New("HOPE が落ちている")
	e.advance(61 * time.Minute)
	e.r.Cycle(context.Background())
	if len(e.sender.got) != 2 || e.sender.got[1].Kind != "deadline_1h" {
		t.Errorf("取得できなくても保存済みの課題で通知: %v", e.sender.titles())
	}
}

func TestBuildDryRunDoesNotTouchState(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Load(func(k string) string {
		return map[string]string{"DATA_DIR": dir, "HOPE_TOKEN_FILE": filepath.Join(dir, "tok"), "MOODLE_URL": "https://127.0.0.1:1"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "state.json")
	st, _ := store.Open(statePath)
	st.Update(func(s *store.State) error {
		s.HopeCache.Assignments = []hope.Assignment{{EventID: 1, InstanceID: 10, Name: "レポート", Course: "情報", Due: time.Now().Add(30 * time.Minute)}}
		s.HopeCache.FetchedAt = time.Now()
		return nil
	})
	before, _ := os.ReadFile(statePath)

	var out bytes.Buffer
	r, cleanup, err := Build(cfg, true, &out, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	r.Cycle(context.Background()) // HOPE には繋がらないが、保存済みの課題で判定する

	if !strings.Contains(out.String(), "[discord へ送る予定] ⏰ 締切1時間前") || !strings.Contains(out.String(), "レポート") {
		t.Errorf("送る予定を表示: %s", out.String())
	}
	after, _ := os.ReadFile(statePath)
	if !bytes.Equal(before, after) {
		t.Error("-dry-run では本物の状態ファイルを変えない")
	}
}

func TestTokenNotices(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	e := TokenExpiredNotice(now, "")
	if e.Kind != config.KindTokenExpired || e.Level != notify.High || !strings.Contains(strings.Join(e.Lines, "\n"), "kadai-bot token") {
		t.Errorf("expired = %+v", e)
	}
	if u := TokenExpiredNotice(now, "https://hope/login"); !strings.Contains(strings.Join(u.Lines, "\n"), "https://hope/login") {
		t.Errorf("ログイン URL を付ける: %q", u.Lines)
	}
	r := TokenRecoveredNotice(now)
	if r.Kind != config.KindTokenExpired || r.Key == e.Key {
		t.Errorf("recovered = %+v", r)
	}
}
