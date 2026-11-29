package line

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/molk7i/kadai-bot/internal/htmltext"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

// PendingTTL を過ぎた再送待ちは捨てる（LINE のリトライキーの有効期間は 24 時間）。
const PendingTTL = 23 * time.Hour

// Sender は LINE への送信部品（notify.Sender を満たす）。
//
// 1 回の呼び出しで渡された通知を、1 回の Push（最大 5 吹き出し）にまとめて送る（FR-31）。
// 送る前に内容とリトライキーを状態ファイルに保存し、失敗したら次の呼び出しで同じキー・同じ内容で再送する（FR-32）。
type Sender struct {
	Client *Client
	To     string
	Store  *store.Store
	Now    func() time.Time
	NewKey func() string // テストで差し替える。nil なら UUID v4

	// OnPush は Push が受理されたときに呼ばれる（送信数を数える）。
	OnPush func(now time.Time)
	// OnQuota は月の上限で断られたときに呼ばれる（停止モードにする）。
	OnQuota func(now time.Time)
}

// Name は送り先の名前。
func (s *Sender) Name() string { return notify.LINE }

// Send は通知をまとめて送り、送れたキーを返す。
func (s *Sender) Send(ctx context.Context, ns []notify.Notification) ([]string, error) {
	now := s.Now()
	var sent []string

	// 1. 前回送れなかった分があれば、同じキー・同じ内容で先に送る
	keys, handled, err := s.resendPending(ctx, now)
	sent = append(sent, keys...)
	if err != nil {
		return sent, err
	}

	// 2. 残りを新しい Push で送る
	var rest []notify.Notification
	for _, n := range ns {
		if !handled[n.Key] {
			rest = append(rest, n)
		}
	}
	if len(rest) == 0 {
		return sent, nil
	}
	key := s.newKey()
	if err := s.Store.Update(func(st *store.State) error {
		st.LinePending = &store.LinePending{RetryKey: key, CreatedAt: now, Items: toItems(rest)}
		return nil
	}); err != nil {
		return sent, fmt.Errorf("LINE: 送信前の保存に失敗しました: %w", err)
	}
	if err := s.push(ctx, key, rest, now); err != nil {
		return sent, err
	}
	for _, n := range rest {
		sent = append(sent, n.Key)
	}
	return sent, nil
}

// resendPending は再送待ちを送る。handled は今回の呼び出しで扱った（送れた・捨てた）キー。
func (s *Sender) resendPending(ctx context.Context, now time.Time) (sent []string, handled map[string]bool, err error) {
	handled = map[string]bool{}
	var p *store.LinePending
	s.Store.View(func(st *store.State) { p = st.LinePending })
	if p == nil {
		return nil, handled, nil
	}
	var items []notify.Notification
	if now.Sub(p.CreatedAt) <= PendingTTL {
		for _, n := range fromItems(p.Items) {
			if !n.Expired(now) {
				items = append(items, n)
			}
		}
	}
	if len(items) == 0 {
		return nil, handled, s.clearPending()
	}
	if err := s.push(ctx, p.RetryKey, items, now); err != nil {
		return nil, handled, err
	}
	for _, n := range items {
		sent = append(sent, n.Key)
		handled[n.Key] = true
	}
	return sent, handled, nil
}

// push は Push を呼び、結果に応じて再送待ちを消すか残す。
func (s *Sender) push(ctx context.Context, key string, ns []notify.Notification, now time.Time) error {
	err := s.Client.Push(ctx, s.To, key, Messages(ns))
	switch {
	case err == nil:
		if s.OnPush != nil {
			s.OnPush(now)
		}
		return s.clearPending()
	case errors.Is(err, ErrRetryable), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err // 再送待ちを残す（次の呼び出しで同じキーで再送）
	default:
		if errors.Is(err, ErrQuota) && s.OnQuota != nil {
			s.OnQuota(now)
		}
		// 上限・内容の誤りは、再送しても直らないので捨てる
		if cerr := s.clearPending(); cerr != nil {
			return errors.Join(err, cerr)
		}
		return err
	}
}

func (s *Sender) clearPending() error {
	return s.Store.Update(func(st *store.State) error { st.LinePending = nil; return nil })
}

func (s *Sender) newKey() string {
	if s.NewKey != nil {
		return s.NewKey()
	}
	return uuidV4()
}

// Messages は通知を吹き出しにする。5 件を超えたら、緊急度の高い順に 4 件をそのまま、残りを 5 件目にまとめる。
func Messages(ns []notify.Notification) []TextMessage {
	sorted := append([]notify.Notification(nil), ns...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Level > sorted[j].Level })

	var msgs []TextMessage
	if len(sorted) <= MaxMessages {
		for _, n := range sorted {
			msgs = append(msgs, TextMessage{Type: "text", Text: truncate(Text(n))})
		}
		return msgs
	}
	for _, n := range sorted[:MaxMessages-1] {
		msgs = append(msgs, TextMessage{Type: "text", Text: truncate(Text(n))})
	}
	rest := sorted[MaxMessages-1:]
	parts := []string{fmt.Sprintf("ほか %d 件", len(rest))}
	for _, n := range rest {
		parts = append(parts, "", Text(n))
	}
	msgs = append(msgs, TextMessage{Type: "text", Text: truncate(strings.Join(parts, "\n"))})
	return msgs
}

// NoteLength は LINE に付ける補足（説明文など）の文字数。吹き出しが長くなりすぎないよう短め。
const NoteLength = 100

// Text は通知 1 件の本文（タイトル・本文・URL を改行でつなぐ）。
func Text(n notify.Notification) string {
	lines := append([]string{n.Title}, n.Lines...)
	if n.Note != "" {
		lines = append(lines, htmltext.Excerpt(n.Note, NoteLength))
	}
	if n.URL != "" {
		lines = append(lines, n.URL)
	}
	return strings.Join(lines, "\n")
}

func truncate(s string) string {
	if utf8.RuneCountInString(s) <= MaxText {
		return s
	}
	return string([]rune(s)[:MaxText-1]) + "…"
}

func toItems(ns []notify.Notification) []store.PendingItem {
	out := make([]store.PendingItem, 0, len(ns))
	for _, n := range ns {
		out = append(out, store.PendingItem{Kind: n.Kind, Key: n.Key, Title: n.Title, Lines: n.Lines, Note: n.Note, URL: n.URL, Level: int(n.Level), ExpiresAt: n.ExpiresAt})
	}
	return out
}

func fromItems(items []store.PendingItem) []notify.Notification {
	out := make([]notify.Notification, 0, len(items))
	for _, it := range items {
		out = append(out, notify.Notification{Kind: it.Kind, Key: it.Key, Title: it.Title, Lines: it.Lines, Note: it.Note, URL: it.URL, Level: notify.Level(it.Level), ExpiresAt: it.ExpiresAt})
	}
	return out
}

// uuidV4 は X-Line-Retry-Key に使う UUID を作る。
func uuidV4() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Direct は状態ファイルを使わずに 1 回だけ送る Sender（test コマンド用）。
// 常駐中のアプリと同時に動かしても、state.json に書き込まない。
type Direct struct {
	Client *Client
	To     string
}

// Name は送り先の名前。
func (d *Direct) Name() string { return notify.LINE }

// Send はまとめて 1 回送る。
func (d *Direct) Send(ctx context.Context, ns []notify.Notification) ([]string, error) {
	if err := d.Client.Push(ctx, d.To, uuidV4(), Messages(ns)); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(ns))
	for _, n := range ns {
		keys = append(keys, n.Key)
	}
	return keys, nil
}
