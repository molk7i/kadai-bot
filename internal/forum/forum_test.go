package forum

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

type fakeSource struct {
	forums []hope.Forum
	disc   map[int][]hope.Discussion
	fail   map[int]bool
}

func (f *fakeSource) Forums(context.Context, []int) ([]hope.Forum, error) { return f.forums, nil }
func (f *fakeSource) Discussions(_ context.Context, id, _ int) ([]hope.Discussion, error) {
	if f.fail[id] {
		return nil, errors.New("取得失敗")
	}
	return f.disc[id], nil
}
func (f *fakeSource) SiteURL() string { return "https://hope" }

type env struct {
	s   *Scanner
	src *fakeSource
	now *time.Time
}

func newEnv(t *testing.T) env {
	st, _ := store.Open(filepath.Join(t.TempDir(), "state.json"))
	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	src := &fakeSource{
		forums: []hope.Forum{{ID: 1, CourseID: 10, Type: "news"}, {ID: 2, CourseID: 10, Type: "general"}},
		disc:   map[int][]hope.Discussion{1: {{ID: 100, Subject: "前からある", Created: now.Add(-48 * time.Hour)}}},
		fail:   map[int]bool{},
	}
	return env{s: &Scanner{Source: src, Store: st, Interval: 3 * time.Hour, Location: time.UTC, Now: func() time.Time { return now }}, src: src, now: &now}
}

var courses = map[int]string{10: "情報システム論"}

func TestFirstScanSilentThenNew(t *testing.T) {
	e := newEnv(t)
	if !e.s.Due(*e.now) {
		t.Fatal("初回は Due")
	}
	ns, err := e.s.Scan(context.Background(), courses)
	if err != nil || len(ns) != 0 {
		t.Fatalf("初めて見るフォーラムは記録だけ: %+v %v", ns, err)
	}
	if e.s.Due(e.now.Add(time.Hour)) || !e.s.Due(e.now.Add(3*time.Hour)) {
		t.Error("3 時間ごと")
	}
	*e.now = e.now.Add(3 * time.Hour)
	e.src.disc[1] = append([]hope.Discussion{{ID: 101, Subject: "休講のお知らせ", Message: "<p>12/3 は休講です</p>", Author: "未来 先生", Created: e.now.Add(-time.Hour)}}, e.src.disc[1]...)
	e.src.disc[2] = []hope.Discussion{{ID: 200, Subject: "質問", Created: e.now.Add(-time.Hour)}}
	ns, _ = e.s.Scan(context.Background(), courses)
	if len(ns) != 1 {
		t.Fatalf("お知らせ（news）の新着だけ: %+v", ns)
	}
	n := ns[0]
	if n.Kind != KindPost || n.Title != "📢 お知らせ：休講のお知らせ" || n.Note != "12/3 は休講です" || n.URL != "https://hope/mod/forum/discuss.php?d=101" || n.Lines[0] != "情報システム論" {
		t.Errorf("通知 = %+v", n)
	}
	if ns, _ := e.s.Scan(context.Background(), courses); len(ns) != 0 {
		t.Error("同じ投稿は 2 度通知しない")
	}
	var posts []store.ForumPost
	e.s.Store.View(func(s *store.State) { posts = s.ForumPosts })
	if len(posts) != 1 || posts[0].Subject != "休講のお知らせ" {
		t.Errorf("まとめ用に残す: %+v", posts)
	}
}

func TestOldPostsAndErrors(t *testing.T) {
	e := newEnv(t)
	e.s.Scan(context.Background(), courses)
	e.src.disc[1] = []hope.Discussion{{ID: 102, Subject: "古い", Created: e.now.Add(-8 * 24 * time.Hour)}}
	if ns, _ := e.s.Scan(context.Background(), courses); len(ns) != 0 {
		t.Error("7 日より古い投稿は通知しない")
	}
	e.src.fail[1] = true
	e.src.disc[1] = []hope.Discussion{{ID: 103, Subject: "新しい", Created: *e.now}}
	if _, err := e.s.Scan(context.Background(), courses); err != nil {
		t.Errorf("1 つのフォーラムの失敗で全体を止めない: %v", err)
	}
	e.src.fail[1] = false
	if ns, _ := e.s.Scan(context.Background(), courses); len(ns) != 1 {
		t.Error("失敗したフォーラムは次回調べる")
	}
}

func TestDisabled(t *testing.T) {
	var s *Scanner
	if s.Due(time.Now()) {
		t.Error("nil は調べない")
	}
	if (&Scanner{}).Due(time.Now()) {
		t.Error("Interval 0 は調べない")
	}
}

func TestDigest(t *testing.T) {
	night := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	posts := []store.ForumPost{
		{ID: 1, Course: "A", Subject: "昨日の夜より前", Created: night.Add(-25 * time.Hour)},
		{ID: 2, Course: "B", Subject: "休講", Created: night.Add(-5 * time.Hour)},
		{ID: 3, Course: "C", Subject: "締切延長", Created: night.Add(-time.Hour)},
		{ID: 4, Course: "D", Subject: "夜の一覧のあと", Created: night.Add(time.Minute)},
	}
	n, ok := Digest(posts, night)
	if !ok || n.Title != "📢 今日のお知らせ 2 件" || n.Lines[0] != "・B：休講" || n.Lines[1] != "・C：締切延長" {
		t.Fatalf("n = %+v", n)
	}
	if n.NotTo != notify.Discord || n.Kind != KindDigest || !strings.HasPrefix(n.Key, "forum_digest:2026-12-01") {
		t.Errorf("Discord には送らない: %+v", n)
	}
	if _, ok := Digest(nil, night); ok {
		t.Error("0 件なら作らない")
	}
}
