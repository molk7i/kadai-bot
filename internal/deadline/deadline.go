// Package deadline は締切前通知（24 時間前・1 時間前など）を作る（FR-10, FR-11）。
package deadline

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/molk7i/kadai-bot/internal/config"
	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/notify"
)

// Candidate は送る候補の締切前通知と、その元の課題。
type Candidate struct {
	Assignment   hope.Assignment
	Notification notify.Notification
}

// Plan は、残り時間が閾値を切った課題の通知を作る。
//
// 1 つの課題について、切った閾値のうち「いちばん短いもの」だけを作る。
// 例：残り 5 時間なら 24 時間前、残り 50 分なら 1 時間前（24 時間前は AlsoMark で送信済み扱い）。
// こうすると、停止明けなどで 24 時間前と 1 時間前が同時に届くことがない。
func Plan(list []hope.Assignment, thresholds []time.Duration, now time.Time, loc *time.Location) []Candidate {
	ths := append([]time.Duration(nil), thresholds...)
	sort.Slice(ths, func(i, j int) bool { return ths[i] > ths[j] }) // 長い順

	var out []Candidate
	for _, a := range list {
		remaining := a.Due.Sub(now)
		if remaining <= 0 {
			continue
		}
		hit := -1
		for i, th := range ths {
			if remaining <= th {
				hit = i // 長い順に見ていき、最後に当たったものがいちばん短い閾値
			}
		}
		if hit < 0 {
			continue
		}
		th := ths[hit]
		n := notify.Notification{
			Kind:      config.DeadlineKind(th),
			Key:       Key(a, th),
			Title:     fmt.Sprintf("%s 締切%s前", icon(th), label(th)),
			Lines:     []string{a.Name, a.Course, fmt.Sprintf("締切: %s（あと %s）", format.Due(a.Due, loc), format.Remaining(remaining))},
			URL:       a.URL,
			Level:     level(th),
			ExpiresAt: a.Due,
		}
		for _, longer := range ths[:hit] {
			n.AlsoMark = append(n.AlsoMark, Key(a, longer))
		}
		out = append(out, Candidate{Assignment: a, Notification: n})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Assignment.Due.Before(out[j].Assignment.Due) })
	return out
}

// Key は締切前通知の重複防止キー。締切が変わったら別のキーになり、新しい締切でもう一度通知する。
func Key(a hope.Assignment, th time.Duration) string {
	return fmt.Sprintf("deadline:%d:%d:%s", a.EventID, a.Due.Unix(), strings.TrimPrefix(config.DeadlineKind(th), "deadline_"))
}

// label は「3日」「24時間」「1時間」「90分」。48 時間以上で日の単位で割り切れるときは日で表す。
func label(th time.Duration) string {
	if th >= 48*time.Hour && th%(24*time.Hour) == 0 {
		return fmt.Sprintf("%d日", int(th/(24*time.Hour)))
	}
	if th%time.Hour == 0 {
		return fmt.Sprintf("%d時間", int(th/time.Hour))
	}
	return fmt.Sprintf("%d分", int(th/time.Minute))
}

func icon(th time.Duration) string {
	if th <= time.Hour {
		return "⏰"
	}
	return "📅"
}

func level(th time.Duration) notify.Level {
	if th <= time.Hour {
		return notify.High
	}
	return notify.Medium
}
