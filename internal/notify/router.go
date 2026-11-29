package notify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/molk7i/kadai-bot/internal/store"
)

// EventFilter は送り先ごとの「送る種類」。config.EventSet が満たす。
type EventFilter interface {
	Has(kind string) bool
}

// Route は送り先と、その送り先に送る種類の組。
type Route struct {
	Sender Sender
	Events EventFilter
}

// Router は通知を送り先に振り分けて送り、送信済みを送り先ごとに記録する（FR-20〜22）。
type Router struct {
	Routes []Route
	Store  *store.Store
	Now    func() time.Time
}

// Result は送り先 1 つ分の結果。
type Result struct {
	Dest    string
	Pending int   // 送ろうとした数
	Sent    int   // 送れた数
	Err     error // 失敗したとき
}

// Deliver は通知を送る。送り先どうしは独立していて、片方が失敗しても他方は送る。
// 送れなかった通知は記録しないので、次の呼び出しで再送される（有効期限内なら）。
func (r *Router) Deliver(ctx context.Context, ns []Notification) ([]Result, error) {
	now := r.Now()
	var results []Result
	var errs []error
	for _, rt := range r.Routes {
		dest := rt.Sender.Name()
		pending := r.pendingFor(dest, rt.Events, ns, now)
		if len(pending) == 0 {
			continue
		}
		sentKeys, sendErr := rt.Sender.Send(ctx, pending)
		res := Result{Dest: dest, Pending: len(pending), Sent: len(sentKeys), Err: sendErr}
		if err := r.markSent(dest, pending, sentKeys); err != nil {
			// 送れたのに記録できない＝次回また送ってしまう。エラーとして必ず知らせる
			res.Err = errors.Join(res.Err, fmt.Errorf("送信済みを記録できません: %w", err))
		}
		if res.Err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dest, res.Err))
		}
		results = append(results, res)
	}
	return results, errors.Join(errs...)
}

// NeedsSending は、n をまだ送っていない送り先が 1 つでもあるか（送る直前の確認を省くのに使う）。
func (r *Router) NeedsSending(n Notification) bool {
	now := r.Now()
	for _, rt := range r.Routes {
		if len(r.pendingFor(rt.Sender.Name(), rt.Events, []Notification{n}, now)) > 0 {
			return true
		}
	}
	return false
}

// pendingFor は dest に送るべき通知を選ぶ。
func (r *Router) pendingFor(dest string, events EventFilter, ns []Notification, now time.Time) []Notification {
	var out []Notification
	seen := map[string]bool{}
	r.Store.View(func(s *store.State) {
		for _, n := range ns {
			switch {
			case n.OnlyTo != "" && n.OnlyTo != dest, n.NotTo == dest:
				continue
			case n.OnlyTo == "" && (events == nil || !events.Has(n.Kind)):
				continue
			case n.Expired(now):
				continue
			case n.Key == "" || seen[n.Key] || s.WasSent(dest, n.Key):
				continue
			}
			seen[n.Key] = true
			out = append(out, n)
		}
	})
	return out
}

// markSent は送れた通知（と AlsoMark）を送信済みにする。
func (r *Router) markSent(dest string, pending []Notification, sentKeys []string) error {
	if len(sentKeys) == 0 {
		return nil
	}
	ok := map[string]bool{}
	for _, k := range sentKeys {
		ok[k] = true
	}
	now := r.Now()
	return r.Store.Update(func(s *store.State) error {
		for _, n := range pending {
			if !ok[n.Key] {
				continue
			}
			s.MarkSent(dest, n.Key, now)
			for _, k := range n.AlsoMark {
				if !s.WasSent(dest, k) {
					s.MarkSent(dest, k, now)
				}
			}
		}
		return nil
	})
}
