package line

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

const (
	testToken = "secret-channel-token"
	testTo    = "U0123456789abcdef0123456789abcdef"
)

type call struct {
	Auth, RetryKey string
	To             string
	Messages       []TextMessage
}

type fakeLINE struct {
	responses []struct {
		status int
		body   string
	}
	calls []call
}

func (f *fakeLINE) respond(status int, body string) {
	f.responses = append(f.responses, struct {
		status int
		body   string
	}{status, body})
}

func (f *fakeLINE) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v2/bot/message/push" || r.Method != http.MethodPost {
		w.WriteHeader(404)
		return
	}
	b, _ := io.ReadAll(r.Body)
	var body struct {
		To       string        `json:"to"`
		Messages []TextMessage `json:"messages"`
	}
	json.Unmarshal(b, &body)
	f.calls = append(f.calls, call{Auth: r.Header.Get("Authorization"), RetryKey: r.Header.Get("X-Line-Retry-Key"), To: body.To, Messages: body.Messages})
	status, resp := 200, "{}"
	if len(f.responses) > 0 {
		status, resp = f.responses[0].status, f.responses[0].body
		f.responses = f.responses[1:]
	}
	w.WriteHeader(status)
	io.WriteString(w, resp)
}

type env struct {
	s      *Sender
	f      *fakeLINE
	now    *time.Time
	pushes *int
}

func newEnv(t *testing.T) env {
	f := &fakeLINE{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 22, 59, 0, 0, time.UTC)
	c := NewClient(testToken)
	c.BaseURL = srv.URL
	n := 0
	pushes := 0
	s := &Sender{Client: c, To: testTo, Store: st, Now: func() time.Time { return now },
		NewKey: func() string { n++; return fmt.Sprintf("key-%d", n) },
		OnPush: func(time.Time) { pushes++ }}
	return env{s: s, f: f, now: &now, pushes: &pushes}
}

func note(key string, level notify.Level) notify.Notification {
	return notify.Notification{Kind: "deadline_1h", Key: key, Title: "⏰ 締切1時間前", Lines: []string{"課題 " + key}, URL: "https://hope/" + key, Level: level}
}

func (e env) pending() *store.LinePending {
	var p *store.LinePending
	e.s.Store.View(func(s *store.State) { p = s.LinePending })
	return p
}

func TestSendBatchesIntoOnePush(t *testing.T) {
	e := newEnv(t)
	sent, err := e.s.Send(context.Background(), []notify.Notification{note("a", notify.Low), note("b", notify.High)})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sent, []string{"a", "b"}) || len(e.f.calls) != 1 || *e.pushes != 1 {
		t.Fatalf("1 回の Push: sent=%v calls=%d pushes=%d", sent, len(e.f.calls), *e.pushes)
	}
	c := e.f.calls[0]
	if c.Auth != "Bearer "+testToken || c.To != testTo || c.RetryKey != "key-1" {
		t.Errorf("headers/to: %+v", c)
	}
	if len(c.Messages) != 2 || c.Messages[0].Text != "⏰ 締切1時間前\n課題 b\nhttps://hope/b" {
		t.Errorf("緊急度の高い順: %q", c.Messages)
	}
	if e.pending() != nil {
		t.Error("成功したら再送待ちは消す")
	}
}

func TestMessagesOverFive(t *testing.T) {
	var ns []notify.Notification
	for i := 0; i < 7; i++ {
		ns = append(ns, note(fmt.Sprint(i), notify.Medium))
	}
	ns[6].Level = notify.High
	msgs := Messages(ns)
	if len(msgs) != MaxMessages {
		t.Fatalf("5 吹き出しまで: %d", len(msgs))
	}
	if !strings.Contains(msgs[0].Text, "課題 6") {
		t.Errorf("緊急度の高いものが先頭: %q", msgs[0].Text)
	}
	if !strings.HasPrefix(msgs[4].Text, "ほか 3 件") || !strings.Contains(msgs[4].Text, "課題 5") {
		t.Errorf("残りは 5 件目にまとめる: %q", msgs[4].Text)
	}
}

func TestTruncate(t *testing.T) {
	long := note("x", 0)
	long.Lines = []string{strings.Repeat("あ", 6000)}
	m := Messages([]notify.Notification{long})
	if n := utf8.RuneCountInString(m[0].Text); n != MaxText {
		t.Errorf("5000 文字まで: %d", n)
	}
}

func TestRetryableKeepsPendingAndResendsSameKey(t *testing.T) {
	e := newEnv(t)
	e.f.respond(500, `{"message":"Internal error"}`)
	sent, err := e.s.Send(context.Background(), []notify.Notification{note("a", 0)})
	if !errors.Is(err, ErrRetryable) || len(sent) != 0 {
		t.Fatalf("sent=%v err=%v", sent, err)
	}
	p := e.pending()
	if p == nil || p.RetryKey != "key-1" || len(p.Items) != 1 {
		t.Fatalf("再送待ちを保存: %+v", p)
	}
	// 次の呼び出し：同じ通知 + 新しい通知
	sent, err = e.s.Send(context.Background(), []notify.Notification{note("a", 0), note("b", 0)})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sent, []string{"a", "b"}) || len(e.f.calls) != 3 {
		t.Fatalf("sent=%v calls=%d", sent, len(e.f.calls))
	}
	if e.f.calls[1].RetryKey != "key-1" || len(e.f.calls[1].Messages) != 1 {
		t.Errorf("前回分は同じキー・同じ内容で再送: %+v", e.f.calls[1])
	}
	if e.f.calls[2].RetryKey != "key-2" || !strings.Contains(e.f.calls[2].Messages[0].Text, "課題 b") {
		t.Errorf("新しい分は新しいキー: %+v", e.f.calls[2])
	}
	if e.pending() != nil || *e.pushes != 2 {
		t.Errorf("pending=%+v pushes=%d", e.pending(), *e.pushes)
	}
}

