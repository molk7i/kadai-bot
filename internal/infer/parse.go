// Package infer は課題の説明文・課題名から締切を読み取る（FR-05）。
// 外部のサービスは使わず、決まった書き方だけを読み取る。
package infer

import (
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Candidate は説明文から読み取った締切の候補 1 つ。
type Candidate struct {
	At      time.Time // 時刻が無いときは、その日の 23:59
	HasTime bool      // 時刻が書いてあった
	Exact   bool      // 月と日が書いてあった（「来週月曜」などの相対表現なら false）
	Keyword bool      // 近くに「締切」「まで」などがあった
	Snippet string    // 前後の文（表示用）
}

// Confident は自動で通知の対象にしてよい候補か（docs/03-specification.md 7 章の条件）。
func (c Candidate) Confident() bool { return c.Exact && c.HasTime && c.Keyword }

// Result は読み取った結果。
type Result struct {
	Candidates []Candidate // 重複を除き、日時の早い順
	Deadline   *Candidate  // 自動登録の条件を満たす日時がちょうど 1 つなら、それ
}

var (
	reTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpace   = regexp.MustCompile(`[ \t\r\n\x{3000}]+`)
	reYMD     = regexp.MustCompile(`(?:(\d{4})\s*[年/.-]\s*)?(\d{1,2})\s*(?:月\s*(\d{1,2})\s*日|/\s*(\d{1,2}))`)
	reWeekday = regexp.MustCompile(`^\s*[(（]\s*(月|火|水|木|金|土|日|Mon|Tue|Wed|Thu|Fri|Sat|Sun)[A-Za-z曜日]*\s*[)）]`)
	reRel     = regexp.MustCompile(`(来週|今週|再来週)\s*の?\s*(月|火|水|木|金|土|日)曜?日?`)
	reTime    = regexp.MustCompile(`^\s*(?:の)?\s*(午前|午後|AM|PM|am|pm)?\s*(?:(\d{1,2})\s*[:：]\s*(\d{2})|(\d{1,2})\s*時\s*(?:(\d{1,2})\s*分|(半))?|(正午))`)
	reKeyword = regexp.MustCompile(`締め?切|〆切|期限|まで|迄|提出|deadline|Deadline|DEADLINE|due|Due`)
)

var weekdayOf = map[string]time.Weekday{
	"日": time.Sunday, "月": time.Monday, "火": time.Tuesday, "水": time.Wednesday, "木": time.Thursday, "金": time.Friday, "土": time.Saturday,
	"Sun": time.Sunday, "Mon": time.Monday, "Tue": time.Tuesday, "Wed": time.Wednesday, "Thu": time.Thursday, "Fri": time.Friday, "Sat": time.Saturday,
}

// keywordWindow は「近く」とみなす文字数（日付の前後）。
const keywordWindow = 25

// Parse は説明文（HTML 可）と課題名から締切を読み取る。base は相対表現と年の基準（課題の更新日時）。
func Parse(text string, base time.Time, loc *time.Location) Result {
	s := normalize(text)
	b := base.In(loc)
	var cands []Candidate

	for _, m := range reYMD.FindAllStringSubmatchIndex(s, -1) {
		month, _ := strconv.Atoi(s[m[4]:m[5]])
		var day int
		if m[6] >= 0 {
			day, _ = strconv.Atoi(s[m[6]:m[7]])
		} else {
			day, _ = strconv.Atoi(s[m[8]:m[9]])
		}
		if month < 1 || month > 12 || day < 1 || day > 31 {
			continue
		}
		year := 0
		if m[2] >= 0 {
			year, _ = strconv.Atoi(s[m[2]:m[3]])
		}
		rest := s[m[1]:]
		// 括弧の曜日があれば、日付と一致するか確かめる
		var wantWD *time.Weekday
		if w := reWeekday.FindStringSubmatch(rest); w != nil {
			wd := weekdayOf[w[1]]
			wantWD = &wd
			rest = rest[len(w[0]):]
		}
		date, ok := resolveDate(year, month, day, b, loc)
		if !ok || (wantWD != nil && date.Weekday() != *wantWD) {
			continue
		}
		c := withTime(date, rest)
		c.Exact = true
		c.Keyword = hasKeywordNear(s, m[0], m[1]+consumed(s[m[1]:]))
		c.Snippet = snippet(s, m[0], m[1])
		cands = append(cands, c)
	}

	for _, m := range reRel.FindAllStringSubmatchIndex(s, -1) {
		wd := weekdayOf[s[m[4]:m[5]]]
		weeks := map[string]int{"今週": 0, "来週": 1, "再来週": 2}[s[m[2]:m[3]]]
		date := weekOf(b, weeks, wd)
		c := withTime(date, s[m[1]:])
		c.Keyword = hasKeywordNear(s, m[0], m[1]+consumed(s[m[1]:]))
		c.Snippet = snippet(s, m[0], m[1])
		cands = append(cands, c)
	}

	cands = dedupe(cands)
	res := Result{Candidates: cands}
	var confident []int
	for i, c := range cands {
		if c.Confident() {
			confident = append(confident, i)
		}
	}
	if len(confident) == 1 {
		c := cands[confident[0]]
		res.Deadline = &c
	}
	return res
}

// withTime は日付の直後にある時刻を読み取る。無ければ 23:59。
func withTime(date time.Time, rest string) Candidate {
	t := reTime.FindStringSubmatch(rest)
	if t == nil {
		return Candidate{At: date.Add(23*time.Hour + 59*time.Minute)}
	}
	var h, mi int
	switch {
	case t[7] != "": // 正午
		h = 12
	case t[2] != "":
		h, _ = strconv.Atoi(t[2])
		mi, _ = strconv.Atoi(t[3])
	default:
		h, _ = strconv.Atoi(t[4])
		if t[5] != "" {
			mi, _ = strconv.Atoi(t[5])
		} else if t[6] != "" {
			mi = 30
		}
	}
	switch strings.ToLower(t[1]) {
	case "午後", "pm":
		if h < 12 {
			h += 12
		}
	case "午前", "am":
		if h == 12 {
			h = 0
		}
	}
	if h > 24 || mi > 59 || (h == 24 && mi > 0) {
		return Candidate{At: date.Add(23*time.Hour + 59*time.Minute)}
	}
	// 24:00 は翌日の 0:00（time.Date が繰り上げる）
	at := time.Date(date.Year(), date.Month(), date.Day(), h, mi, 0, 0, date.Location())
	return Candidate{At: at, HasTime: true}
}

// consumed は日付の直後の曜日・時刻の長さ（キーワードを探す範囲を広げるため）。
func consumed(rest string) int {
	n := 0
	if w := reWeekday.FindString(rest); w != "" {
		n += len(w)
	}
	if t := reTime.FindString(rest[n:]); t != "" {
		n += len(t)
	}
	return n
}

// resolveDate は年が無いとき、base の 14 日前以降でいちばん近い年を選ぶ。
func resolveDate(year, month, day int, base time.Time, loc *time.Location) (time.Time, bool) {
	mk := func(y int) (time.Time, bool) {
		d := time.Date(y, time.Month(month), day, 0, 0, 0, 0, loc)
		return d, d.Day() == day // 2/30 などは不正
	}
	if year > 0 {
		return mk(year)
	}
	floor := base.AddDate(0, 0, -14)
	for _, y := range []int{base.Year() - 1, base.Year(), base.Year() + 1} {
		if d, ok := mk(y); ok && !d.Before(floor) {
			return d, true
		}
	}
	return time.Time{}, false
}

// weekOf は base の週（月曜始まり）から weeks 週後の wd の日付。
func weekOf(base time.Time, weeks int, wd time.Weekday) time.Time {
	d := time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location())
	monday := d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
	return monday.AddDate(0, 0, weeks*7+(int(wd)+6)%7)
}

