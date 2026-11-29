package line

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

// QuotaInfo は LINE が返す当月の上限と使用数。
type QuotaInfo struct {
	Limit int // -1 は上限なし
	Usage int
}

// Quota は当月の上限（/v2/bot/message/quota）と使用数（/consumption）を取得する。どちらも通数には数えない。
func (c *Client) Quota(ctx context.Context) (QuotaInfo, error) {
	var q struct {
		Type  string `json:"type"`
		Value int    `json:"value"`
	}
	if err := c.get(ctx, "/v2/bot/message/quota", &q); err != nil {
		return QuotaInfo{}, err
	}
	var u struct {
		TotalUsage int `json:"totalUsage"`
	}
	if err := c.get(ctx, "/v2/bot/message/quota/consumption", &u); err != nil {
		return QuotaInfo{}, err
	}
	info := QuotaInfo{Limit: q.Value, Usage: u.TotalUsage}
	if q.Type == "none" {
		info.Limit = -1
	}
	return info, nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("LINE: %s", c.redact(err.Error()))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("LINE: HTTP %d: %s", resp.StatusCode, c.redact(apiMessage(b)))
	}
	return json.Unmarshal(b, out)
}

// モード（docs/03-specification.md 5.4）
const (
	ModeNormal  = "normal"
	ModeSaving  = "saving"
	ModeStopped = "stopped"
)

// Budget は LINE の当月の送信数を管理し、残りに応じて送る種類を絞る（FR-33, FR-34）。
type Budget struct {
	Store  *store.Store
	Client interface {
		Quota(context.Context) (QuotaInfo, error)
	}
	Threshold int            // 残りがこれ以下で節約モード
	Essential []string       // 節約モードでも送る種類（いちばん短い締切前通知・トークン切れ）
	Location  *time.Location //
	Now       func() time.Time
}

// Refresh は LINE から上限と使用数を取得して、モードを更新する。
func (b *Budget) Refresh(ctx context.Context) error {
	info, err := b.Client.Quota(ctx)
	if err != nil {
		return err
	}
	now := b.Now()
	return b.Store.Update(func(s *store.State) error {
		u := b.current(s, now)
		u.Limit, u.APIUsage, u.CheckedAt = info.Limit, info.Usage, now
		u.Mode = b.mode(*u)
		return nil
	})
}

// RecordPush は Push が 1 回受理されたことを記録する（Sender.OnPush に渡す）。
func (b *Budget) RecordPush(now time.Time) {
	b.Store.Update(func(s *store.State) error {
		u := b.current(s, now)
		u.Count++
		u.Mode = b.mode(*u)
		return nil
	})
}

// MarkExhausted は上限による 429 を記録し、停止モードにする（Sender.OnQuota に渡す）。
func (b *Budget) MarkExhausted(now time.Time) {
	b.Store.Update(func(s *store.State) error {
		u := b.current(s, now)
		u.Exhausted = true
		u.Mode = ModeStopped
		return nil
	})
}

// Mode は今のモード。
func (b *Budget) Mode() string {
	now := b.Now()
	mode := ModeNormal
	b.Store.View(func(s *store.State) {
		if s.LineUsage.Month == b.month(now) && s.LineUsage.Mode != "" {
			mode = s.LineUsage.Mode
		}
	})
	return mode
}

// Filter は LINE_EVENTS にモードの制限を重ねたもの。
func (b *Budget) Filter(base notify.EventFilter) notify.EventFilter {
	return &budgetFilter{b: b, base: base}
}

type budgetFilter struct {
	b    *Budget
	base notify.EventFilter
}

func (f *budgetFilter) Has(kind string) bool {
	if !f.base.Has(kind) {
		return false
	}
	switch f.b.Mode() {
	case ModeStopped:
		return false
	case ModeSaving:
		for _, k := range f.b.Essential {
			if k == kind {
				return true
			}
		}
		return false
	}
	return true
}

// Notice はモードが変わっていれば Discord に送る通知を返し、知らせたことを記録する。
func (b *Budget) Notice() (notify.Notification, bool) {
	now := b.Now()
	var n notify.Notification
	var ok bool
	b.Store.Update(func(s *store.State) error {
		u := b.current(s, now)
		mode := u.Mode
		if mode == "" {
			mode = ModeNormal
		}
		if mode == u.Notified || (u.Notified == "" && mode == ModeNormal) {
			return nil
		}
		n, ok = quotaNotice(mode, *u, b.Essential, now), true
		u.Notified = mode
		return nil
	})
	return n, ok
}

// current は当月の記録を返す。月が替わっていればリセットする。
func (b *Budget) current(s *store.State, now time.Time) *store.LineUsage {
	m := b.month(now)
	if s.LineUsage.Month != m {
		// 先月が節約・停止だったなら、「再開しました」を知らせられるよう Notified は引き継ぐ
		s.LineUsage = store.LineUsage{Month: m, Mode: ModeNormal, Notified: s.LineUsage.Notified}
	}
	return &s.LineUsage
}

func (b *Budget) month(now time.Time) string { return now.In(b.Location).Format("2006-01") }

// mode は残り通数からモードを決める。上限が分からないあいだは通常。
func (b *Budget) mode(u store.LineUsage) string {
	if u.Exhausted {
		return ModeStopped
	}
	if u.Limit <= 0 { // 0 = まだ分からない、-1 = 上限なし
		return ModeNormal
	}
	used := max(u.Count, u.APIUsage)
	switch left := u.Limit - used; {
	case left <= 0:
		return ModeStopped
	case left <= b.Threshold:
		return ModeSaving
	}
	return ModeNormal
}

// Remaining は残り通数（上限が分からなければ -1）。
func Remaining(u store.LineUsage) int {
	if u.Limit <= 0 {
		return -1
	}
	return max(u.Limit-max(u.Count, u.APIUsage), 0)
}

func quotaNotice(mode string, u store.LineUsage, essential []string, now time.Time) notify.Notification {
	n := notify.Notification{
		Kind:   "line_quota",
		Key:    fmt.Sprintf("quota:%s:%s", mode, u.Month),
		OnlyTo: notify.Discord,
		Level:  notify.Medium,
	}
	left := Remaining(u)
	switch mode {
	case ModeSaving:
		n.Title = "📉 LINE の残り通数が少なくなりました（節約モード）"
		n.Lines = []string{fmt.Sprintf("今月の残り: %d 通（上限 %d 通）", left, u.Limit),
			fmt.Sprintf("月末まで LINE には次の通知だけを送ります: %v", essential),
			"Discord にはこれまで通りすべて送ります。"}
	case ModeStopped:
		n.Title = "⛔ LINE の今月の送信数が上限に達しました"
		n.Level = notify.High
		n.Lines = []string{"来月 1 日まで LINE には送りません。Discord にはこれまで通りすべて送ります。"}
	default:
		n.Title = "✅ LINE への通知を通常どおり再開しました"
		n.Level = notify.Low
		n.Lines = []string{"月が替わったか、上限が増えました。"}
	}
	return n
}
