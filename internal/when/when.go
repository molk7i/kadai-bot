// Package when は「明日の9時」「30分後」「月曜の18時」などの日本語の時刻指定を読み取る（リマインドの予約用）。
package when

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrNoTime は文の先頭に時刻指定が無いとき。
	ErrNoTime = errors.New("時刻が分かりませんでした")
	// ErrPast は過去の時刻のとき。
	ErrPast = errors.New("過去の時刻です")
)

// DefaultHour は日付だけ指定されたときの時刻。
const DefaultHour = 9

var (
	reRelative = regexp.MustCompile(`^(\d+)\s*(分|時間|日)\s*(半)?\s*(?:(\d+)\s*分)?\s*後`)
	reDayWord  = regexp.MustCompile(`^(今日|きょう|明日|あした|あす|明後日|あさって)`)
	reDate     = regexp.MustCompile(`^(\d{1,2})\s*(?:/|月)\s*(\d{1,2})\s*日?`)
	reWeekday  = regexp.MustCompile(`^(?:(来週|今週|再来週)\s*の?\s*)?(月|火|水|木|金|土|日)\s*曜?\s*日?`)
	reTime     = regexp.MustCompile(`^(午前|午後|朝|夜|AM|PM|am|pm)?\s*(?:(\d{1,2})\s*[:：]\s*(\d{2})|(\d{1,2})\s*時\s*(?:(\d{1,2})\s*分|(半))?)`)
	reNoon     = regexp.MustCompile(`^正午`)
	reSep      = regexp.MustCompile(`^[\s、，,。]*(?:に|の|で)?[\s、，,。]*`)
	reLinkNo   = regexp.MustCompile(`^\s*の?\s*`)
)

var weekdays = map[string]time.Weekday{"日": 0, "月": 1, "火": 2, "水": 3, "木": 4, "金": 5, "土": 6}

// Parse は text の先頭の時刻指定を読み取り、その時刻と残りの文（リマインドの内容）を返す。
// 例: "明日9時にレポート" → 明日 9:00、"レポート"
func Parse(text string, now time.Time, loc *time.Location) (at time.Time, rest string, err error) {
	s := normalize(text)
	n := now.In(loc)

	// 「30分後」「1時間半後」「3日後」
	if m := reRelative.FindStringSubmatch(s); m != nil {
		v, _ := strconv.Atoi(m[1])
		var d time.Duration
		switch m[2] {
		case "分":
			d = time.Duration(v) * time.Minute
		case "時間":
			d = time.Duration(v) * time.Hour
			if m[3] != "" {
				d += 30 * time.Minute
			}
			if m[4] != "" {
				mi, _ := strconv.Atoi(m[4])
				d += time.Duration(mi) * time.Minute
			}
		case "日":
			d = time.Duration(v) * 24 * time.Hour
		}
		if d <= 0 {
			return time.Time{}, "", ErrNoTime
		}
		return n.Add(d).Truncate(time.Minute), trimSep(s[len(m[0]):]), nil
	}

	// 日付の部分
	var day time.Time
	hasDay := false
	weekdayOnly := false
	pos := 0
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	if m := reDayWord.FindStringSubmatch(s); m != nil {
		switch m[1] {
		case "今日", "きょう":
			day = today
		case "明日", "あした", "あす":
			day = today.AddDate(0, 0, 1)
		default:
			day = today.AddDate(0, 0, 2)
		}
		hasDay, pos = true, len(m[0])
	} else if m := reDate.FindStringSubmatch(s); m != nil && !looksLikeTime(s[len(m[0]):]) {
		mo, _ := strconv.Atoi(m[1])
		d, _ := strconv.Atoi(m[2])
		if mo < 1 || mo > 12 || d < 1 || d > 31 {
			return time.Time{}, "", ErrNoTime
		}
		day = time.Date(n.Year(), time.Month(mo), d, 0, 0, 0, 0, loc)
		if day.Day() != d {
			return time.Time{}, "", ErrNoTime // 2/30 など
		}
		if day.Before(today) {
			day = day.AddDate(1, 0, 0)
		}
		hasDay, pos = true, len(m[0])
	} else if m := reWeekday.FindStringSubmatch(s); m != nil {
		wd := weekdays[m[2]]
		switch m[1] {
		case "":
			ahead := (int(wd) - int(n.Weekday()) + 7) % 7
			day = today.AddDate(0, 0, ahead)
			weekdayOnly = true
		default:
			weeks := map[string]int{"今週": 0, "来週": 1, "再来週": 2}[m[1]]
			monday := today.AddDate(0, 0, -((int(n.Weekday()) + 6) % 7))
			day = monday.AddDate(0, 0, weeks*7+(int(wd)+6)%7)
		}
		hasDay, pos = true, len(m[0])
	}

	// 時刻の部分
	rest = s[pos:]
	if hasDay {
		rest = reLinkNo.ReplaceAllString(rest, "")
	}
	h, mi, tlen, hasTime := parseTime(rest)
	if !hasDay && !hasTime {
		return time.Time{}, "", ErrNoTime
	}
	if hasTime {
		rest = rest[tlen:]
	} else {
		h, mi = DefaultHour, 0
	}

	switch {
	case hasDay:
		at = time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, loc)
		if weekdayOnly && !at.After(n) {
			at = at.AddDate(0, 0, 7) // 「月曜の18時」で今日の 18 時を過ぎていたら来週
		}
	default:
		at = time.Date(today.Year(), today.Month(), today.Day(), h, mi, 0, 0, loc)
		if !at.After(n) {
			at = at.AddDate(0, 0, 1) // 時刻だけで過ぎていたら明日
		}
	}
	if !at.After(n) {
		return time.Time{}, "", ErrPast
	}
	return at, trimSep(rest), nil
}

