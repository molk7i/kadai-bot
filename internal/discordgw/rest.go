package discordgw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultAPIURL は Discord の REST API。
const DefaultAPIURL = "https://discord.com/api/v10"

// MaxContent はメッセージの文字数の上限。
const MaxContent = 2000

// REST はメッセージを送るための REST API クライアント。
type REST struct {
	Token   string
	BaseURL string
	HTTP    *http.Client
	Sleep   func(time.Duration)
}

// NewREST は既定の設定で作る。
func NewREST(token string) *REST {
	return &REST{Token: token, BaseURL: DefaultAPIURL, HTTP: &http.Client{Timeout: 15 * time.Second}, Sleep: time.Sleep}
}

// Send は channelID にメッセージを送り、送ったメッセージの ID を返す。
// mention に入れた利用者 ID だけをメンションとして扱う（@everyone などは無効）。replyTo を指定すると返信になる。
func (r *REST) Send(ctx context.Context, channelID, content, replyTo string, mention []string) (string, error) {
	if mention == nil {
		mention = []string{}
	}
	body := map[string]any{
		"content":          truncate(content, MaxContent),
		"allowed_mentions": map[string]any{"parse": []string{}, "users": mention, "replied_user": false},
	}
	if replyTo != "" {
		body["message_reference"] = map[string]any{"message_id": replyTo, "fail_if_not_exists": false}
	}
	b, _ := json.Marshal(body)
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.BaseURL+"/channels/"+channelID+"/messages", bytes.NewReader(b))
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bot "+r.Token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "DiscordBot (https://github.com/molk7i/kadai-bot, 1.0)")
		resp, err := r.HTTP.Do(req)
		if err != nil {
			return "", fmt.Errorf("Discord: %s", strings.ReplaceAll(err.Error(), r.Token, "***"))
		}
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		switch {
		case resp.StatusCode/100 == 2:
			var m struct {
				ID string `json:"id"`
			}
			json.Unmarshal(rb, &m)
			return m.ID, nil
		case resp.StatusCode == http.StatusTooManyRequests && attempt == 0:
			var v struct {
				RetryAfter float64 `json:"retry_after"`
			}
			json.Unmarshal(rb, &v)
			wait := time.Duration(v.RetryAfter * float64(time.Second))
			if wait <= 0 || wait > 30*time.Second {
				return "", fmt.Errorf("Discord: 送信が多すぎます（HTTP 429）")
			}
			r.Sleep(wait)
			continue
		case resp.StatusCode == http.StatusForbidden:
			return "", fmt.Errorf("Discord: HTTP 403（Bot にこのチャンネルでメッセージを送る権限がありません）")
		default:
			return "", fmt.Errorf("Discord: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rb)))
		}
	}
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
