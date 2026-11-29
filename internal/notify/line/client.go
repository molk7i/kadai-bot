// Package line は LINE の Messaging API（Push）で通知を送る（FR-30〜32）。
package line

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultBaseURL は Messaging API の URL。
const DefaultBaseURL = "https://api.line.me"

// MaxMessages は 1 回の Push に入れられる吹き出しの数。
const MaxMessages = 5

// MaxText は 1 吹き出しの文字数の上限。
const MaxText = 5000

// Client は Messaging API のクライアント。
type Client struct {
	BaseURL string
	Token   string // チャネルアクセストークン
	HTTP    *http.Client
}

// NewClient は既定のタイムアウト付きで作る。
func NewClient(token string) *Client {
	return &Client{BaseURL: DefaultBaseURL, Token: token, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// エラーの種類。送信側はこれで「再送するか」を決める。
var (
	// ErrRetryable は一時的な失敗（5xx、タイムアウト、レート制限）。同じリトライキーで再送する。
	ErrRetryable = errors.New("一時的に送れませんでした")
	// ErrQuota は月の送信数の上限に達した。今月はもう送れない。
	ErrQuota = errors.New("今月の LINE の送信数が上限に達しました")
	// ErrPermanent は内容や設定の誤り（400 / 401 / 403 など）。再送しても直らない。
	ErrPermanent = errors.New("送信できない内容か設定です")
)

// APIError は LINE が返したエラー。
type APIError struct {
	Status  int
	Message string
	kind    error
}

func (e *APIError) Error() string {
	return fmt.Sprintf("LINE: HTTP %d: %s", e.Status, e.Message)
}

func (e *APIError) Unwrap() error { return e.kind }

// TextMessage は吹き出し 1 つ。
type TextMessage struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Push は to にメッセージを送る。retryKey（UUID）を付けると、同じキーの再送は LINE 側で 1 回分として扱われる。
// 409（同じキーで受理済み）は成功として扱う。
func (c *Client) Push(ctx context.Context, to, retryKey string, msgs []TextMessage) error {
	body, err := json.Marshal(map[string]any{"to": to, "messages": msgs})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v2/bot/message/push", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if retryKey != "" {
		req.Header.Set("X-Line-Retry-Key", retryKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("LINE: %w: %s", ErrRetryable, c.redact(err.Error()))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusConflict {
		return nil
	}
	msg := apiMessage(b)
	ae := &APIError{Status: resp.StatusCode, Message: c.redact(msg)}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests && strings.Contains(strings.ToLower(msg), "monthly limit"):
		ae.kind = ErrQuota
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		ae.kind = ErrRetryable
	default:
		ae.kind = ErrPermanent
	}
	return ae
}

// apiMessage は {"message": "..."} を取り出す。
func apiMessage(b []byte) string {
	var v struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &v) == nil && v.Message != "" {
		return v.Message
	}
	return strings.TrimSpace(string(b))
}

func (c *Client) redact(s string) string {
	if c.Token == "" {
		return s
	}
	return strings.ReplaceAll(s, c.Token, "***")
}
