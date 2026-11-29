// Package forum は HOPE のお知らせ（各科目の「お知らせ」フォーラム）の新着を知らせる（E-06）。
package forum

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"time"

	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/htmltext"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

// 種類 ID
const (
	KindPost   = "forum_post"   // 新着ごと（既定は Discord）
	KindDigest = "forum_digest" // 1 日 1 回のまとめ（既定は LINE。Discord には送らない）
)

const (
	perForum   = 10                 // 1 つのフォーラムから見る新しい投稿の数
	maxAge     = 7 * 24 * time.Hour // これより古い投稿は通知しない
	keepPosts  = 3 * 24 * time.Hour // まとめ用に残す期間
	digestSpan = 24 * time.Hour     // まとめに入れる期間（夜の一覧の時刻から遡って）
)

// Source は必要な HOPE の機能。
type Source interface {
	Forums(ctx context.Context, courseIDs []int) ([]hope.Forum, error)
	Discussions(ctx context.Context, forumID, perPage int) ([]hope.Discussion, error)
	SiteURL() string
}

// Scanner はお知らせの新着を調べる。
type Scanner struct {
	Source   Source
	Store    *store.Store
	Interval time.Duration // 調べる間隔（0 なら調べない）
	Location *time.Location
	Now      func() time.Time
	Log      *slog.Logger
}

// Due は前回から Interval たったか。
func (s *Scanner) Due(now time.Time) bool {
	if s == nil || s.Interval <= 0 {
		return false
	}
	var last time.Time
	s.Store.View(func(st *store.State) { last = st.LastForumScan })
	return last.IsZero() || now.Sub(last) >= s.Interval
}

// Scan は履修中の科目（courses: ID → 科目名）のお知らせを調べ、新着の通知を返す。
// 初めて見るフォーラムの投稿は記録だけして通知しない。
func (s *Scanner) Scan(ctx context.Context, courses map[int]string) ([]notify.Notification, error) {
	now := s.Now()
	ids := make([]int, 0, len(courses))
	for id := range courses {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var forums []hope.Forum
	if len(ids) > 0 {
		all, err := s.Source.Forums(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, f := range all {
			if f.Type == "news" {
				forums = append(forums, f)
			}
		}
	}

	var knownForums map[int]bool
	var knownDisc map[int]bool
	s.Store.View(func(st *store.State) {
		knownForums, knownDisc = map[int]bool{}, map[int]bool{}
		for k, v := range st.KnownForums {
			knownForums[k] = v
		}
		for k, v := range st.KnownDiscussions {
			knownDisc[k] = v
		}
	})

	var ns []notify.Notification
	var posts []store.ForumPost
	var newForums, newDisc []int
	for _, f := range forums {
		ds, err := s.Source.Discussions(ctx, f.ID, perForum)
		if err != nil {
			s.logger().Warn("お知らせを取得できませんでした", "科目", courses[f.CourseID], "err", err)
			continue // このフォーラムは次回また調べる
		}
		first := !knownForums[f.ID]
		newForums = append(newForums, f.ID)
		for _, d := range ds {
			if knownDisc[d.ID] {
				continue
			}
			newDisc = append(newDisc, d.ID)
			if first || now.Sub(d.Created) > maxAge {
				continue // 初めて見るフォーラム・古い投稿は記録だけ
			}
			course := courses[f.CourseID]
			ns = append(ns, Notice(d, course, s.Source.SiteURL(), s.Location))
			posts = append(posts, store.ForumPost{ID: d.ID, Course: course, Subject: d.Subject, Created: d.Created})
		}
	}

	err := s.Store.Update(func(st *store.State) error {
		for _, id := range newForums {
			st.KnownForums[id] = true
		}
		for _, id := range newDisc {
			st.KnownDiscussions[id] = true
		}
		st.ForumPosts = append(st.ForumPosts, posts...)
		kept := st.ForumPosts[:0]
		for _, p := range st.ForumPosts {
			if now.Sub(p.Created) <= keepPosts {
				kept = append(kept, p)
			}
		}
		st.ForumPosts = kept
		st.LastForumScan = now
		return nil
	})
	return ns, err
}

// Notice は新着ごとの通知（既定は Discord だけ）。
func Notice(d hope.Discussion, course, siteURL string, loc *time.Location) notify.Notification {
	lines := []string{course}
	if d.Author != "" {
		lines = append(lines, d.Author+"（"+format.Due(d.Created, loc)+"）")
	}
	return notify.Notification{
		Kind:      KindPost,
		Key:       fmt.Sprintf("forum:%d", d.ID),
		Title:     "📢 お知らせ：" + d.Subject,
		Lines:     lines,
		Note:      htmltext.Plain(d.Message),
		URL:       d.URL(siteURL),
		Level:     notify.Medium,
		ExpiresAt: d.Created.Add(maxAge),
	}
}

// Digest は夜の一覧と一緒に送る、その日のお知らせの件名のまとめ（Discord には送らない）。0 件なら ok=false。
func Digest(posts []store.ForumPost, scheduled time.Time) (notify.Notification, bool) {
	var today []store.ForumPost
	for _, p := range posts {
		if !p.Created.Before(scheduled.Add(-digestSpan)) && p.Created.Before(scheduled) {
			today = append(today, p)
		}
	}
	if len(today) == 0 {
		return notify.Notification{}, false
	}
	sort.Slice(today, func(i, j int) bool { return today[i].Created.Before(today[j].Created) })
	lines := make([]string, 0, len(today)+1)
	for _, p := range today {
		lines = append(lines, fmt.Sprintf("・%s：%s", p.Course, p.Subject))
	}
	lines = append(lines, "（本文は HOPE か Discord で見られます）")
	return notify.Notification{
		Kind:      KindDigest,
		Key:       "forum_digest:" + scheduled.Format("2006-01-02"),
		Title:     fmt.Sprintf("📢 今日のお知らせ %d 件", len(today)),
		Lines:     lines,
		Level:     notify.Low,
		NotTo:     notify.Discord,
		ExpiresAt: scheduled.Add(3 * time.Hour),
	}, true
}

func (s *Scanner) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}
