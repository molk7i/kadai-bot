package app

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/molk7i/kadai-bot/internal/notify/line"
	"github.com/molk7i/kadai-bot/internal/store"
)

// ShowQuota は LINE の当月の上限・使用数と、アプリの記録・モードを表示する（FR-55）。
// 状態ファイルは読むだけ（常駐中のアプリと同時に動かしても安全）。
func ShowQuota(ctx context.Context, client interface {
	Quota(context.Context) (line.QuotaInfo, error)
}, st *store.Store, loc *time.Location, now time.Time, out io.Writer) error {
	info, err := client.Quota(ctx)
	if err != nil {
		return fmt.Errorf("LINE から取得できませんでした: %w", err)
	}
	var u store.LineUsage
	st.View(func(s *store.State) { u = s.LineUsage })
	month := now.In(loc).Format("2006-01")

	fmt.Fprintf(out, "LINE の送信数（%s）\n", month)
	if info.Limit < 0 {
		fmt.Fprintln(out, "  上限        : なし")
	} else {
		fmt.Fprintf(out, "  上限        : %d 通\n", info.Limit)
		fmt.Fprintf(out, "  使用（LINE）: %d 通（残り %d 通）\n", info.Usage, max(info.Limit-info.Usage, 0))
	}
	if u.Month == month {
		mode := u.Mode
		if mode == "" {
			mode = line.ModeNormal
		}
		fmt.Fprintf(out, "  使用（アプリの記録）: %d 通\n", u.Count)
		fmt.Fprintf(out, "  モード      : %s\n", modeLabel(mode))
		if !u.CheckedAt.IsZero() {
			fmt.Fprintf(out, "  最後に確認  : %s\n", u.CheckedAt.In(loc).Format("1/2 15:04"))
		}
	} else {
		fmt.Fprintln(out, "  アプリの記録: 今月はまだありません（常駐中のアプリが 1 時間以内に記録します）")
	}
	return nil
}

func modeLabel(m string) string {
	switch m {
	case line.ModeSaving:
		return "節約（いちばん短い締切前通知とトークン切れだけ）"
	case line.ModeStopped:
		return "停止（今月はもう送らない）"
	}
	return "通常"
}
