package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
)

type fakePreview struct {
	list     []hope.Assignment
	siErr    error
	from, to time.Time
}

func (f *fakePreview) SiteInfo(context.Context) (*hope.SiteInfo, error) {
	if f.siErr != nil {
		return nil, f.siErr
	}
	return &hope.SiteInfo{UserID: 1, FullName: "未来 太郎"}, nil
}

func (f *fakePreview) Assignments(_ context.Context, from, to time.Time, _ []string) ([]hope.Assignment, error) {
	f.from, f.to = from, to
	return f.list, nil
}

var jst = time.FixedZone("JST", 9*3600)

func TestPreview(t *testing.T) {
	now := time.Date(2026, 11, 28, 20, 0, 0, 0, jst)
	src := &fakePreview{list: []hope.Assignment{
		{Name: "プログラミング演習5", Course: "プログラミング基礎", Due: time.Date(2026, 11, 30, 0, 0, 0, 0, jst)},
		{Name: "レポート課題3", Course: "情報システム論", Due: time.Date(2026, 11, 28, 23, 59, 0, 0, jst)},
	}}
	var out bytes.Buffer
	if err := Preview(context.Background(), src, []string{"assign"}, jst, now, &out); err != nil {
		t.Fatal(err)
	}
	if src.to.Sub(src.from) != PreviewHorizon {
		t.Errorf("48 時間分を取得: %s", src.to.Sub(src.from))
	}
	want := `未来 太郎 さんの、今後 48 時間の未提出の課題: 2 件
  11/28(土) 23:59  レポート課題3  [情報システム論]（あと 3時間59分）
  11/29(日) 24:00  プログラミング演習5  [プログラミング基礎]（あと 1日4時間）
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestPreviewEmpty(t *testing.T) {
	var out bytes.Buffer
	Preview(context.Background(), &fakePreview{}, nil, jst, time.Now(), &out)
	if !strings.Contains(out.String(), "0 件") || !strings.Contains(out.String(), "ありません") {
		t.Errorf("got %s", out.String())
	}
}

func TestPreviewErrors(t *testing.T) {
	tests := map[error]string{
		hope.ErrNoToken:               "kadai-bot token",
		hope.ErrInvalidToken:          "取り直して",
		errors.New("network is down"): "HOPE から取得できませんでした",
	}
	for in, want := range tests {
		err := Preview(context.Background(), &fakePreview{siErr: in}, nil, jst, time.Now(), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) || !errors.Is(err, in) {
			t.Errorf("%v → %v（%q を含むはず）", in, err, want)
		}
	}
}
