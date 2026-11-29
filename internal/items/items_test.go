package items

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/store"
)

type fakeSource struct {
	courses   []hope.Course
	list      []hope.CourseAssignment
	submitted map[int]bool
	subErr    error
	gotIDs    []int
}

func (f *fakeSource) SiteInfo(context.Context) (*hope.SiteInfo, error) {
	return &hope.SiteInfo{UserID: 42}, nil
}
func (f *fakeSource) Courses(_ context.Context, uid int) ([]hope.Course, error) {
	if uid != 42 {
		return nil, errors.New("userid が違う")
	}
	return f.courses, nil
}
func (f *fakeSource) CourseAssignments(_ context.Context, ids []int) ([]hope.CourseAssignment, error) {
	f.gotIDs = ids
	var out []hope.CourseAssignment
	want := map[int]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for _, a := range f.list {
		if want[a.CourseID] {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeSource) Submitted(_ context.Context, id int) (bool, error) {
	return f.submitted[id], f.subErr
}
func (f *fakeSource) SiteURL() string { return "https://hope.fun.ac.jp" }

type env struct {
	s   *Scanner
	src *fakeSource
	now *time.Time
}

func newEnv(t *testing.T) env {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	src := &fakeSource{
		courses:   []hope.Course{{ID: 1, Name: "情報システム論", Visible: true}},
		submitted: map[int]bool{},
	}
	return env{s: &Scanner{Source: src, Store: st, Location: time.UTC, Now: func() time.Time { return now }}, src: src, now: &now}
}

func ca(id, course int, due time.Time) hope.CourseAssignment {
	return hope.CourseAssignment{ID: id, CMID: id * 100, CourseID: course, Course: "情報システム論", Name: "課題", Due: due}
}

func TestFirstScanIsSilentThenNewOnesNotify(t *testing.T) {
	e := newEnv(t)
	e.src.list = []hope.CourseAssignment{ca(1, 1, e.now.Add(48*time.Hour))}
	r, err := e.s.Scan(context.Background())
	if err != nil || len(r.Notifications) != 0 || len(r.Assignments) != 1 {
		t.Fatalf("初回は記録だけ: %+v %v", r, err)
	}
	if e.s.Due(*e.now) {
		t.Error("調べた直後は Due ではない")
	}

	*e.now = e.now.Add(time.Hour)
	if !e.s.Due(*e.now) {
		t.Error("1 時間たったら Due")
	}
	e.src.list = append(e.src.list, ca(2, 1, e.now.Add(72*time.Hour)))
	r, _ = e.s.Scan(context.Background())
	if len(r.Notifications) != 1 {
		t.Fatalf("新しい課題だけ通知: %+v", r.Notifications)
	}
	n := r.Notifications[0]
	if n.Key != "new:assign:2" || n.Kind != "new_item" || n.URL != "https://hope.fun.ac.jp/mod/assign/view.php?id=200" ||
		!strings.Contains(strings.Join(n.Lines, "\n"), "締切: 12/2(水) 13:00（あと 3日）") {
		t.Errorf("通知 = %+v", n)
	}

	r, _ = e.s.Scan(context.Background())
	if len(r.Notifications) != 0 {
		t.Error("同じ課題は 2 度通知しない")
	}
}

func TestNewCourseIsSilent(t *testing.T) {
	e := newEnv(t)
	e.s.Scan(context.Background()) // 科目 1 を記録
	e.src.courses = append(e.src.courses, hope.Course{ID: 2, Name: "新学期の科目", Visible: true})
	e.src.list = []hope.CourseAssignment{ca(10, 2, e.now.Add(48*time.Hour)), ca(11, 2, e.now.Add(48*time.Hour))}
	r, _ := e.s.Scan(context.Background())
	if len(r.Notifications) != 0 {
		t.Errorf("初めて見る科目の課題は通知しない: %+v", r.Notifications)
	}
	e.src.list = append(e.src.list, ca(12, 2, e.now.Add(48*time.Hour)))
	r, _ = e.s.Scan(context.Background())
	if len(r.Notifications) != 1 || r.Notifications[0].Key != "new:assign:12" {
		t.Errorf("2 回目からは通知: %+v", r.Notifications)
	}
}

func TestSkipPastDueAndSubmitted(t *testing.T) {
	e := newEnv(t)
	e.s.Scan(context.Background())
	e.src.list = []hope.CourseAssignment{
		ca(1, 1, e.now.Add(-time.Hour)),   // 締切済み
		ca(2, 1, e.now.Add(24*time.Hour)), // 提出済み
		ca(3, 1, time.Time{}),             // 締切なし → 通知
	}
	e.src.submitted[2] = true
	r, _ := e.s.Scan(context.Background())
	if len(r.Notifications) != 1 || r.Notifications[0].Key != "new:assign:3" {
		t.Fatalf("got %+v", r.Notifications)
	}
	var d map[int]store.Description
	e.s.Store.View(func(s *store.State) { d = s.Descriptions })
	if len(d) != 3 {
		t.Errorf("履修中の科目の課題の説明文を保存: %d", len(d))
	}
	if !strings.Contains(strings.Join(r.Notifications[0].Lines, ""), "締切: 未設定") {
		t.Errorf("締切なしの表示: %q", r.Notifications[0].Lines)
	}
}

func TestSubmittedCheckErrorStillNotifies(t *testing.T) {
	e := newEnv(t)
	e.s.Scan(context.Background())
	e.src.list = []hope.CourseAssignment{ca(5, 1, e.now.Add(24*time.Hour))}
	e.src.subErr = errors.New("HOPE が落ちている")
	if r, _ := e.s.Scan(context.Background()); len(r.Notifications) != 1 {
		t.Error("確認できなくても通知する")
	}
}

func TestInactiveCoursesAreSkipped(t *testing.T) {
	e := newEnv(t)
	e.src.courses = []hope.Course{
		{ID: 1, Visible: true},
		{ID: 2, Visible: false},
		{ID: 3, Visible: true, Finished: true},
		{ID: 4, Visible: true, EndDate: e.now.Add(-24 * time.Hour)},
		{ID: 5, Visible: true, EndDate: e.now.Add(24 * time.Hour)},
	}
	e.s.Scan(context.Background())
	if len(e.src.gotIDs) != 2 || e.src.gotIDs[0] != 1 || e.src.gotIDs[1] != 5 {
		t.Errorf("非表示・完了・終了した科目は調べない: %v", e.src.gotIDs)
	}
}

func TestNoticeHasDescription(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	a := ca(1, 1, now.Add(96*time.Hour))
	a.Intro = "<p>PDF で提出</p><p>A4 2 枚</p>"
	if n := Notice(a, "https://hope", now, time.UTC); n.Note != "PDF で提出\nA4 2 枚" {
		t.Errorf("Note = %q", n.Note)
	}
}

func TestOpenFromShown(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	a := ca(1, 1, now.Add(96*time.Hour))
	a.OpenFrom = now.Add(24 * time.Hour)
	n := Notice(a, "https://hope", now, time.UTC)
	if !strings.Contains(strings.Join(n.Lines, "\n"), "提出開始: 11/30(月) 12:00") {
		t.Errorf("lines = %q", n.Lines)
	}
}
