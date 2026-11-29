package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/notify"
)

type namedSender struct {
	name string
	err  error
	got  []notify.Notification
}

func (s *namedSender) Name() string { return s.name }
func (s *namedSender) Send(_ context.Context, ns []notify.Notification) ([]string, error) {
	if s.err != nil {
		return nil, s.err
	}
	s.got = append(s.got, ns...)
	return []string{ns[0].Key}, nil
}

func TestSendTest(t *testing.T) {
	now := time.Date(2026, 11, 29, 14, 5, 0, 0, time.UTC)
	d := &namedSender{name: notify.Discord}
	l := &namedSender{name: notify.LINE}
	var out bytes.Buffer

	if err := SendTest(context.Background(), []notify.Sender{d, l}, "all", now, time.UTC, &out); err != nil {
		t.Fatal(err)
	}
	if len(d.got) != 1 || len(l.got) != 1 || !strings.Contains(d.got[0].Title, "テスト通知") {
		t.Errorf("両方に送る: d=%v l=%v", d.got, l.got)
	}
	if !strings.Contains(out.String(), "✓ discord") || !strings.Contains(out.String(), "✓ line") {
		t.Errorf("out = %s", out.String())
	}

	d.got, l.got = nil, nil
	SendTest(context.Background(), []notify.Sender{d, l}, "discord", now, time.UTC, &out)
	if len(d.got) != 1 || len(l.got) != 0 {
		t.Error("discord だけに送る")
	}
}

func TestSendTestErrors(t *testing.T) {
	now := time.Now()
	var out bytes.Buffer
	if err := SendTest(context.Background(), nil, "all", now, time.UTC, &out); err == nil || !strings.Contains(err.Error(), "設定されていません") {
		t.Errorf("送り先なし: %v", err)
	}
	if err := SendTest(context.Background(), []notify.Sender{&namedSender{name: notify.Discord}}, "line", now, time.UTC, &out); err == nil || !strings.Contains(err.Error(), "line は設定されていません") {
		t.Errorf("LINE なし: %v", err)
	}
	if err := SendTest(context.Background(), nil, "slack", now, time.UTC, &out); err == nil {
		t.Error("不明な送り先")
	}
	bad := &namedSender{name: notify.Discord, err: errors.New("HTTP 404")}
	ok := &namedSender{name: notify.LINE}
	out.Reset()
	err := SendTest(context.Background(), []notify.Sender{bad, ok}, "all", now, time.UTC, &out)
	if err == nil || len(ok.got) != 1 || !strings.Contains(out.String(), "✗ discord") {
		t.Errorf("片方が失敗しても他方は送る: err=%v out=%s", err, out.String())
	}
}
