package app

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/notify/line"
	"github.com/molk7i/kadai-bot/internal/store"
)

type quotaStub struct{ info line.QuotaInfo }

func (q quotaStub) Quota(context.Context) (line.QuotaInfo, error) { return q.info, nil }

func TestShowQuota(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "state.json"))
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	var out bytes.Buffer
	ShowQuota(context.Background(), quotaStub{line.QuotaInfo{Limit: 200, Usage: 50}}, st, time.UTC, now, &out)
	if !strings.Contains(out.String(), "上限        : 200 通") || !strings.Contains(out.String(), "残り 150 通") || !strings.Contains(out.String(), "まだありません") {
		t.Errorf("out = %s", out.String())
	}
	st.Update(func(s *store.State) error {
		s.LineUsage = store.LineUsage{Month: "2026-11", Count: 52, Mode: line.ModeSaving, CheckedAt: now}
		return nil
	})
	out.Reset()
	ShowQuota(context.Background(), quotaStub{line.QuotaInfo{Limit: 200, Usage: 50}}, st, time.UTC, now, &out)
	if !strings.Contains(out.String(), "52 通") || !strings.Contains(out.String(), "節約") {
		t.Errorf("out = %s", out.String())
	}
}
