// Package notify は送り先に依存しない通知の形と、送り先への振り分け（ルーター）を定める。
// docs/03-specification.md の 4 章。
package notify

import (
	"context"
	"time"
)

// Level は通知の緊急度。Discord の色分けや、LINE のまとめ送信の並び順に使う。
type Level int

const (
	Low Level = iota
	Medium
	High
)

func (l Level) String() string {
	switch l {
	case High:
		return "高"
	case Medium:
		return "中"
	}
	return "低"
}

// 送り先の名前。
const (
	Discord = "discord"
	LINE    = "line"
)

// Notification は 1 件の通知（FR-16）。
type Notification struct {
	Kind      string    // 種類 ID（例: "deadline_1h"）。送り先の振り分けに使う
	Key       string    // 重複防止キー。送り先ごとに 1 回だけ送る
	Title     string    // 例: "⏰ 締切1時間前"
	Lines     []string  // 本文の行
	URL       string    // HOPE のリンク（無ければ空）
	Note      string    // 補足の長い文（説明文など）。送り先ごとに長さを変えて付ける（Discord 約 300 字・LINE 約 100 字）
	Level     Level     //
	ExpiresAt time.Time // これを過ぎたら送らない（ゼロ値は無期限）

	// AlsoMark は、この通知を送ったときに一緒に送信済みにするキー（FR-11：1 時間前を送ったら 24 時間前も送信済みに）。
	AlsoMark []string
	// OnlyTo が空でなければ、設定に関係なくこの送り先にだけ送る（例: LINE の通数の警告は Discord だけ）。
	OnlyTo string
	// NotTo の送り先には送らない（例: お知らせのまとめは、新着ごとに送っている Discord には送らない）。
	NotTo string
}

// Expired は now の時点で有効期限を過ぎているか。
func (n Notification) Expired(now time.Time) bool {
	return !n.ExpiresAt.IsZero() && !now.Before(n.ExpiresAt)
}

// Sender は 1 つの送り先。
type Sender interface {
	// Name は送り先の名前（Discord / LINE）。
	Name() string
	// Send は通知を送り、送れた通知の Key を返す。途中で失敗したら、それまでに送れた Key とエラーを返す。
	Send(ctx context.Context, ns []Notification) (sent []string, err error)
}
