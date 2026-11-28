// Package judge は「判定ループ」1 回分の処理を行う。
// 保存済みの課題（キャッシュ）だけを見て通知を作り、HOPE には送る直前の確認でしかアクセスしない（FR-07, FR-08）。
package judge

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/molk7i/kadai-bot/internal/deadline"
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
}

// Tick は締切前通知を判定して送る。extra は取得ループなどが作った通知（一緒に送る）。
func (j *Judge) Tick(ctx context.Context, extra []notify.Notification) ([]notify.Result, error) {
	now := j.Now()
	var cache store.HopeCache
	j.Store.View(func(s *store.State) { cache = s.HopeCache })

	cands := deadline.Plan(cache.Assignments, j.Thresholds, now, j.Location)

	ns := append([]notify.Notification(nil), extra...)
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

// removeFromCache は提出済みの課題をキャッシュから消す（次の取得まで毎分確認しにいかないように）。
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
		return nil
	})
}

func (j *Judge) logger() *slog.Logger {
	if j.Log != nil {
		return j.Log
	}
	return slog.Default()
}
