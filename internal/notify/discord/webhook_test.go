package discord

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/molk7i/kadai-bot/internal/notify"
)

type fakeDiscord struct {
	statuses []int // 順に返すステータス（尽きたら 204）
	header   http.Header
	body     string
	got      []payload
}

func (f *fakeDiscord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var p payload
	json.Unmarshal(b, &p)
	f.got = append(f.got, p)
	status := http.StatusNoContent
	if len(f.statuses) > 0 {
		status, f.statuses = f.statuses[0], f.statuses[1:]
	}
	for k, v := range f.header {
		w.Header()[k] = v
	}
	w.WriteHeader(status)
	io.WriteString(w, f.body)
}

func newTest(t *testing.T, f *fakeDiscord) (*Webhook, *[]time.Duration) {
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var slept []time.Duration
	w := New(srv.URL + "/api/webhooks/1/secret-token")
	w.Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	return w, &slept
}

func note(key string, level notify.Level) notify.Notification {
	return notify.Notification{Kind: "deadline_1h", Key: key, Title: "⏰ 締切1時間前",
		Lines: []string{"レポート課題3", "情報システム論"}, URL: "https://hope.fun.ac.jp/mod/assign/view.php?id=1", Level: level}
}

func TestSend(t *testing.T) {
	f := &fakeDiscord{}
	w, _ := newTest(t, f)
	sent, err := w.Send(context.Background(), []notify.Notification{note("a", notify.High), note("b", notify.Low)})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sent, []string{"a", "b"}) || len(f.got) != 2 {
		t.Fatalf("sent=%v 回数=%d", sent, len(f.got))
	}
	e := f.got[0].Embeds[0]
	if e.Title != "⏰ 締切1時間前" || e.Description != "レポート課題3\n情報システム論" ||
		e.URL != "https://hope.fun.ac.jp/mod/assign/view.php?id=1" || e.Color != colors[notify.High] {
		t.Errorf("embed = %+v", e)
	}
	if f.got[1].Embeds[0].Color != colors[notify.Low] {
		t.Error("緊急度で色が変わる")
	}
	if f.got[0].AllowedMentions.Parse == nil || len(f.got[0].AllowedMentions.Parse) != 0 {
		t.Error("メンションを無効にする")
	}
	if w.Name() != notify.Discord {
		t.Error(w.Name())
	}
}

func TestTruncate(t *testing.T) {
	long := strings.Repeat("あ", 5000)
	p := Payload(notify.Notification{Title: long, Lines: []string{long}}).(payload)
	if n := utf8.RuneCountInString(p.Embeds[0].Title); n != maxTitle {
		t.Errorf("タイトル %d 文字", n)
	}
	if n := utf8.RuneCountInString(p.Embeds[0].Description); n != maxDescription || !strings.HasSuffix(p.Embeds[0].Description, "…") {
		t.Errorf("本文 %d 文字", n)
	}
	if truncate("短い", 10) != "短い" {
		t.Error("短ければそのまま")
	}
}

func TestRateLimitRetriesOnce(t *testing.T) {
	f := &fakeDiscord{statuses: []int{429}, header: http.Header{"Retry-After": {"1.5"}}}
	w, slept := newTest(t, f)
	sent, err := w.Send(context.Background(), []notify.Notification{note("a", notify.High)})
	if err != nil || len(sent) != 1 {
		t.Fatalf("待ってから再送して成功: sent=%v err=%v", sent, err)
	}
	if !reflect.DeepEqual(*slept, []time.Duration{1500 * time.Millisecond}) {
		t.Errorf("待ち時間 = %v", *slept)
	}
}

func TestRateLimitFromBody(t *testing.T) {
	if d := retryAfter(http.Header{}, []byte(`{"retry_after": 2.25}`)); d != 2250*time.Millisecond {
		t.Errorf("本文の retry_after: %v", d)
	}
	if d := retryAfter(http.Header{}, nil); d != time.Second {
		t.Errorf("分からなければ 1 秒: %v", d)
	}
}

func TestRateLimitTooLongGivesUp(t *testing.T) {
	f := &fakeDiscord{statuses: []int{429}, header: http.Header{"Retry-After": {"120"}}}
	w, slept := newTest(t, f)
	_, err := w.Send(context.Background(), []notify.Notification{note("a", notify.High)})
	if err == nil || len(*slept) != 0 {
		t.Errorf("長すぎる待ちは諦める: err=%v slept=%v", err, *slept)
	}
}

func TestRateLimitTwiceFails(t *testing.T) {
	f := &fakeDiscord{statuses: []int{429, 429}}
	w, _ := newTest(t, f)
	if _, err := w.Send(context.Background(), []notify.Notification{note("a", notify.High)}); err == nil {
		t.Error("再送は 1 回まで")
	}
}

func TestStopsAtFirstFailure(t *testing.T) {
	f := &fakeDiscord{statuses: []int{204, 500}, body: `{"message":"oops"}`}
	w, _ := newTest(t, f)
	sent, err := w.Send(context.Background(), []notify.Notification{note("a", 0), note("b", 0), note("c", 0)})
	if !reflect.DeepEqual(sent, []string{"a"}) || err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("sent=%v err=%v", sent, err)
	}
	if len(f.got) != 2 {
		t.Errorf("失敗したら残りは送らない: %d 回", len(f.got))
	}
}

func TestNotFoundExplains(t *testing.T) {
	f := &fakeDiscord{statuses: []int{404}}
	w, _ := newTest(t, f)
	_, err := w.Send(context.Background(), []notify.Notification{note("a", 0)})
	if err == nil || !strings.Contains(err.Error(), "Webhook が削除されたか") {
		t.Errorf("err = %v", err)
	}
}

func TestErrorDoesNotLeakURL(t *testing.T) {
	w := New("http://127.0.0.1:1/api/webhooks/1/secret-token")
	_, err := w.Send(context.Background(), []notify.Notification{note("a", 0)})
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("Webhook URL を伏せる: %v", err)
	}
}

func TestContextCancelDuringWait(t *testing.T) {
	f := &fakeDiscord{statuses: []int{429}, header: http.Header{"Retry-After": {"5"}}}
	w, _ := newTest(t, f)
	w.Sleep = sleepCtx
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.Send(ctx, []notify.Notification{note("a", 0)}); !errors.Is(err, context.Canceled) {
		t.Errorf("止めたら待たずに終わる: %v", err)
	}
}

func TestNoteIsAppended(t *testing.T) {
	n := note("a", notify.Low)
	n.Note = strings.Repeat("説", 400)
	d := Payload(n).(payload).Embeds[0].Description
	if !strings.Contains(d, "情報システム論\n\n説説") || utf8.RuneCountInString(d) > 400 {
		t.Errorf("説明文の冒頭（300 字）を付ける: %d 字", utf8.RuneCountInString(d))
	}
}
