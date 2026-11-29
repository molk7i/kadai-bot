// Package items は新しい課題を見つけて通知を作る（FR-04, FR-15）。
package items

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"time"

	"github.com/molk7i/kadai-bot/internal/config"
	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/htmltext"
	"github.com/molk7i/kadai-bot/internal/infer"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

// Interval は新しい課題を調べる間隔（NFR-PERF-02）。
const Interval = time.Hour

// NoticeTTL を過ぎた「新しい課題」の通知は送らない。
const NoticeTTL = 7 * 24 * time.Hour

// Source は必要な HOPE の機能。
type Source interface {
	SiteInfo(ctx context.Context) (*hope.SiteInfo, error)
	Courses(ctx context.Context, userID int) ([]hope.Course, error)
	CourseAssignments(ctx context.Context, courseIDs []int) ([]hope.CourseAssignment, error)
	Submitted(ctx context.Context, assignID int) (bool, error)
	SiteURL() string
}

// Scanner は新しい課題を調べる。
type Scanner struct {
	Source   Source
	Store    *store.Store
	Location *time.Location
	Now      func() time.Time
	Log      *slog.Logger
}

// Result は 1 回分の結果。
type Result struct {
	First         bool // 初めての検知（通知せず記録だけした）
	Notifications []notify.Notification
	Assignments   []hope.CourseAssignment // 履修中の科目の全課題（締切の推定に使う）
	Courses       map[int]string          // 履修中の科目（ID → 科目名。お知らせの確認に使う）
}

// Due は前回調べてから Interval たったか。
func (s *Scanner) Due(now time.Time) bool {
	var last time.Time
	s.Store.View(func(st *store.State) { last = st.LastScan })
	return last.IsZero() || now.Sub(last) >= Interval
}

// Scan は履修中の全科目の課題を調べ、初めて見る課題の通知を作る。
//
// 初めて見る科目の課題は記録だけして通知しない（新学期に大量に届かないように）。
// 締切を過ぎたもの・提出済みのものも通知しない。
func (s *Scanner) Scan(ctx context.Context) (Result, error) {
	now := s.Now()
	si, err := s.Source.SiteInfo(ctx)
	if err != nil {
		return Result{}, err
	}
	courses, err := s.Source.Courses(ctx, si.UserID)
	if err != nil {
		return Result{}, err
	}
	var ids []int
	names := map[int]string{}
	for _, c := range courses {
		if active(c, now) {
			ids = append(ids, c.ID)
			names[c.ID] = c.Name
		}
	}
	var list []hope.CourseAssignment
	if len(ids) > 0 {
		if list, err = s.Source.CourseAssignments(ctx, ids); err != nil {
			return Result{}, err
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].ID < list[j].ID })

	var knownCourses map[int]bool
	var knownItems map[string]bool
	first := false
	s.Store.View(func(st *store.State) {
		knownCourses, knownItems = copyMap(st.KnownCourses), copyMap(st.KnownItems)
		first = st.LastScan.IsZero()
	})

	var ns []notify.Notification
	var newItems []string
	for _, a := range list {
		key := itemKey(a)
		if knownItems[key] {
			continue
		}
		newItems = append(newItems, key)
		switch {
		case !knownCourses[a.CourseID]:
			continue // 初めて見る科目：記録だけ
		case !a.Due.IsZero() && !a.Due.After(now):
			continue // 締切を過ぎている
		}
		done, err := s.Source.Submitted(ctx, a.ID)
		if err != nil {
			s.logger().Warn("新しい課題の提出状況を確認できませんでした。通知は送ります", "課題", a.Name, "err", err)
		} else if done {
			continue
		}
		ns = append(ns, Notice(a, s.Source.SiteURL(), now, s.Location))
	}

	err = s.Store.Update(func(st *store.State) error {
		for _, id := range ids {
			st.KnownCourses[id] = true
		}
		for _, k := range newItems {
			st.KnownItems[k] = true
		}
		// 説明文（「詳細」コマンド用）。履修中の科目の課題だけを残す
		st.Descriptions = map[int]store.Description{}
		for _, a := range list {
			st.Descriptions[a.ID] = store.Description{Name: a.Name, Course: a.Course, URL: a.URL(s.Source.SiteURL()), Text: truncate(htmltext.Plain(a.Intro), MaxDescription)}
		}
		st.LastScan = now
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return Result{First: first, Notifications: ns, Assignments: list, Courses: names}, nil
}

// Notice は「新しい課題」の通知。
func Notice(a hope.CourseAssignment, siteURL string, now time.Time, loc *time.Location) notify.Notification {
	due := "締切: 未設定"
	if !a.Due.IsZero() {
		due = fmt.Sprintf("締切: %s（あと %s）", format.Due(a.Due, loc), format.Remaining(a.Due.Sub(now)))
	}
	lines := []string{a.Name, a.Course, due}
	if a.OpenFrom.After(now) {
		lines = append(lines, "提出開始: "+format.Due(a.OpenFrom, loc))
	}
	lines = append(lines, infer.Describe(a, now, loc)...)
	return notify.Notification{
		Kind:      config.KindNewItem,
		Key:       "new:" + itemKey(a),
		Title:     "🆕 新しい課題",
		Lines:     lines,
		URL:       a.URL(siteURL),
		Note:      htmltext.Plain(a.Intro),
		Level:     notify.Medium,
		ExpiresAt: now.Add(NoticeTTL),
	}
}

func itemKey(a hope.CourseAssignment) string { return "assign:" + strconv.Itoa(a.ID) }

// active は課題を調べる対象の科目か（非表示・完了・終了日を過ぎた科目は除く）。
func active(c hope.Course, now time.Time) bool {
	return c.Visible && !c.Finished && (c.EndDate.IsZero() || c.EndDate.After(now))
}

func copyMap[K comparable](m map[K]bool) map[K]bool {
	out := make(map[K]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (s *Scanner) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// MaxDescription は保存する説明文の文字数の上限。
const MaxDescription = 6000

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
