package infer

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

type env struct {
	in  *Inferrer
	now *time.Time
}

func newEnv(t *testing.T) env {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, jst)
	return env{in: &Inferrer{Store: st, SiteURL: "https://hope", Location: jst, Now: func() time.Time { return now }}, now: &now}
}

func (e env) state() (s store.State) {
	e.in.Store.View(func(st *store.State) { s = *st })
	return
}

func asg(id int, intro string, due time.Time) hope.CourseAssignment {
	return hope.CourseAssignment{ID: id, CMID: id * 100, Course: "情報システム論", Name: "レポート", Intro: intro, Due: due, ModifiedAt: base}
}

func TestRegisterAndNotifyOnce(t *testing.T) {
	e := newEnv(t)
	list := []hope.CourseAssignment{asg(1, "締切は11/20 23:59です", time.Time{}), asg(2, "授業で説明", time.Time{})}
	ns, err := e.in.Update(list, false)
	if err != nil || len(ns) != 1 {
		t.Fatalf("ns=%+v err=%v", ns, err)
	}
	n := ns[0]
	if n.OnlyTo != notify.Discord || !strings.Contains(n.Title, "読み取りました") || !strings.Contains(strings.Join(n.Lines, "\n"), "推定削除 1") {
		t.Errorf("通知 = %+v", n)
	}
	s := e.state()
	if len(s.Inferred) != 1 || s.Inferred["assign:1"].No != 1 || !s.Inferred["assign:1"].Due.Equal(at(2026, 11, 20, 23, 59)) {
		t.Errorf("inferred = %+v", s.Inferred)
	}
	if ns, _ := e.in.Update(list, false); len(ns) != 0 {
		t.Error("変化がなければ 2 度通知しない")
	}
	a := Active(&s)
	if len(a) != 1 || a[0].EventID != -1 || a[0].InstanceID != 1 || !strings.HasSuffix(a[0].Name, "（説明文から推定）") {
		t.Errorf("Active = %+v", a)
	}
}

func TestQuietFirstScan(t *testing.T) {
	e := newEnv(t)
	ns, _ := e.in.Update([]hope.CourseAssignment{asg(1, "締切は11/20 23:59です", time.Time{})}, true)
	if len(ns) != 0 || len(e.state().Inferred) != 1 {
		t.Error("初回は記録だけ")
	}
}

func TestHopeDueWinsOrEarlierWarns(t *testing.T) {
	e := newEnv(t)
	intro := "締切は11/20 23:59です"
	e.in.Update([]hope.CourseAssignment{asg(1, intro, time.Time{})}, false)

	// HOPE に後から同じか遅い締切が付いた → HOPE を優先して推定を消す
	e.in.Update([]hope.CourseAssignment{asg(1, intro, at(2026, 11, 20, 23, 59))}, false)
	if len(e.state().Inferred) != 0 {
		t.Errorf("HOPE を優先: %+v", e.state().Inferred)
	}

	// HOPE の締切のほうが遅い → 説明文の早いほうも登録して警告
	ns, _ := e.in.Update([]hope.CourseAssignment{asg(2, intro, at(2026, 11, 27, 23, 59))}, false)
	if len(ns) != 1 || !strings.Contains(ns[0].Title, "HOPE の締切より早く") || ns[0].Level != notify.High {
		t.Fatalf("警告: %+v", ns)
	}
	s := e.state()
	if a := Active(&s); len(a) != 1 || !strings.Contains(a[0].Name, "HOPE より早い") {
		t.Errorf("Active = %+v", a)
	}
}

func TestRemovedStaysRemoved(t *testing.T) {
	e := newEnv(t)
	list := []hope.CourseAssignment{asg(1, "締切は11/20 23:59です", time.Time{})}
	e.in.Update(list, false)
	e.in.Store.Update(func(s *store.State) error { s.Inferred["assign:1"].Removed = true; return nil })
	if ns, _ := e.in.Update(list, false); len(ns) != 0 {
		t.Error("取り消したものは再登録しない")
	}
	s := e.state()
	if len(Active(&s)) != 0 {
		t.Error("取り消したものは通知の対象外")
	}
}

func TestPastDueIsCleaned(t *testing.T) {
	e := newEnv(t)
	list := []hope.CourseAssignment{asg(1, "締切は11/20 23:59です", time.Time{})}
	e.in.Update(list, false)
	*e.now = at(2026, 11, 23, 12, 0) // 締切から 2 日以上たった
	e.in.Update(list, false)
	if len(e.state().Inferred) != 0 {
		t.Error("締切から 2 日たったら消す")
	}
}

func TestDescribe(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, jst)
	if l := Describe(asg(1, "締切は11/20 23:59です", time.Time{}), now, jst); len(l) != 1 || !strings.Contains(l[0], "説明文の締切（推定）: 11/20(金) 23:59") {
		t.Errorf("推定: %q", l)
	}
	if l := Describe(asg(1, "11/20 までに提出、11/27 に発表", time.Time{}), now, jst); len(l) != 1 || !strings.Contains(l[0], "11/20(金)（時刻不明）") {
		t.Errorf("候補: %q", l)
	}
	if l := Describe(asg(1, "締切は11/20 23:59です", at(2026, 11, 20, 23, 59)), now, jst); l != nil {
		t.Errorf("HOPE と同じなら何も足さない: %q", l)
	}
}
