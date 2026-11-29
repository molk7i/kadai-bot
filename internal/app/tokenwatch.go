package app

import (
	"fmt"
	"io"
	"math"
	"time"

	"github.com/molk7i/kadai-bot/internal/config"
	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
	"github.com/molk7i/kadai-bot/internal/token"
)

// 寿命の管理（FR-58）
const (
	ExpiringNotice = 7 * 24 * time.Hour  // 切れる何日前に予告するか
	AgeNoticeEvery = 30 * 24 * time.Hour // 寿命が分からないあいだ、何日ごとに知らせるか
)

// TokenWatch は HOPE のトークンの寿命を見張る。
type TokenWatch struct {
	File     token.File
	Store    *store.Store
	Location *time.Location
	// LaunchURL はログイン用の URL を作る（TokenCmd.NewLaunchURL）。nil なら URL を付けない
	LaunchURL func() (string, error)

	made map[string]bool // 作った通知（再起動まで 1 回だけ作る。送信済みかはルーターが判定する）
}

// Status はトークンの状態。
type TokenStatus struct {
	Meta         token.Meta
	State        store.TokenState
	Alerted      bool
	PredictedEnd time.Time // 寿命が分かっていれば、切れる見込みの日時
}

// Status は今の状態を返す。
func (w *TokenWatch) Status() (TokenStatus, error) {
	m, err := w.File.ReadMeta()
	if err != nil {
		return TokenStatus{}, err
	}
	st := TokenStatus{Meta: m}
	w.Store.View(func(s *store.State) { st.State, st.Alerted = s.HopeToken, s.TokenAlerted })
	if st.State.LifetimeDays > 0 && !m.ObtainedAt.IsZero() {
		st.PredictedEnd = m.ObtainedAt.Add(time.Duration(st.State.LifetimeDays * float64(24*time.Hour)))
	}
	return st, nil
}

// Check は予告が必要なら通知を返す（取得ループのたびに呼ぶ）。
func (w *TokenWatch) Check(now time.Time) []notify.Notification {
	st, err := w.Status()
	if err != nil || st.Alerted || st.Meta.ObtainedAt.IsZero() {
		return nil
	}
	var n notify.Notification
	switch {
	case !st.PredictedEnd.IsZero():
		if now.Before(st.PredictedEnd.Add(-ExpiringNotice)) {
			return nil
		}
		n = notify.Notification{
			Kind:  config.KindTokenExpiring,
			Key:   "token_expiring:" + st.Meta.ObtainedAt.Format("2006-01-02T15:04"),
			Title: "🔑 HOPE のトークンがもうすぐ切れそうです",
			Lines: []string{
				fmt.Sprintf("前回は取得から %.0f 日で切れました。%s ごろに切れる見込みです。", st.State.LifetimeDays, format.Due(st.PredictedEnd, w.Location)),
				"今のうちに取り直すと、通知が止まりません。",
			},
			Level:     notify.Medium,
			ExpiresAt: st.PredictedEnd.Add(ExpiringNotice),
		}
	default:
		age := now.Sub(st.Meta.ObtainedAt)
		k := int(age / AgeNoticeEvery)
		if k < 1 {
			return nil
		}
		n = notify.Notification{
			Kind:  "token_age",
			Key:   fmt.Sprintf("token_age:%s:%d", st.Meta.ObtainedAt.Format("2006-01-02T15:04"), k),
			Title: fmt.Sprintf("🔑 HOPE のトークンを取得してから %d 日たちました", int(math.Floor(age.Hours()/24))),
			Lines: []string{
				"まだ一度も切れていないので、寿命は分かっていません。一度切れると、次からは切れる 7 日前に予告します。",
			},
			Level:     notify.Low,
			OnlyTo:    notify.Discord,
			ExpiresAt: now.Add(7 * 24 * time.Hour),
		}
	}
	if w.made == nil {
		w.made = map[string]bool{}
	}
	if w.made[n.Key] {
		return nil
	}
	w.made[n.Key] = true
	if n.Kind == config.KindTokenExpiring {
		n.Lines = append(n.Lines, w.howTo()...)
	}
	return []notify.Notification{n}
}

// howTo は取り直し方（ログイン URL 付き）。
func (w *TokenWatch) howTo() []string {
	lines := []string{"取り直し方: PC のブラウザで次の URL を開いてログインしてください（受け取りの設定をした PC なら自動で保存されます）。"}
	if w.LaunchURL != nil {
		if u, err := w.LaunchURL(); err == nil {
			lines = append(lines, u)
		}
	}
	return append(lines, "設定していない PC の場合: サーバーで cd ~/apps/kadai-bot && docker compose run --rm kadai-bot token")
}

// PrintTokenStatus は token-status コマンドの表示。
func PrintTokenStatus(st TokenStatus, path string, loc *time.Location, now time.Time, out io.Writer) {
	t := func(x time.Time) string {
		if x.IsZero() {
			return "―"
		}
		return format.Due(x, loc)
	}
	fmt.Fprintln(out, "HOPE のトークン")
	if st.Meta.ObtainedAt.IsZero() {
		fmt.Fprintf(out, "  保存場所    : %s\n  取得日時    : まだ取得していません（kadai-bot token で取得してください）\n", path)
		return
	}
	state := "有効"
	if st.Alerted {
		state = "切れています（kadai-bot token で取り直してください）"
	}
	fmt.Fprintf(out, "  状態        : %s\n", state)
	if st.Meta.UserName != "" {
		fmt.Fprintf(out, "  持ち主      : %s\n", st.Meta.UserName)
	}
	fmt.Fprintf(out, "  取得日時    : %s（%d 日前）\n", t(st.Meta.ObtainedAt), int(now.Sub(st.Meta.ObtainedAt).Hours()/24))
	fmt.Fprintf(out, "  最後に有効  : %s\n", t(st.State.LastValidAt))
	if !st.State.ExpiredAt.IsZero() {
		fmt.Fprintf(out, "  前回の失効  : %s\n", t(st.State.ExpiredAt))
	}
	if st.State.LifetimeDays > 0 {
		fmt.Fprintf(out, "  寿命（実績）: %.1f 日\n", st.State.LifetimeDays)
		fmt.Fprintf(out, "  切れる見込み: %s（その 7 日前に予告します）\n", t(st.PredictedEnd))
	} else {
		fmt.Fprintln(out, "  寿命        : まだ分かりません（一度切れると記録します）")
	}
}
