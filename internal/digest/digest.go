// Package digest は朝・夜の一覧を作る（FR-12〜14）。
package digest

import (
	"fmt"
	"sort"
	"time"

	"github.com/molk7i/kadai-bot/internal/config"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/notify"
)

// Window は指定時刻から何時間以内なら送るか。これを過ぎたら送らない（停止明けに昼過ぎに届くのを防ぐ）。
const Window = 3 * time.Hour

// Kind は一覧の種類。
type Kind string

const (
	Morning Kind = config.KindDigestMorning
	Night   Kind = config.KindDigestNight
	Weekly  Kind = config.KindDigestWeekly
)

// DueWeekly は今日が曜日 wd で、指定時刻から Window 以内か。
func DueWeekly(wd time.Weekday, clock string, now time.Time, loc *time.Location) (time.Time, bool) {
	if now.In(loc).Weekday() != wd {
		return time.Time{}, false
	}
	return Due(clock, now, loc)
}

// Due は now の時点で送るべき一覧の時刻かを判定し、その日の指定時刻を返す。
// clock は "07:00" の形。空なら送らない。
func Due(clock string, now time.Time, loc *time.Location) (scheduled time.Time, ok bool) {
	if clock == "" {
		return time.Time{}, false
	}
	t, err := time.Parse("15:04", clock)
	if err != nil {
		return time.Time{}, false
	}
	l := now.In(loc)
	scheduled = time.Date(l.Year(), l.Month(), l.Day(), t.Hour(), t.Minute(), 0, 0, loc)
	return scheduled, !now.Before(scheduled) && now.Before(scheduled.Add(Window))
}

// Key は一覧の重複防止キー（1 日 1 回）。
func Key(kind Kind, scheduled time.Time) string {
	short := map[Kind]string{Morning: "morning", Night: "night", Weekly: "weekly"}[kind]
	return fmt.Sprintf("digest:%s:%s", short, scheduled.Format("2006-01-02"))
}

// Build は一覧の通知を作る。0 件でも作る（「ありません」と送る）。
func Build(kind Kind, list []hope.Assignment, scheduled, now time.Time, loc *time.Location) notify.Notification {
	today := dayOf(now, loc)
	tomorrow := today.AddDate(0, 0, 1)

	var todayLeft, tomorrowList []hope.Assignment
	for _, a := range sorted(list) {
		if !a.Due.After(now) {
			continue
		}
		switch d := dayOf(deadlineDay(a.Due), loc); {
		case d.Equal(today):
			todayLeft = append(todayLeft, a)
		case d.Equal(tomorrow):
			tomorrowList = append(tomorrowList, a)
		}
	}

	n := notify.Notification{
		Kind:      string(kind),
		Key:       Key(kind, scheduled),
		Level:     notify.Low,
		ExpiresAt: scheduled.Add(Window),
	}
	date := fmt.Sprintf("%d/%d%s", today.Month(), today.Day(), weekday(today))
	if kind == Morning {
		n.Title = fmt.Sprintf("☀️ 今日の締切 %s", date)
		n.Lines = section("", todayLeft, loc, "今日締切の課題はありません 🎉")
		return n
	}
	if kind == Weekly {
		return weeklyBody(n, list, today, now, loc)
	}
	n.Title = fmt.Sprintf("🌙 今日の残りと明日の締切 %s", date)
	n.Lines = append(section("【今日の残り】", todayLeft, loc, "ありません"), "")
	n.Lines = append(n.Lines, section("【明日】", tomorrowList, loc, "ありません")...)
	return n
}

func section(head string, list []hope.Assignment, loc *time.Location, empty string) []string {
	var lines []string
	if head != "" {
		lines = append(lines, head)
	}
	if len(list) == 0 {
		return append(lines, empty)
	}
	for _, a := range list {
		lines = append(lines, fmt.Sprintf("・%s %s［%s］", clockOf(a.Due, loc), a.Name, a.Course))
	}
	return lines
}

// deadlineDay は「何日の締切か」を決めるための時刻。0:00 締切は前日の 24:00 として扱う。
func deadlineDay(t time.Time) time.Time { return t.Add(-time.Minute) }

func dayOf(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
}

func clockOf(t time.Time, loc *time.Location) string {
	l := t.In(loc)
	if l.Hour() == 0 && l.Minute() == 0 {
		return "24:00"
	}
	return l.Format("15:04")
}

var weekdays = [...]string{"日", "月", "火", "水", "木", "金", "土"}

func weekday(t time.Time) string { return "(" + weekdays[t.Weekday()] + ")" }

func sorted(list []hope.Assignment) []hope.Assignment {
	out := append([]hope.Assignment(nil), list...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Due.Before(out[j].Due) })
	return out
}

// weeklyBody は「明日（土曜）〜次の日曜 24:00」の締切を日ごとに並べる（金曜の夜に送る想定）。
func weeklyBody(n notify.Notification, list []hope.Assignment, today, now time.Time, loc *time.Location) notify.Notification {
	from := today.AddDate(0, 0, 1)                                // 明日（金曜に送れば土曜）0:00
	comingSunday := from.AddDate(0, 0, (7-int(from.Weekday()))%7) // 直近の日曜
	last := comingSunday.AddDate(0, 0, 7)                         // 次の週の日曜
	to := last.AddDate(0, 0, 1)                                   // その 24:00（＝月曜 0:00）
	n.Title = fmt.Sprintf("🗓 週のまとめ %d/%d%s〜%d/%d%s", from.Month(), from.Day(), weekday(from), last.Month(), last.Day(), weekday(last))

	byDay := map[time.Time][]hope.Assignment{}
	count := 0
	for _, a := range sorted(list) {
		if !a.Due.After(now) {
			continue
		}
		d := dayOf(deadlineDay(a.Due), loc)
		if d.Before(from) || !d.Before(to) {
			continue
		}
		byDay[d] = append(byDay[d], a)
		count++
	}
	if count == 0 {
		n.Lines = []string{"この期間に締切の課題はありません 🎉"}
		return n
	}
	n.Lines = []string{fmt.Sprintf("締切 %d 件", count)}
	for d := from; d.Before(to); d = d.AddDate(0, 0, 1) {
		as := byDay[d]
		if len(as) == 0 {
			continue
		}
		n.Lines = append(n.Lines, "", fmt.Sprintf("【%d/%d%s】", d.Month(), d.Day(), weekday(d)))
		for _, a := range as {
			n.Lines = append(n.Lines, fmt.Sprintf("・%s %s［%s］", clockOf(a.Due, loc), a.Name, a.Course))
		}
	}
	return n
}
