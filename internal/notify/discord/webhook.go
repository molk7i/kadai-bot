// Package discord は Discord の Webhook で通知を送る（FR-40）。
package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/molk7i/kadai-bot/internal/htmltext"
	"github.com/molk7i/kadai-bot/internal/notify"
)

// Discord の上限（https://discord.com/developers/docs/resources/message#embed-object-embed-limits）
const (
	maxTitle       = 256
	maxDescription = 4096
	// maxRetryWait より長く待てと言われたら、この回は諦めて次の取得で再送する
	maxRetryWait = 30 * time.Second
)

// 緊急度ごとの色
var colors = map[notify.Level]int{
	notify.High:   0xE5484D, // 赤
	notify.Medium: 0xF76B15, // オレンジ
	notify.Low:    0x0090FF, // 青
}

// Webhook は Discord の Webhook への送信部品。
type Webhook struct {
	URL  string
	HTTP *http.Client
	// Sleep は 429 のときの待ち時間（テストで差し替える）
	Sleep func(ctx context.Context, d time.Duration) error
}

// New は既定のタイムアウト付きで作る。
func New(url string) *Webhook {
	return &Webhook{URL: url, HTTP: &http.Client{Timeout: 15 * time.Second}, Sleep: sleepCtx}
}

// Name は送り先の名前。
func (w *Webhook) Name() string { return notify.Discord }

// Send は通知を 1 件ずつ Embed で送る。失敗したら、それまでに送れたキーとエラーを返す。
func (w *Webhook) Send(ctx context.Context, ns []notify.Notification) ([]string, error) {
	var sent []string
	for _, n := range ns {
		if err := w.post(ctx, Payload(n)); err != nil {
			return sent, err
		}
		sent = append(sent, n.Key)
	}
	return sent, nil
}

type payload struct {
	Embeds          []embed         `json:"embeds"`
	AllowedMentions allowedMentions `json:"allowed_mentions"`
}

type embed struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
	Color       int    `json:"color"`
}

type allowedMentions struct {
	Parse []string `json:"parse"`
}

// Payload は通知を Discord に送る形にする。
func Payload(n notify.Notification) any {
	return payload{
		Embeds: []embed{{
			Title:       truncate(n.Title, maxTitle),
			Description: truncate(description(n), maxDescription),
			URL:         n.URL,
			Color:       colors[n.Level],
		}},
		// 課題名などに @everyone が含まれていても、メンションとして扱わない
		AllowedMentions: allowedMentions{Parse: []string{}},
	}
}

func (w *Webhook) post(ctx context.Context, p any) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
		if err != nil {
			return errors.New("Discord: Webhook URL が正しくありません")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := w.HTTP.Do(req)
		if err != nil {
			return fmt.Errorf("Discord: %w", w.redact(err))
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()

		switch {
		case resp.StatusCode/100 == 2:
			return nil
		case resp.StatusCode == http.StatusTooManyRequests && attempt == 0:
			wait := retryAfter(resp.Header, b)
			if wait > maxRetryWait {
				return fmt.Errorf("Discord: 送信が多すぎます（%s 待つ必要があるため、次回に再送します）", wait.Round(time.Second))
			}
			if err := w.Sleep(ctx, wait); err != nil {
				return err
			}
			continue
		case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized:
			return fmt.Errorf("Discord: HTTP %d（Webhook が削除されたか、URL が間違っています）", resp.StatusCode)
		default:
			return fmt.Errorf("Discord: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
	}
}

// retryAfter は 429 のときに待つ時間。ヘッダー（秒）か本文の retry_after（秒）を使う。
func retryAfter(h http.Header, body []byte) time.Duration {
	if s := h.Get("Retry-After"); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return time.Duration(f * float64(time.Second))
		}
	}
	var v struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &v) == nil && v.RetryAfter > 0 {
		return time.Duration(v.RetryAfter * float64(time.Second))
	}
	return time.Second
}

// redact はエラー文から Webhook URL（トークンを含む）を伏せる。元のエラーは errors.Is で調べられるよう残す。
func (w *Webhook) redact(err error) error {
	if w.URL == "" || !strings.Contains(err.Error(), w.URL) {
		return err
	}
	return &redactedError{msg: strings.ReplaceAll(err.Error(), w.URL, "<DISCORD_WEBHOOK_URL>"), err: err}
}

type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// truncate は文字数（バイトではなく文字）で切り詰め、末尾を「…」にする。
func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// NoteLength は Discord に付ける補足（説明文など）の文字数。
const NoteLength = 300

func description(n notify.Notification) string {
	d := strings.Join(n.Lines, "\n")
	if n.Note != "" {
		d += "\n\n" + htmltext.Excerpt(n.Note, NoteLength)
	}
	return d
}
