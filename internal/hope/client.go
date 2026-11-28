// Package hope は HOPE（Moodle）の Web サービス（REST）を呼び出す。
// 呼ぶのは読み取り系の API だけ（NFR-SEC-05）。
package hope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	// ErrInvalidToken はトークンが無効・期限切れのとき。
	ErrInvalidToken = errors.New("HOPE のトークンが無効です")
	// ErrNoToken はトークンがまだ設定されていないとき。
	ErrNoToken = errors.New("HOPE のトークンが設定されていません（kadai-bot token で設定してください）")
)

// TokenFunc は呼び出しのたびにトークンを返す。ファイルから読み直せるよう関数にしている（FR-56）。
type TokenFunc func() (string, error)

// StaticToken は固定のトークンを返す TokenFunc。
func StaticToken(t string) TokenFunc { return func() (string, error) { return t, nil } }

// Client は HOPE の API クライアント。
type Client struct {
	BaseURL string // 例: https://hope.fun.ac.jp
	Token   TokenFunc
	HTTP    *http.Client
}

// New は既定のタイムアウト付きのクライアントを作る。
func New(baseURL string, token TokenFunc) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// APIError は HOPE が返したエラー（トークン以外）。
type APIError struct {
	Function  string
	ErrorCode string
	Message   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: %s (%s)", e.Function, e.Message, e.ErrorCode)
}

const maxBody = 10 << 20

// call は wsfunction を呼び、結果を out に入れる。
func (c *Client) call(ctx context.Context, fn string, params url.Values, out any) error {
	token, err := c.Token()
	if err != nil {
		return fmt.Errorf("%s: トークンを読めません: %w", fn, err)
	}
	if token == "" {
		return ErrNoToken
	}
	form := url.Values{}
	for k, v := range params {
		form[k] = v
	}
	form.Set("wstoken", token)
	form.Set("wsfunction", fn)
	form.Set("moodlewsrestformat", "json")

	// トークンが URL やログに出ないよう、POST の本文で送る（NFR-SEC-03）
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.BaseURL+"/webservice/rest/server.php", strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("%s: %w", fn, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", fn, redact(err, token))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("%s: %w", fn, redact(err, token))
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", fn, resp.StatusCode)
	}

	// エラーのときは {"exception": ..., "errorcode": ..., "message": ...} が返る
	var me struct {
		Exception string `json:"exception"`
		ErrorCode string `json:"errorcode"`
		Message   string `json:"message"`
	}
	if json.Unmarshal(body, &me) == nil && me.Exception != "" {
		switch me.ErrorCode {
		case "invalidtoken", "accessexception":
			return fmt.Errorf("%w（%s）", ErrInvalidToken, me.ErrorCode)
		}
		return &APIError{Function: fn, ErrorCode: me.ErrorCode, Message: strings.ReplaceAll(me.Message, token, "***")}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s: 応答を読み取れません: %w", fn, err)
	}
	return nil
}

// redact はエラー文中のトークンを伏せる。
func redact(err error, token string) error {
	if token == "" || !strings.Contains(err.Error(), token) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "***"))
}

// SiteInfo はログイン中のユーザー。
type SiteInfo struct {
	UserID   int    `json:"userid"`
	FullName string `json:"fullname"`
	SiteName string `json:"sitename"`
}

// SiteInfo はトークンの持ち主を返す。トークンが有効かの確認にも使う。
func (c *Client) SiteInfo(ctx context.Context) (*SiteInfo, error) {
	var si SiteInfo
	if err := c.call(ctx, "core_webservice_get_site_info", nil, &si); err != nil {
		return nil, err
	}
	if si.UserID == 0 {
		return nil, errors.New("core_webservice_get_site_info: ユーザー ID を取得できません")
	}
	return &si, nil
}
