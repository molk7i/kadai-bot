// Package store はアプリの状態（state.json）を保存・読み込みする。
// 形式は docs/03-specification.md の 8.1。
package store

import (
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
)

// Version は state.json の形式の版。
const Version = 1

// State はアプリの状態。
type State struct {
	Version int `json:"version"`

	// Sent は送り先（"discord" / "line"）ごとの送信済みの記録。キーは重複防止キー、値は送信日時。
	Sent map[string]map[string]time.Time `json:"sent"`

	// HopeCache は HOPE から最後に取得した課題（FR-01, FR-07）。
	HopeCache HopeCache `json:"hope_cache"`

	// HopeToken はトークンの状態（常駐側が書く）。
	HopeToken TokenState `json:"hope_token"`

	// TokenAlerted はトークン切れを通知済みか（FR-06）。
	TokenAlerted bool `json:"token_alerted"`

	// 新しい課題の検知（FR-04）
	KnownCourses map[int]bool    `json:"known_courses"`
	KnownItems   map[string]bool `json:"known_items"`
	LastScan     time.Time       `json:"last_scan,omitzero"`

	// HOPE のお知らせ（E-06）
	KnownForums      map[int]bool `json:"known_forums,omitempty"`
	KnownDiscussions map[int]bool `json:"known_discussions,omitempty"`
	ForumPosts       []ForumPost  `json:"forum_posts,omitempty"` // LINE の 1 日 1 回のまとめ用（3 日分）
	LastForumScan    time.Time    `json:"last_forum_scan,omitzero"`

	// Descriptions は課題の説明文（「詳細」コマンド用）。キーは assignid
	Descriptions map[int]Description `json:"descriptions,omitempty"`

	// Inferred は説明文から読み取った締切（FR-05）。キーは "assign:{assignid}"
	Inferred map[string]*Inferred `json:"inferred,omitempty"`
	// InferredSeq は推定締切に付ける番号（「推定削除 3」で使う）の最後の値
	InferredSeq int `json:"inferred_seq,omitempty"`

	// リマインド（FR-41）
	Reminders   []Reminder               `json:"reminders,omitempty"`
	ReminderSeq int                      `json:"reminder_seq,omitempty"`
	Fired       map[string]FiredReminder `json:"fired,omitempty"` // 通知したメッセージ ID → 内容（スヌーズ用）

	// LINE（M3 で使う）
	LinePending *LinePending `json:"line_pending,omitempty"`
	LineUsage   LineUsage    `json:"line_usage"`
}

// ForumPost は通知したお知らせ（LINE のまとめ用）。
type ForumPost struct {
	ID      int       `json:"id"`
	Course  string    `json:"course"`
	Subject string    `json:"subject"`
	Created time.Time `json:"created"`
}

// Description は課題の説明文（HTML を外した文章）。
type Description struct {
	Name   string `json:"name"`
	Course string `json:"course"`
	URL    string `json:"url"`
	Text   string `json:"text"`
}

// Reminder はリマインドの予約 1 件。
type Reminder struct {
	ID        int       `json:"id"`
	Source    string    `json:"source"` // "discord"（将来 "line"）
	UserID    string    `json:"user_id"`
	ChannelID string    `json:"channel_id"`
	Content   string    `json:"content"`
	At        time.Time `json:"at"`
	CreatedAt time.Time `json:"created_at"`
}

// FiredReminder は通知済みのリマインド（返信でスヌーズするために 3 日間残す）。
type FiredReminder struct {
	Reminder
	FiredAt time.Time `json:"fired_at"`
}

// Inferred は説明文から読み取った締切 1 件。
type Inferred struct {
	No         int       `json:"no"` // 表示用の番号
	AssignID   int       `json:"assign_id"`
	CMID       int       `json:"cmid"`
	Course     string    `json:"course"`
	Name       string    `json:"name"`
	URL        string    `json:"url"`
	Due        time.Time `json:"due"`
	HopeDue    time.Time `json:"hope_due,omitzero"` // HOPE にも締切があり、説明文のほうが早いとき
	Snippet    string    `json:"snippet,omitempty"`
	DetectedAt time.Time `json:"detected_at"`
	Removed    bool      `json:"removed,omitempty"` // 「推定削除」で取り消した
}