// ParseOnly は text 全体が時刻指定のときだけ読み取る（「何時に？」への返事・「変更 1 明日の10時」用）。
func ParseOnly(text string, now time.Time, loc *time.Location) (time.Time, error) {
	at, rest, err := Parse(text, now, loc)
	if err != nil {
		return time.Time{}, err
	}
	if strings.Trim(rest, " 。.!！にでまで") != "" {
		return time.Time{}, ErrNoTime
	}
	return at, nil
}

// parseTime は先頭の時刻を読み取る。
func parseTime(s string) (h, mi, n int, ok bool) {
	if m := reNoon.FindString(s); m != "" {
		return 12, 0, len(m), true
	}
	m := reTime.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, 0, false
	}
	if m[2] != "" {
		h, _ = strconv.Atoi(m[2])
		mi, _ = strconv.Atoi(m[3])
	} else {
		h, _ = strconv.Atoi(m[4])
		if m[5] != "" {
			mi, _ = strconv.Atoi(m[5])
		} else if m[6] != "" {
			mi = 30
		}
	}
	switch strings.ToLower(m[1]) {
	case "午後", "pm", "夜":
		if h < 12 {
			h += 12
		}
	case "午前", "am", "朝":
		if h == 12 {
			h = 0
		}
	}
	if h > 23 || mi > 59 {
		return 0, 0, 0, false
	}
	return h, mi, len(m[0]), true
}

// looksLikeTime は「10/12」の直後が「:」なら、それは日付ではなく時刻（例: 10:12 は reDate に当たらないが念のため）。
func looksLikeTime(after string) bool { return strings.HasPrefix(after, ":") }

func trimSep(s string) string {
	return strings.TrimSpace(reSep.ReplaceAllString(s, ""))
}

func normalize(text string) string {
	s := strings.Map(func(r rune) rune {
		switch {
		case r >= '０' && r <= '９':
			return r - '０' + '0'
		case r == '／':
			return '/'
		case r == '：':
			return ':'
		case r == '　':
			return ' '
		}
		return r
	}, text)
	return strings.TrimSpace(s)
}