func hasKeywordNear(s string, start, end int) bool {
	r := []rune(s)
	rs, re := len([]rune(s[:start])), len([]rune(s[:end]))
	from, to := max(rs-keywordWindow, 0), min(re+keywordWindow, len(r))
	return reKeyword.MatchString(string(r[from:to]))
}

func snippet(s string, start, end int) string {
	r := []rune(s)
	rs, re := len([]rune(s[:start])), len([]rune(s[:end]))
	from, to := max(rs-15, 0), min(re+20, len(r))
	out := strings.TrimSpace(string(r[from:to]))
	if from > 0 {
		out = "…" + out
	}
	if to < len(r) {
		out += "…"
	}
	return out
}

// dedupe は同じ日時の候補を 1 つにまとめる（条件は良いほうを残す）。
func dedupe(cs []Candidate) []Candidate {
	by := map[int64]Candidate{}
	for _, c := range cs {
		k := c.At.Unix()
		old, ok := by[k]
		if !ok {
			by[k] = c
			continue
		}
		old.HasTime = old.HasTime || c.HasTime
		old.Exact = old.Exact || c.Exact
		old.Keyword = old.Keyword || c.Keyword
		by[k] = old
	}
	out := make([]Candidate, 0, len(by))
	for _, c := range by {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// normalize は HTML を外し、全角の数字・記号を半角にし、空白をまとめる。
func normalize(text string) string {
	s := reTag.ReplaceAllString(text, " ")
	s = html.UnescapeString(s)
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= '０' && r <= '９':
			return r - '０' + '0'
		case r >= 'Ａ' && r <= 'Ｚ':
			return r - 'Ａ' + 'A'
		case r >= 'ａ' && r <= 'ｚ':
			return r - 'ａ' + 'a'
		case r == '／':
			return '/'
		case r == '：':
			return ':'
		}
		return r
	}, s)
	return strings.TrimSpace(reSpace.ReplaceAllString(s, " "))
}