// HopeCache は HOPE から取得した課題の一覧。
type HopeCache struct {
	FetchedAt   time.Time         `json:"fetched_at,omitzero"`
	Assignments []hope.Assignment `json:"assignments"`
}

// TokenState はトークンについて常駐側が記録すること（FR-58）。
type TokenState struct {
	LastValidAt  time.Time `json:"last_valid_at,omitzero"` // 最後に有効と確認した日時
	ExpiredAt    time.Time `json:"expired_at,omitzero"`    // 失効を検知した日時
	LifetimeDays float64   `json:"lifetime_days,omitempty"`
}

// LinePending は送信中（再送待ち）の LINE の Push（FR-32）。
// 同じリトライキーと同じ内容で再送すれば、LINE 側で二重に届かない。
type LinePending struct {
	RetryKey  string        `json:"retry_key"`
	CreatedAt time.Time     `json:"created_at"`
	Items     []PendingItem `json:"items"`
}

// PendingItem は再送待ちの通知 1 件（notify.Notification の保存用の形）。
type PendingItem struct {
	Kind      string    `json:"kind"`
	Key       string    `json:"key"`
	Title     string    `json:"title"`
	Lines     []string  `json:"lines,omitempty"`
	Note      string    `json:"note,omitempty"`
	URL       string    `json:"url,omitempty"`
	Level     int       `json:"level"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
}

// LineUsage は当月の LINE の送信数（FR-33）。
type LineUsage struct {
	Month     string    `json:"month,omitempty"` // "2026-11"（この月の記録）
	Count     int       `json:"count"`           // アプリが数えた送信数
	APIUsage  int       `json:"api_usage"`       // LINE が返した当月の使用数
	Limit     int       `json:"limit,omitempty"` // 当月の上限（0 は不明、-1 は上限なし）
	CheckedAt time.Time `json:"checked_at,omitzero"`
	Exhausted bool      `json:"exhausted,omitempty"` // 上限で 429 が返った
	Mode      string    `json:"mode,omitempty"`      // "normal" / "saving" / "stopped"
	Notified  string    `json:"notified,omitempty"`  // Discord に知らせたモード
}

// New は空の状態を返す。
func New() *State {
	s := &State{Version: Version}
	s.ensure()
	return s
}

// ensure は nil の map を作る（古いファイルや手で編集したファイルへの備え）。
func (s *State) ensure() {
	if s.Sent == nil {
		s.Sent = map[string]map[string]time.Time{}
	}
	if s.KnownCourses == nil {
		s.KnownCourses = map[int]bool{}
	}
	if s.KnownItems == nil {
		s.KnownItems = map[string]bool{}
	}
	if s.Inferred == nil {
		s.Inferred = map[string]*Inferred{}
	}
	if s.KnownForums == nil {
		s.KnownForums = map[int]bool{}
	}
	if s.KnownDiscussions == nil {
		s.KnownDiscussions = map[int]bool{}
	}
	if s.Descriptions == nil {
		s.Descriptions = map[int]Description{}
	}
	if s.Fired == nil {
		s.Fired = map[string]FiredReminder{}
	}
}

// WasSent は dest に key を送信済みか。
func (s *State) WasSent(dest, key string) bool {
	_, ok := s.Sent[dest][key]
	return ok
}

// MarkSent は dest に key を送信済みとして記録する。
func (s *State) MarkSent(dest, key string, at time.Time) {
	if s.Sent[dest] == nil {
		s.Sent[dest] = map[string]time.Time{}
	}
	s.Sent[dest][key] = at
}

// SentRetention は送信済みの記録を残す期間。
const SentRetention = 14 * 24 * time.Hour

// Prune は古い送信済みの記録を消す。
func (s *State) Prune(now time.Time) {
	for dest, m := range s.Sent {
		for key, at := range m {
			if now.Sub(at) > SentRetention {
				delete(m, key)
			}
		}
		if len(m) == 0 {
			delete(s.Sent, dest)
		}
	}
}
