// Package judge は「判定ループ」1 回分の処理を行う。
// 保存済みの課題（キャッシュ）だけを見て通知を作り、HOPE には送る直前の確認でしかアクセスしない（FR-07, FR-08）。
package judge

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/molk7i/kadai-bot/internal/deadline"
	"github.com/molk7i/kadai-bot/internal/digest"
	"github.com/molk7i/kadai-bot/internal/forum"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/infer"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

// SubmissionChecker は課題が提出済みかを HOPE で確かめる。
type SubmissionChecker interface {
	Submitted(ctx context.Context, assignID int) (bool, error)
}

// Deliverer は通知を送る（notify.Router が満たす）。
type Deliverer interface {
	NeedsSending(n notify.Notification) bool
	Deliver(ctx context.Context, ns []notify.Notification) ([]notify.Result, error)
}

// Judge は判定ループの 1 回分。
type Judge struct {
	Store      *store.Store
	Router     Deliverer
	Checker    SubmissionChecker
	Thresholds []time.Duration
	Location   *time.Location
	Now        func() time.Time
	Log        *slog.Logger

	// 朝・夜の一覧（"07:00" の形。空なら送らない）
	MorningAt string
	NightAt   string
	// 週のまとめ（WeeklyAt が空なら送らない）
	WeeklyDay time.Weekday
	WeeklyAt  string
	// Refresh は一覧を作る直前に HOPE から取り直す（取得ループ 1 回分）。nil なら取り直さない。
	Refresh func(ctx context.Context) error
}

// Tick は締切前通知を判定して送る。extra は取得ループなどが作った通知（一緒に送る）。
func (j *Judge) Tick(ctx context.Context, extra []notify.Notification) ([]notify.Result, error) {
	now := j.Now()
	cands := deadline.Plan(j.plannable(), j.Thresholds, now, j.Location)

	ns := append([]notify.Notification(nil), extra...)
	ns = append(ns, j.digests(ctx, now)...)
	var submitted []int
	for _, c := range cands {
		if !j.Router.NeedsSending(c.Notification) {
			continue // どの送り先にも送信済み・対象外なら、HOPE に確認しにいかない
		}
		done, err := j.Checker.Submitted(ctx, c.Assignment.InstanceID)
		if err != nil {
			// 確認できなくても送る（見逃しより、提出後の通知のほうが害が小さい）
			j.logger().Warn("提出状況を確認できませんでした。通知は送ります", "課題", c.Assignment.Name, "err", err)
		} else if done {
			submitted = append(submitted, c.Assignment.EventID)
			continue
		}
		ns = append(ns, c.Notification)
	}

	if len(submitted) > 0 {
		if err := j.removeFromCache(submitted); err != nil {
			return nil, fmt.Errorf("提出済みの課題をキャッシュから消せません: %w", err)
		}
	}
	if len(ns) == 0 {
		return nil, nil
	}
	return j.Router.Deliver(ctx, ns)
}

// digests は朝・夜の一覧の時刻なら一覧を作る。作る直前に HOPE から取り直す（FR-12〜14）。
func (j *Judge) digests(ctx context.Context, now time.Time) []notify.Notification {
	var out []notify.Notification
	for _, d := range []struct {
		kind  digest.Kind
		clock string
	}{{digest.Morning, j.MorningAt}, {digest.Night, j.NightAt}, {digest.Weekly, j.WeeklyAt}} {
		scheduled, ok := digest.Due(d.clock, now, j.Location)
		if d.kind == digest.Weekly {
			scheduled, ok = digest.DueWeekly(j.WeeklyDay, d.clock, now, j.Location)
		}
		if !ok {
			continue
		}
		probe := notify.Notification{Kind: string(d.kind), Key: digest.Key(d.kind, scheduled), ExpiresAt: scheduled.Add(digest.Window)}
		if !j.Router.NeedsSending(probe) {
			continue // 送信済み（取り直しもしない）
		}
		if j.Refresh != nil {
			if err := j.Refresh(ctx); err != nil {
				j.logger().Warn("一覧の前の取り直しに失敗しました。保存済みの課題で一覧を作ります", "err", err)
			}
		}
		out = append(out, digest.Build(d.kind, j.plannable(), scheduled, now, j.Location))
		if d.kind == digest.Night {
			out = append(out, j.forumDigest(scheduled)...)
		}
	}
	return out
}

// forumDigest は夜の一覧と一緒に送る、その日のお知らせのまとめ（新着が無ければ作らない）。
func (j *Judge) forumDigest(scheduled time.Time) []notify.Notification {
	var posts []store.ForumPost
	j.Store.View(func(s *store.State) { posts = append(posts, s.ForumPosts...) })
	if n, ok := forum.Digest(posts, scheduled); ok {
		return []notify.Notification{n}
	}
	return nil
}

// plannable は通知の対象にする課題：HOPE のキャッシュ ＋ 説明文から読み取った締切。
func (j *Judge) plannable() []hope.Assignment {
	var out []hope.Assignment
	j.Store.View(func(s *store.State) {
		out = append(append(out, s.HopeCache.Assignments...), infer.Active(s)...)
	})
	return out
}

// removeFromCache は提出済みの課題をキャッシュから消す（次の取得まで毎分確認しにいかないように）。
// 推定締切（EventID が負）なら、その推定を止める。
func (j *Judge) removeFromCache(eventIDs []int) error {
	drop := map[int]bool{}
	for _, id := range eventIDs {
		drop[id] = true
	}
	return j.Store.Update(func(s *store.State) error {
		kept := s.HopeCache.Assignments[:0]
		for _, a := range s.HopeCache.Assignments {
			if !drop[a.EventID] {
				kept = append(kept, a)
			}
		}
		s.HopeCache.Assignments = kept
		for _, e := range s.Inferred {
			if drop[-e.AssignID] {
				e.Removed = true
			}
		}
		return nil
	})
}

func (j *Judge) logger() *slog.Logger {
	if j.Log != nil {
		return j.Log
	}
	return slog.Default()
}
