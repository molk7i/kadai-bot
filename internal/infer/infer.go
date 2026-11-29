package infer

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/store"
)

// KeepAfterDue は締切を過ぎた推定締切を残す期間。
const KeepAfterDue = 2 * 24 * time.Hour

// Inferrer は課題の一覧から推定締切を更新する。
type Inferrer struct {
	Store    *store.Store
	SiteURL  string
	Location *time.Location
	Now      func() time.Time
}

// Update は課題の一覧（新しい課題の検知で取ったもの）から推定締切を更新し、
// 新しく読み取った締切の通知（Discord だけ）を返す。quiet なら記録だけして通知しない（初回など）。
//
//   - HOPE に締切が無い課題：説明文の締切を登録する
//   - HOPE に締切がある課題：説明文の締切が早ければ、早いほうも登録する。そうでなければ HOPE を優先して消す
func (in *Inferrer) Update(list []hope.CourseAssignment, quiet bool) ([]notify.Notification, error) {
	now := in.Now()
	var ns []notify.Notification
	err := in.Store.Update(func(s *store.State) error {
		seen := map[string]bool{}
		for _, a := range list {
			key := "assign:" + strconv.Itoa(a.ID)
			seen[key] = true
			base := a.ModifiedAt
			if base.IsZero() {
				base = now
			}
			r := Parse(a.Intro+" "+a.Name, base, in.Location)
			old := s.Inferred[key]

			var due time.Time
			if r.Deadline != nil {
				due = r.Deadline.At
			}
			hopeDue := time.Time{}
			if !a.Due.IsZero() {
				if due.IsZero() || !due.Before(a.Due) {
					due = time.Time{} // HOPE の締切を優先
				} else {
					hopeDue = a.Due
				}
			}
			if due.IsZero() || !due.After(now) {
				if old != nil && !old.Removed && (due.IsZero() || now.Sub(old.Due) > KeepAfterDue) {
					delete(s.Inferred, key)
				}
				continue
			}
			if old != nil && (old.Removed || (old.Due.Equal(due) && old.HopeDue.Equal(hopeDue))) {
				continue // 取り消し済み・変化なし
			}
			no := 0
			if old != nil {
				no = old.No
			} else {
				s.InferredSeq++
				no = s.InferredSeq
			}
			e := &store.Inferred{No: no, AssignID: a.ID, CMID: a.CMID, Course: a.Course, Name: a.Name,
				URL: a.URL(in.SiteURL), Due: due, HopeDue: hopeDue, Snippet: r.Deadline.Snippet, DetectedAt: now}
			s.Inferred[key] = e
			if !quiet {
				ns = append(ns, Notice(e, in.Location))
			}
		}
		// 一覧に無くなった課題（科目の終了など）の推定は、締切を過ぎてしばらくしたら消す
		for key, e := range s.Inferred {
			if !seen[key] && now.Sub(e.Due) > KeepAfterDue {
				delete(s.Inferred, key)
			}
		}
		return nil
	})
	return ns, err
}

// Notice は「説明文から締切を読み取りました」の通知（Discord だけ。取り消しは Discord の Bot で行うため）。
func Notice(e *store.Inferred, loc *time.Location) notify.Notification {
	title := "🔎 説明文から締切を読み取りました"
	lines := []string{e.Name, e.Course, "推定の締切: " + format.Due(e.Due, loc)}
	level := notify.Medium
	if !e.HopeDue.IsZero() {
		title = "⚠️ 説明文の締切が HOPE の締切より早くなっています"
		lines = append(lines, "HOPE の締切: "+format.Due(e.HopeDue, loc))
		level = notify.High
	}
	if e.Snippet != "" {
		lines = append(lines, "説明文: "+e.Snippet)
	}
	lines = append(lines, fmt.Sprintf("この締切でも通知します。読み間違いなら Discord で「推定削除 %d」と送ってください。", e.No))
	return notify.Notification{
		Kind:      "inferred",
		Key:       fmt.Sprintf("inferred:%d:%d", e.AssignID, e.Due.Unix()),
		Title:     title,
		Lines:     lines,
		URL:       e.URL,
		Level:     level,
		OnlyTo:    notify.Discord,
		ExpiresAt: e.Due,
	}
}

// AsAssignment は推定締切を、締切前通知・一覧で扱える形にする。EventID は HOPE と重ならないよう負の値。
func AsAssignment(e *store.Inferred) hope.Assignment {
	suffix := "（説明文から推定）"
	if !e.HopeDue.IsZero() {
		suffix = "（説明文の締切。HOPE より早い）"
	}
	return hope.Assignment{
		EventID: -e.AssignID, CMID: e.CMID, InstanceID: e.AssignID, Module: "assign",
		Name: e.Name + suffix, Course: e.Course, Due: e.Due, URL: e.URL,
	}
}

// Active は通知の対象にする推定締切（取り消していないもの）。
func Active(s *store.State) []hope.Assignment {
	var out []hope.Assignment
	for _, e := range s.Inferred {
		if !e.Removed {
			out = append(out, AsAssignment(e))
		}
	}
	return out
}

// Describe は新しい課題の通知に添える行（推定締切・候補）。
func Describe(a hope.CourseAssignment, now time.Time, loc *time.Location) []string {
	base := a.ModifiedAt
	if base.IsZero() {
		base = now
	}
	r := Parse(a.Intro+" "+a.Name, base, loc)
	if r.Deadline != nil {
		if a.Due.IsZero() {
			return []string{"説明文の締切（推定）: " + format.Due(r.Deadline.At, loc)}
		}
		if r.Deadline.At.Before(a.Due) {
			return []string{"⚠️ 説明文の締切のほうが早い: " + format.Due(r.Deadline.At, loc)}
		}
		return nil
	}
	if !a.Due.IsZero() || len(r.Candidates) == 0 {
		return nil
	}
	var parts []string
	for _, c := range r.Candidates {
		if len(parts) == 3 {
			break
		}
		if c.HasTime {
			parts = append(parts, format.Due(c.At, loc))
		} else {
			parts = append(parts, format.Due(c.At, loc)[:strings.Index(format.Due(c.At, loc), " ")]+"（時刻不明）")
		}
	}
	return []string{"締切の候補（説明文より・未確定）: " + strings.Join(parts, "、")}
}
