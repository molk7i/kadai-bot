package judge

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

type fakeChecker struct {
	submitted map[int]bool
	err       error
	calls     []int
}

func (f *fakeChecker) Submitted(_ context.Context, id int) (bool, error) {
	f.calls = append(f.calls, id)
	return f.submitted[id], f.err
}

type recSender struct{ got []notify.Notification }

func (r *recSender) Name() string { return notify.Discord }
func (r *recSender) Send(_ context.Context, ns []notify.Notification) ([]string, error) {
	var keys []string
	for _, n := range ns {
		r.got = append(r.got, n)
		keys = append(keys, n.Key)
	}
	return keys, nil
}

type all struct{}

func (all) Has(string) bool { return true }

type env struct {
	j       *Judge
	checker *fakeChecker
	sender  *recSender
	now     *time.Time
}

func newEnv(t *testing.T, list []hope.Assignment) env {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.Update(func(s *store.State) error { s.HopeCache.Assignments = list; return nil })
	now := time.Date(2026, 11, 28, 22, 59, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	snd := &recSender{}
	ch := &fakeChecker{submitted: map[int]bool{}}
	return env{
		j: &Judge{
			Store:      st,
			Router:     &notify.Router{Routes: []notify.Route{{Sender: snd, Events: all{}}}, Store: st, Now: nowFn},
			Checker:    ch,
			Thresholds: []time.Duration{24 * time.Hour, time.Hour},
			Location:   time.UTC,
			Now:        nowFn,
		},
		checker: ch, sender: snd, now: &now,
	}
}

func a(id int, due time.Time) hope.Assignment {
	return hope.Assignment{EventID: id, InstanceID: id * 10, Name: "課題", Due: due}
}

func TestSendsAndChecksOnlyOnce(t *testing.T) {
	e := newEnv(t, nil)
	e.j.Store.Update(func(s *store.State) error {
		s.HopeCache.Assignments = []hope.Assignment{a(1, e.now.Add(30*time.Minute)), a(2, e.now.Add(48*time.Hour))}
		return nil
	})
	if _, err := e.j.Tick(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(e.sender.got) != 1 || e.sender.got[0].Kind != "deadline_1h" {
		t.Fatalf("1 時間前だけ送る: %+v", e.sender.got)
	}
	if len(e.checker.calls) != 1 || e.checker.calls[0] != 10 {
		t.Errorf("送る直前に assignid=10 を確認: %v", e.checker.calls)
	}
	// 次の分：送信済みなので HOPE に確認しにいかない
	*e.now = e.now.Add(time.Minute)
	e.j.Tick(context.Background(), nil)
	if len(e.checker.calls) != 1 || len(e.sender.got) != 1 {
		t.Errorf("2 回目は確認も送信もしない: calls=%v sent=%d", e.checker.calls, len(e.sender.got))
	}
}

func TestSubmittedIsSkippedAndRemoved(t *testing.T) {
	e := newEnv(t, nil)
	e.j.Store.Update(func(s *store.State) error {
		s.HopeCache.Assignments = []hope.Assignment{a(1, e.now.Add(30*time.Minute)), a(2, e.now.Add(48*time.Hour))}
		return nil
	})
	e.checker.submitted[10] = true
	e.j.Tick(context.Background(), nil)
	if len(e.sender.got) != 0 {
		t.Errorf("提出済みには送らない: %+v", e.sender.got)
	}
	var left []hope.Assignment
	e.j.Store.View(func(s *store.State) { left = s.HopeCache.Assignments })
	if len(left) != 1 || left[0].EventID != 2 {
		t.Errorf("提出済みはキャッシュから消す: %+v", left)
	}
	*e.now = e.now.Add(time.Minute)
	e.j.Tick(context.Background(), nil)
	if len(e.checker.calls) != 1 {
		t.Errorf("消したので次の分は確認しない: %v", e.checker.calls)
	}
}

func TestCheckErrorStillSends(t *testing.T) {
	e := newEnv(t, nil)
	e.j.Store.Update(func(s *store.State) error {
		s.HopeCache.Assignments = []hope.Assignment{a(1, e.now.Add(30*time.Minute))}
		return nil
	})
	e.checker.err = errors.New("HOPE が落ちている")
	if _, err := e.j.Tick(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(e.sender.got) != 1 {
		t.Error("確認できなくても送る")
	}
}

func TestExtraNotificationsAreSent(t *testing.T) {
	e := newEnv(t, nil)
	extra := notify.Notification{Kind: "token_expired", Key: "token:2026-11-28", Title: "トークン切れ"}
	e.j.Tick(context.Background(), []notify.Notification{extra})
	if len(e.sender.got) != 1 || e.sender.got[0].Key != "token:2026-11-28" {
		t.Errorf("取得ループの通知も一緒に送る: %+v", e.sender.got)
	}
	if len(e.checker.calls) != 0 {
		t.Error("締切前通知以外は提出確認しない")
	}
}

func TestNothingToDo(t *testing.T) {
	e := newEnv(t, nil)
	res, err := e.j.Tick(context.Background(), nil)
	if err != nil || res != nil || len(e.checker.calls) != 0 {
		t.Errorf("res=%v err=%v", res, err)
	}
}

func TestDigestRefreshesOnceAndSends(t *testing.T) {
	e := newEnv(t, nil)
	e.j.MorningAt, e.j.NightAt = "07:00", "20:00"
	*e.now = time.Date(2026, 11, 28, 7, 0, 30, 0, time.UTC)
	refreshed := 0
	e.j.Refresh = func(context.Context) error {
		refreshed++
		return e.j.Store.Update(func(s *store.State) error {
			s.HopeCache.Assignments = []hope.Assignment{a(1, time.Date(2026, 11, 28, 23, 59, 0, 0, time.UTC))}
			return nil
		})
	}
	digests := func() []notify.Notification {
		var out []notify.Notification
		for _, n := range e.sender.got {
			if n.Kind == "digest_morning" {
				out = append(out, n)
			}
		}
		return out
	}
	e.j.Tick(context.Background(), nil)
	if d := digests(); refreshed != 1 || len(d) != 1 {
		t.Fatalf("refreshed=%d digests=%+v", refreshed, d)
	}
	if l := digests()[0].Lines; len(l) != 1 || l[0] != "・23:59 課題［］" {
		t.Errorf("取り直した課題で一覧を作る: %q", l)
	}
	// 次の分：一覧は送信済みなので取り直さない（同じ課題の 24 時間前通知は別に届く）
	*e.now = e.now.Add(time.Minute)
	e.j.Tick(context.Background(), nil)
	if refreshed != 1 || len(digests()) != 1 {
		t.Errorf("2 回目は取り直しも一覧の送信もしない: refreshed=%d digests=%d", refreshed, len(digests()))
	}
}

func TestDigestRefreshErrorStillSends(t *testing.T) {
	e := newEnv(t, nil)
	e.j.NightAt = "20:00"
	*e.now = time.Date(2026, 11, 28, 21, 0, 0, 0, time.UTC)
	e.j.Refresh = func(context.Context) error { return errors.New("HOPE が落ちている") }
	e.j.Tick(context.Background(), nil)
	if len(e.sender.got) != 1 || e.sender.got[0].Kind != "digest_night" {
		t.Errorf("取り直せなくても保存済みの課題で送る: %+v", e.sender.got)
	}
}

func TestDigestOffAndOutsideWindow(t *testing.T) {
	e := newEnv(t, nil)
	e.j.MorningAt = ""                                       // off
	e.j.NightAt = "20:00"                                    //
	*e.now = time.Date(2026, 11, 28, 23, 30, 0, 0, time.UTC) // 20:00 + 3h を過ぎた
	e.j.Refresh = func(context.Context) error { t.Error("呼ばない"); return nil }
	e.j.Tick(context.Background(), nil)
	if len(e.sender.got) != 0 {
		t.Errorf("送らない: %+v", e.sender.got)
	}
}

func TestInferredDeadlinesAreNotified(t *testing.T) {
	e := newEnv(t, nil)
	e.j.Store.Update(func(s *store.State) error {
		s.Inferred["assign:5"] = &store.Inferred{No: 1, AssignID: 5, Name: "推定の課題", Due: e.now.Add(30 * time.Minute)}
		s.Inferred["assign:6"] = &store.Inferred{No: 2, AssignID: 6, Name: "取り消した", Due: e.now.Add(30 * time.Minute), Removed: true}
		return nil
	})
	e.j.Tick(context.Background(), nil)
	if len(e.sender.got) != 1 || !strings.Contains(e.sender.got[0].Lines[0], "推定の課題（説明文から推定）") {
		t.Fatalf("推定締切でも 1 時間前を送る: %+v", e.sender.got)
	}
	if len(e.checker.calls) != 1 || e.checker.calls[0] != 5 {
		t.Errorf("assignid=5 で提出確認: %v", e.checker.calls)
	}
}

func TestSubmittedInferredIsStopped(t *testing.T) {
	e := newEnv(t, nil)
	e.j.Store.Update(func(s *store.State) error {
		s.Inferred["assign:5"] = &store.Inferred{No: 1, AssignID: 5, Name: "推定", Due: e.now.Add(30 * time.Minute)}
		return nil
	})
	e.checker.submitted[5] = true
	e.j.Tick(context.Background(), nil)
	var removed bool
	e.j.Store.View(func(s *store.State) { removed = s.Inferred["assign:5"].Removed })
	if len(e.sender.got) != 0 || !removed {
		t.Errorf("提出済みなら送らず、推定を止める: sent=%d removed=%v", len(e.sender.got), removed)
	}
}

func TestWeeklyAndNightGoTogether(t *testing.T) {
	e := newEnv(t, nil)
	e.j.NightAt, e.j.WeeklyDay, e.j.WeeklyAt = "20:00", time.Friday, "20:00"
	*e.now = time.Date(2026, 12, 4, 20, 0, 30, 0, time.UTC) // 金曜
	e.j.Tick(context.Background(), nil)
	kinds := map[string]bool{}
	for _, n := range e.sender.got {
		kinds[n.Kind] = true
	}
	if !kinds["digest_night"] || !kinds["digest_weekly"] || len(e.sender.got) != 2 {
		t.Errorf("金曜は夜の一覧と週のまとめを同じ回に送る（LINE では 1 通にまとまる）: %v", kinds)
	}
}

func TestNightDigestIncludesForumDigest(t *testing.T) {
	e := newEnv(t, nil)
	e.j.NightAt = "20:00"
	*e.now = time.Date(2026, 12, 1, 20, 0, 30, 0, time.UTC)
	e.j.Store.Update(func(s *store.State) error {
		s.ForumPosts = []store.ForumPost{{ID: 1, Course: "A", Subject: "休講", Created: e.now.Add(-2 * time.Hour)}}
		return nil
	})
	e.j.Tick(context.Background(), nil)
	// テストの送り先は discord なので、NotTo=discord のまとめは届かず、夜の一覧だけ
	if len(e.sender.got) != 1 || e.sender.got[0].Kind != "digest_night" {
		t.Errorf("got %+v", e.sender.got)
	}
}