func TestConflictMeansAlreadyAccepted(t *testing.T) {
	e := newEnv(t)
	e.f.respond(500, "")
	e.s.Send(context.Background(), []notify.Notification{note("a", 0)})
	e.f.respond(409, `{"message":"The retry key is already accepted"}`)
	sent, err := e.s.Send(context.Background(), []notify.Notification{note("a", 0)})
	if err != nil || !reflect.DeepEqual(sent, []string{"a"}) || e.pending() != nil {
		t.Errorf("409 は成功扱い: sent=%v err=%v", sent, err)
	}
}

func TestPermanentAndQuotaDropPending(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		want   error
	}{
		{400, `{"message":"The request body has 1 error(s)"}`, ErrPermanent},
		{401, `{"message":"Authentication failed"}`, ErrPermanent},
		{429, `{"message":"You have reached your monthly limit."}`, ErrQuota},
	} {
		e := newEnv(t)
		e.f.respond(tt.status, tt.body)
		_, err := e.s.Send(context.Background(), []notify.Notification{note("a", 0)})
		if !errors.Is(err, tt.want) {
			t.Errorf("%d: %v", tt.status, err)
		}
		if e.pending() != nil {
			t.Errorf("%d: 再送しても直らないので捨てる", tt.status)
		}
		if strings.Contains(err.Error(), testToken) {
			t.Error("トークンを出さない")
		}
	}
}

func TestRateLimitIsRetryable(t *testing.T) {
	e := newEnv(t)
	e.f.respond(429, `{"message":"Too many requests"}`)
	_, err := e.s.Send(context.Background(), []notify.Notification{note("a", 0)})
	if !errors.Is(err, ErrRetryable) || e.pending() == nil {
		t.Errorf("レート制限は再送: %v", err)
	}
}

func TestPendingExpiry(t *testing.T) {
	e := newEnv(t)
	n := note("a", 0)
	n.ExpiresAt = e.now.Add(10 * time.Minute)
	e.f.respond(500, "")
	e.s.Send(context.Background(), []notify.Notification{n})

	*e.now = e.now.Add(11 * time.Minute) // 締切を過ぎた
	sent, err := e.s.Send(context.Background(), nil)
	if err != nil || len(sent) != 0 || e.pending() != nil || len(e.f.calls) != 1 {
		t.Errorf("期限切れの再送待ちは送らずに捨てる: sent=%v err=%v calls=%d", sent, err, len(e.f.calls))
	}

	e.f.respond(500, "")
	e.s.Send(context.Background(), []notify.Notification{note("b", 0)})
	*e.now = e.now.Add(PendingTTL + time.Minute)
	e.s.Send(context.Background(), nil)
	if e.pending() != nil || len(e.f.calls) != 2 {
		t.Errorf("23 時間を超えた再送待ちは捨てる（リトライキーが無効になるため）: calls=%d", len(e.f.calls))
	}
}

func TestDirect(t *testing.T) {
	f := &fakeLINE{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := NewClient(testToken)
	c.BaseURL = srv.URL
	d := &Direct{Client: c, To: testTo}
	keys, err := d.Send(context.Background(), []notify.Notification{note("t", 0)})
	if err != nil || len(keys) != 1 || len(f.calls) != 1 || len(f.calls[0].RetryKey) != 36 {
		t.Errorf("keys=%v err=%v calls=%+v", keys, err, f.calls)
	}
}

func TestUUID(t *testing.T) {
	u := uuidV4()
	if len(u) != 36 || u[14] != '4' || !strings.ContainsAny(string(u[19]), "89ab") {
		t.Errorf("UUID v4 の形: %s", u)
	}
}

func TestNoteIsShortOnLINE(t *testing.T) {
	n := note("a", 0)
	n.Note = strings.Repeat("説", 400)
	txt := Text(n)
	if !strings.Contains(txt, "説説") || utf8.RuneCountInString(txt) > 200 {
		t.Errorf("LINE は短め（100 字）: %d 字", utf8.RuneCountInString(txt))
	}
}

func TestNoteSurvivesPending(t *testing.T) {
	e := newEnv(t)
	n := note("a", 0)
	n.Note = "説明"
	e.f.respond(500, "")
	e.s.Send(context.Background(), []notify.Notification{n})
	if p := e.pending(); p == nil || p.Items[0].Note != "説明" {
		t.Errorf("再送待ちにも説明を残す: %+v", p)
	}
}
