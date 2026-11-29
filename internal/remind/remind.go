// Package remind はリマインドの予約・一覧・変更・削除と、時刻になったときの通知を行う（FR-41）。
package remind

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/store"
)

// 上限
const (
	MaxPerUser    = 50
	MaxContent    = 200
	FiredKeep     = 3 * 24 * time.Hour // スヌーズできる期間
	LateNote      = 2 * time.Minute    // これ以上遅れたら「遅れて通知しています」と書く
	GiveUpAfter   = 24 * time.Hour     // 送れないまま 1 日たったら諦める
	DefaultSnooze = 10 * time.Minute
)

var (
	ErrNotFound = errors.New("その番号の予約はありません")
	ErrTooMany  = fmt.Errorf("予約は %d 件までです。「一覧」「削除 番号」で整理してください", MaxPerUser)
)

// Add は予約を追加する。
func Add(st *store.Store, r store.Reminder) (store.Reminder, error) {
	if r := []rune(r.Content); len(r) > MaxContent {
		return store.Reminder{}, fmt.Errorf("内容は %d 文字までにしてください", MaxContent)
	}
	err := st.Update(func(s *store.State) error {
		n := 0
		for _, x := range s.Reminders {
			if x.Source == r.Source && x.UserID == r.UserID {
				n++
			}
		}
		if n >= MaxPerUser {
			return ErrTooMany
		}
		s.ReminderSeq++
		r.ID = s.ReminderSeq
		s.Reminders = append(s.Reminders, r)
		return nil
	})
	return r, err
}

// List はその人の予約を時刻順に返す。
func List(st *store.Store, source, userID string) []store.Reminder {
	var out []store.Reminder
	st.View(func(s *store.State) {
		for _, r := range s.Reminders {
			if r.Source == source && r.UserID == userID {
				out = append(out, r)
			}
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// Delete はその人の予約を消す。
func Delete(st *store.Store, source, userID string, id int) (store.Reminder, error) {
	var removed store.Reminder
	err := st.Update(func(s *store.State) error {
		for i, r := range s.Reminders {
			if r.ID == id && r.Source == source && r.UserID == userID {
				removed = r
				s.Reminders = append(s.Reminders[:i], s.Reminders[i+1:]...)
				return nil
			}
		}
		return ErrNotFound
	})
	return removed, err
}

// Change はその人の予約の時刻を変える。
func Change(st *store.Store, source, userID string, id int, at time.Time) (store.Reminder, error) {
	var changed store.Reminder
	err := st.Update(func(s *store.State) error {
		for i, r := range s.Reminders {
			if r.ID == id && r.Source == source && r.UserID == userID {
				s.Reminders[i].At = at
				changed = s.Reminders[i]
				return nil
			}
		}
		return ErrNotFound
	})
	return changed, err
}

// Fired は通知したメッセージ ID から、元のリマインドを返す（スヌーズ用）。
func Fired(st *store.Store, messageID string) (store.FiredReminder, bool) {
	var f store.FiredReminder
	var ok bool
	st.View(func(s *store.State) { f, ok = s.Fired[messageID] })
	return f, ok
}

// Poster はリマインドを送り、送ったメッセージの ID を返す。
type Poster func(ctx context.Context, r store.Reminder, text string) (messageID string, err error)

// Dispatcher は時刻になったリマインドを送る（判定ループから毎分呼ぶ）。
type Dispatcher struct {
	Store    *store.Store
	Post     Poster
	Location *time.Location
	Now      func() time.Time
	Log      *slog.Logger
}

// Fire は時刻を過ぎた予約を送る。停止中に過ぎた予約は「遅れて通知しています」と付けて送る。
func (d *Dispatcher) Fire(ctx context.Context) {
	now := d.Now()
	var due []store.Reminder
	d.Store.View(func(s *store.State) {
		for _, r := range s.Reminders {
			if !r.At.After(now) {
				due = append(due, r)
			}
		}
	})
	sort.Slice(due, func(i, j int) bool { return due[i].At.Before(due[j].At) })

	for _, r := range due {
		text := "⏰ リマインド: " + r.Content
		if late := now.Sub(r.At); late >= LateNote {
			text += fmt.Sprintf("\n（予定は %s。遅れて通知しています）", format.Due(r.At, d.Location))
		}
		text += "\n（この通知に「10分後」「明日の9時」などと返信すると、もう一度リマインドします）"
		msgID, err := d.Post(ctx, r, text)
		if err != nil {
			if now.Sub(r.At) < GiveUpAfter {
				d.logger().Warn("リマインドを送れませんでした。次の分に再送します", "番号", r.ID, "err", err)
				continue
			}
			d.logger().Error("リマインドを 1 日送れなかったので諦めます", "番号", r.ID, "内容", r.Content, "err", err)
		}
		d.Store.Update(func(s *store.State) error {
			for i, x := range s.Reminders {
				if x.ID == r.ID {
					s.Reminders = append(s.Reminders[:i], s.Reminders[i+1:]...)
					break
				}
			}
			if msgID != "" {
				s.Fired[msgID] = store.FiredReminder{Reminder: r, FiredAt: now}
			}
			for id, f := range s.Fired {
				if now.Sub(f.FiredAt) > FiredKeep {
					delete(s.Fired, id)
				}
			}
			return nil
		})
	}
}

func (d *Dispatcher) logger() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}
