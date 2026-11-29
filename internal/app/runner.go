package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/molk7i/kadai-bot/internal/fetch"
	"github.com/molk7i/kadai-bot/internal/forum"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/infer"
	"github.com/molk7i/kadai-bot/internal/items"
	"github.com/molk7i/kadai-bot/internal/judge"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/notify/line"
	"github.com/molk7i/kadai-bot/internal/remind"
	"github.com/molk7i/kadai-bot/internal/store"
)

// CycleTimeout は 1 回の確認処理の制限時間（NFR-REL-04）。
const CycleTimeout = 2 * time.Minute

// Runner は取得ループ（既定 20 分）と判定ループ（1 分）を回す。
type Runner struct {
	Fetcher       *fetch.Fetcher
	Judge         *judge.Judge
	Router        *notify.Router
	Store         *store.Store
	FetchInterval time.Duration
	Now           func() time.Time
	Log           *slog.Logger
	// Budget は LINE の送信数の管理。LINE を使わないなら nil
	Budget *line.Budget
	// Scanner は新しい課題を調べる（1 時間ごと）。nil なら調べない
	Scanner *items.Scanner
	// Inferrer は調べた課題の説明文から締切を読み取る。nil なら読み取らない
	Inferrer *infer.Inferrer
	// Forum は HOPE のお知らせの新着を調べる。nil なら調べない
	Forum *forum.Scanner
	// Remind は時刻になったリマインドを送る。nil なら送らない
	Remind *remind.Dispatcher
	// Bot は Discord Bot（常駐のときだけ動かす）。nil なら動かさない
	Bot *DiscordBot
	// Tokens は HOPE のトークンの寿命を見張る。nil なら見張らない
	Tokens *TokenWatch

	lastFetch time.Time
	lastPrune time.Time
	lastQuota time.Time
	pending   []notify.Notification // 取得ループが作った通知（送り終わるまで持っておく）
}

// Setup は Judge が一覧の前に取り直せるようにつなぐ。Runner を作ったら一度呼ぶ。
func (r *Runner) Setup() {
	r.Judge.Refresh = func(ctx context.Context) error { return r.fetch(ctx) }
}

// Run は ctx が終わるまで回し続ける（常駐）。
func (r *Runner) Run(ctx context.Context) error {
	if r.Bot != nil {
		go r.Bot.Run(ctx)
	}
	for {
		r.Cycle(ctx)
		// 次の「分」の 2 秒後まで待つ（毎分ほぼ同じタイミングで判定する）
		now := r.Now()
		next := now.Truncate(time.Minute).Add(time.Minute + 2*time.Second)
		t := time.NewTimer(next.Sub(now))
		select {
		case <-ctx.Done():
			t.Stop()
			r.Log.Info("停止します")
			return nil
		case <-t.C:
		}
	}
}

// Cycle は 1 分ごとの処理。必要なら取得し、判定して送る。once でも使う。
func (r *Runner) Cycle(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, CycleTimeout)
	defer cancel()
	now := r.Now()

	if r.lastFetch.IsZero() || now.Sub(r.lastFetch) >= r.FetchInterval {
		if err := r.fetch(ctx); err != nil && !isTokenError(err) {
			r.Log.Warn("HOPE から取得できませんでした。保存済みの課題で判定を続けます", "err", err)
		}
	}

	r.checkQuota(ctx, now)
	r.dropFinished(now)
	results, err := r.Judge.Tick(ctx, r.pending)
	for _, res := range results {
		r.Log.Info("送信しました", "送り先", res.Dest, "件数", res.Sent, "予定", res.Pending)
	}
	if err != nil {
		r.Log.Error("送信に失敗しました。次の分に再送します", "err", err)
	}
	r.dropFinished(r.Now())
	r.checkQuota(ctx, time.Time{})
	if r.Remind != nil {
		r.Remind.Fire(ctx)
	} // 送信で上限に達したら、次の分を待たずに知らせる

	if now.Sub(r.lastPrune) >= 24*time.Hour {
		if err := r.Store.Update(func(s *store.State) error { s.Prune(now); return nil }); err == nil {
			r.lastPrune = now
		}
	}
}

// QuotaInterval は LINE の上限と使用数を確認する間隔。
const QuotaInterval = time.Hour

// checkQuota は 1 時間ごとに LINE の上限と使用数を確認し、モードが変わったら Discord に知らせる。
// now がゼロなら確認はせず、通知だけ作る。
func (r *Runner) checkQuota(ctx context.Context, now time.Time) {
	if r.Budget == nil {
		return
	}
	if !now.IsZero() && (r.lastQuota.IsZero() || now.Sub(r.lastQuota) >= QuotaInterval) {
		if err := r.Budget.Refresh(ctx); err != nil {
			r.Log.Warn("LINE の送信数を確認できませんでした", "err", err)
		}
		r.lastQuota = now
	}
	if n, ok := r.Budget.Notice(); ok {
		r.Log.Warn("LINE のモードが変わりました", "通知", n.Title)
		r.pending = append(r.pending, n)
	}
}

