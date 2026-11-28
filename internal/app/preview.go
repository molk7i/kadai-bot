package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/hope"
)

// PreviewHorizon は preview で表示する範囲。
const PreviewHorizon = 48 * time.Hour

// PreviewSource は preview に必要な HOPE の機能。
type PreviewSource interface {
	SiteInfo(ctx context.Context) (*hope.SiteInfo, error)
	Assignments(ctx context.Context, from, to time.Time, modules []string) ([]hope.Assignment, error)
}

// Preview は今後 48 時間の未提出の課題を表示する（FR-52）。
// 通知は送らず、状態ファイルにも書かない（常駐中のアプリと同時に動かしても安全）。
func Preview(ctx context.Context, src PreviewSource, modules []string, loc *time.Location, now time.Time, out io.Writer) error {
	si, err := src.SiteInfo(ctx)
	if err != nil {
		return explainHOPEError(err)
	}
	list, err := src.Assignments(ctx, now, now.Add(PreviewHorizon), modules)
	if err != nil {
		return explainHOPEError(err)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Due.Before(list[j].Due) })

	fmt.Fprintf(out, "%s さんの、今後 48 時間の未提出の課題: %d 件\n", si.FullName, len(list))
	for _, a := range list {
		fmt.Fprintf(out, "  %s  %s  [%s]（あと %s）\n",
			format.Due(a.Due, loc), a.Name, a.Course, format.Remaining(a.Due.Sub(now)))
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "  ありません 🎉")
	}
	return nil
}

// explainHOPEError はよくあるエラーに、次にすることを添える。
func explainHOPEError(err error) error {
	switch {
	case errors.Is(err, hope.ErrNoToken):
		return err // メッセージに次にすることが含まれている
	case errors.Is(err, hope.ErrInvalidToken):
		return fmt.Errorf("%w。kadai-bot token でトークンを取り直してください", err)
	}
	return fmt.Errorf("HOPE から取得できませんでした: %w", err)
}
