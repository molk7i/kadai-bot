package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/notify"
)

// TestNotice はテスト通知の中身。
func TestNotice(now time.Time, loc *time.Location) notify.Notification {
	return notify.Notification{
		Kind:  "test",
		Key:   "test:" + now.Format(time.RFC3339Nano),
		Title: "🧪 kadai-bot のテスト通知",
		Lines: []string{
			"この通知が見えていれば、送り先の設定は正しいです。",
			"送信日時: " + format.Due(now, loc),
		},
		Level: notify.Low,
	}
}

// SendTest は指定した送り先にテスト通知を送る（FR-51）。状態ファイルには記録しない。
// target は "discord" / "line" / "all"。
func SendTest(ctx context.Context, senders []notify.Sender, target string, now time.Time, loc *time.Location, out io.Writer) error {
	switch target {
	case "", "all", notify.Discord, notify.LINE:
	default:
		return fmt.Errorf("test: 送り先は discord / line / all のどれかにしてください（%q）", target)
	}
	n := TestNotice(now, loc)
	sent := 0
	var errs []error
	for _, s := range senders {
		if target != "" && target != "all" && s.Name() != target {
			continue
		}
		if _, err := s.Send(ctx, []notify.Notification{n}); err != nil {
			fmt.Fprintf(out, "✗ %s: 送れませんでした: %v\n", s.Name(), err)
			errs = append(errs, err)
			continue
		}
		fmt.Fprintf(out, "✓ %s: テスト通知を送りました。届いているか確認してください。\n", s.Name())
		sent++
	}
	if sent == 0 && len(errs) == 0 {
		if target == "" || target == "all" {
			return errors.New("送り先が設定されていません（DISCORD_WEBHOOK_URL などを .env に設定してください）")
		}
		return fmt.Errorf("%s は設定されていません", target)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d か所に送れませんでした（理由は上の ✗ の行）", len(errs))
	}
	return nil
}