// fetch は取得ループ 1 回分。トークンの状態が変わったら通知を作って pending に入れる。
func (r *Runner) fetch(ctx context.Context) error {
	now := r.Now()
	res, err := r.Fetcher.Fetch(ctx)
	r.lastFetch = now
	switch res.Token {
	case fetch.TokenExpired:
		r.Log.Warn("HOPE のトークンが無効です", "err", err)
		url := ""
		if r.Tokens != nil && r.Tokens.LaunchURL != nil {
			url, _ = r.Tokens.LaunchURL()
		}
		r.pending = append(r.pending, TokenExpiredNotice(now, url))
	case fetch.TokenRecovered:
		r.Log.Info("HOPE のトークンが有効になりました")
		r.pending = append(r.pending, TokenRecoveredNotice(now))
	}
	if err != nil {
		return err
	}
	r.Log.Info("HOPE から取得しました", "課題", res.Assignments)
	if r.Tokens != nil {
		r.pending = append(r.pending, r.Tokens.Check(now)...)
	}

	if r.Scanner != nil && r.Scanner.Due(now) {
		sr, serr := r.Scanner.Scan(ctx)
		if serr != nil {
			r.Log.Warn("新しい課題を調べられませんでした。次の取得で再試行します", "err", serr)
		} else {
			r.Log.Info("新しい課題を調べました", "全課題", len(sr.Assignments), "新しい課題", len(sr.Notifications))
			r.pending = append(r.pending, sr.Notifications...)
			if r.Forum.Due(now) {
				fs, ferr := r.Forum.Scan(ctx, sr.Courses)
				if ferr != nil {
					r.Log.Warn("お知らせを調べられませんでした。次の取得で再試行します", "err", ferr)
				} else {
					r.Log.Info("お知らせを調べました", "新着", len(fs))
					r.pending = append(r.pending, fs...)
				}
			}
			if r.Inferrer != nil {
				ns, ierr := r.Inferrer.Update(sr.Assignments, sr.First)
				if ierr != nil {
					r.Log.Warn("説明文の締切を記録できませんでした", "err", ierr)
				}
				r.pending = append(r.pending, ns...)
			}
		}
	}
	return nil
}

// dropFinished は送り終わった・期限切れの通知を pending から外す。
func (r *Runner) dropFinished(now time.Time) {
	kept := r.pending[:0]
	for _, n := range r.pending {
		if !n.Expired(now) && r.Router.NeedsSending(n) {
			kept = append(kept, n)
		}
	}
	r.pending = kept
}

func isTokenError(err error) bool {
	return errors.Is(err, hope.ErrInvalidToken) || errors.Is(err, hope.ErrNoToken)
}

// TokenExpiredNotice はトークン切れの通知（FR-06）。loginURL があれば取り直し用に付ける（FR-58）。
func TokenExpiredNotice(now time.Time, loginURL string) notify.Notification {
	lines := []string{"新しい課題の取得が止まっています（保存済みの課題の締切通知は続けます）。"}
	if loginURL != "" {
		lines = append(lines, "PC のブラウザで次の URL を開いてログインしてください（受け取りの設定をした PC なら自動で保存されます）。", loginURL,
			"設定していない PC の場合は、サーバーで次を実行してください。")
	} else {
		lines = append(lines, "サーバーで次を実行して、取り直してください。")
	}
	lines = append(lines, "cd ~/apps/kadai-bot && docker compose run --rm kadai-bot token")
	return notify.Notification{
		Kind:      "token_expired",
		Key:       "token:expired:" + now.Format("2006-01-02T15:04"),
		Title:     "🔑 HOPE のトークンが切れました",
		Lines:     lines,
		Level:     notify.High,
		ExpiresAt: now.Add(7 * 24 * time.Hour),
	}
}

// TokenRecoveredNotice はトークンが有効に戻ったときの通知。
func TokenRecoveredNotice(now time.Time) notify.Notification {
	return notify.Notification{
		Kind:      "token_expired",
		Key:       "token:recovered:" + now.Format("2006-01-02T15:04"),
		Title:     "✅ HOPE のトークンが有効になりました",
		Lines:     []string{"課題の取得を再開しました。"},
		Level:     notify.Low,
		ExpiresAt: now.Add(24 * time.Hour),
	}
}
