// Package format は締切や残り時間を日本語で表示する。
package format

import (
	"fmt"
	"time"
)

var weekdays = [...]string{"日", "月", "火", "水", "木", "金", "土"}

// Weekday は「(土)」の形で曜日を返す。
func Weekday(t time.Time) string { return "(" + weekdays[t.Weekday()] + ")" }

// Due は締切を「11/28(土) 23:59」の形で返す。
// 0:00 締切は前日の「24:00」と表示する（「明日 0:00」より締切日が分かりやすい）。
func Due(t time.Time, loc *time.Location) string {
	l := t.In(loc)
	if l.Hour() == 0 && l.Minute() == 0 {
		p := l.Add(-time.Minute)
		return fmt.Sprintf("%s%s 24:00", p.Format("1/2"), Weekday(p))
	}
	return fmt.Sprintf("%s%s %s", l.Format("1/2"), Weekday(l), l.Format("15:04"))
}

// Remaining は残り時間を「2日3時間」「5時間12分」「8分」の形で返す。過ぎていれば「締切を過ぎています」。
func Remaining(d time.Duration) string {
	if d <= 0 {
		return "締切を過ぎています"
	}
	d = d.Round(time.Minute)
	days := int(d / (24 * time.Hour))
	h := int(d % (24 * time.Hour) / time.Hour)
	m := int(d % time.Hour / time.Minute)
	switch {
	case days > 0 && h > 0:
		return fmt.Sprintf("%d日%d時間", days, h)
	case days > 0:
		return fmt.Sprintf("%d日", days)
	case h > 0 && m > 0:
		return fmt.Sprintf("%d時間%d分", h, m)
	case h > 0:
		return fmt.Sprintf("%d時間", h)
	case m > 0:
		return fmt.Sprintf("%d分", m)
	}
	return "1分未満"
}
