// Package config は環境変数（.env）から設定を読み込み、検証する。
// 項目の一覧は docs/03-specification.md の 9 章。
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 通知の種類 ID（docs/03-specification.md 4.1）。deadline_* は REMIND_BEFORE から作る。
const (
	KindDigestMorning = "digest_morning"
	KindDigestNight   = "digest_night"
	KindDigestWeekly  = "digest_weekly"
	KindForumPost     = "forum_post"
	KindForumDigest   = "forum_digest"
	KindNewItem       = "new_item"
	KindTokenExpiring = "token_expiring"
	KindTokenExpired  = "token_expired"
)

// MinFetchInterval は HOPE からの取得間隔の下限（NFR-PERF-01）。
const MinFetchInterval = 5 * time.Minute

// Config はアプリ全体の設定。
type Config struct {
	MoodleURL     string
	MoodleToken   string // トークンファイルが無いときの初期値
	HopeTokenFile string
	FetchInterval time.Duration
	ForumInterval time.Duration // お知らせを調べる間隔（0 なら調べない）
	TargetModules []string

	RemindBefore []time.Duration // 大きい順
	DigestTime   string          // "HH:MM"。空なら送らない
	NightTime    string          // "HH:MM"。空なら送らない
	WeeklyDay    time.Weekday    // 週のまとめの曜日
	WeeklyTime   string          // "HH:MM"。空なら送らない
	Location     *time.Location
	DataDir      string

	Discord Discord
	LINE    LINE
}

// Discord の設定。
type Discord struct {
	WebhookURL      string
	Events          EventSet
	BotToken        string
	RemindChannelID string
	MentionUsers    []string
}

// Enabled は Webhook による通知を使うかどうか。
func (d Discord) Enabled() bool { return d.WebhookURL != "" }

// BotEnabled は Bot を使うかどうか。
func (d Discord) BotEnabled() bool { return d.BotToken != "" }

// LINE の設定。
type LINE struct {
	AccessToken     string
	To              string
	Events          EventSet
	SavingThreshold int
}

// Enabled は LINE への通知を使うかどうか。
func (l LINE) Enabled() bool { return l.AccessToken != "" }

// EventSet は送り先ごとの「送る通知の種類」。
type EventSet struct {
	all   bool
	kinds map[string]bool
}

// Has は kind を送るかどうか。
func (s EventSet) Has(kind string) bool { return s.all || s.kinds[kind] }

// String は設定値の形で返す。
func (s EventSet) String() string {
	if s.all {
		return "all"
	}
	if len(s.kinds) == 0 {
		return "none"
	}
	ks := make([]string, 0, len(s.kinds))
	for k := range s.kinds {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return strings.Join(ks, ",")
}

// DeadlineKind は締切前通知の種類 ID を返す（例: 1h → "deadline_1h"）。
func DeadlineKind(d time.Duration) string {
	// 48h なども日に直さず時間で表す（"deadline_48h"）
	if d%time.Hour == 0 {
		return fmt.Sprintf("deadline_%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("deadline_%dm", int(d/time.Minute))
}

// Getenv は環境変数を読む関数（テストで差し替える）。
type Getenv func(string) string

// Load は環境変数から設定を読み込んで検証する。送り先の有無はここでは問わない（RequireNotifier を使う）。
func Load(getenv Getenv) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	var errs []error
	add := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}

	c := &Config{
		MoodleURL:     strings.TrimRight(get("MOODLE_URL", "https://hope.fun.ac.jp"), "/"),
		MoodleToken:   get("MOODLE_TOKEN", ""),
		HopeTokenFile: get("HOPE_TOKEN_FILE", "/data/secrets/hope_token"),
		DataDir:       get("DATA_DIR", "/data"),
	}
	if u, err := url.Parse(c.MoodleURL); err != nil || u.Scheme != "https" || u.Host == "" {
		add(fmt.Errorf("MOODLE_URL は https:// で始まる URL にしてください（%q）", c.MoodleURL))
	}

	// タイムゾーン
	tz := get("TZ_NAME", "Asia/Tokyo")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		add(fmt.Errorf("TZ_NAME %q を読み込めません", tz))
		loc = time.UTC
	}
	c.Location = loc

	// 取得間隔
	if d, err := time.ParseDuration(get("HOPE_FETCH_INTERVAL", "20m")); err != nil {
		add(fmt.Errorf("HOPE_FETCH_INTERVAL は 20m のように書いてください"))
	} else if d < MinFetchInterval {
		add(fmt.Errorf("HOPE_FETCH_INTERVAL は %s 以上にしてください（大学のサーバーへの負荷を抑えるため）", MinFetchInterval))
	} else {
		c.FetchInterval = d
	}

	// お知らせ（E-06）
	switch v := get("FORUM_INTERVAL", "3h"); {
	case strings.EqualFold(v, "off"):
	default:
		if d, err := time.ParseDuration(v); err != nil || d < time.Hour {
			add(fmt.Errorf("FORUM_INTERVAL は 1h 以上か off にしてください（%q）", v))
		} else {
			c.ForumInterval = d
		}
	}

	// 対象の活動
	for _, m := range splitList(get("TARGET_MODULES", "assign")) {
		switch m {
		case "assign", "quiz":
			c.TargetModules = append(c.TargetModules, m)
		default:
			add(fmt.Errorf("TARGET_MODULES に使えるのは assign と quiz です（%q）", m))
		}
	}
	if len(c.TargetModules) == 0 {
		add(errors.New("TARGET_MODULES が空です"))
	}

	// 締切前通知
	seen := map[time.Duration]bool{}
	for _, s := range splitList(get("REMIND_BEFORE", "72h,24h,1h")) {
		d, err := time.ParseDuration(s)
		if err != nil || d <= 0 || d%time.Minute != 0 {
			add(fmt.Errorf("REMIND_BEFORE の値 %q が正しくありません（例: 24h,1h）", s))
			continue
		}
		if !seen[d] {
			seen[d] = true
			c.RemindBefore = append(c.RemindBefore, d)
		}
	}
	sort.Slice(c.RemindBefore, func(i, j int) bool { return c.RemindBefore[i] > c.RemindBefore[j] })

	c.DigestTime, err = clock("DIGEST_TIME", get("DIGEST_TIME", "07:00"))
	add(err)
	c.NightTime, err = clock("NIGHT_DIGEST_TIME", get("NIGHT_DIGEST_TIME", "20:00"))
	add(err)
	c.WeeklyDay, c.WeeklyTime, err = weekly(get("WEEKLY_DIGEST", "fri 20:00"))
	add(err)

	kinds := c.knownKinds()

	// Discord
	c.Discord = Discord{
		WebhookURL:      get("DISCORD_WEBHOOK_URL", ""),
		BotToken:        get("DISCORD_BOT_TOKEN", ""),
		RemindChannelID: get("REMIND_CHANNEL_ID", ""),
	}
	for _, u := range splitList(get("REMIND_MENTION_USERS", "")) {
		c.Discord.MentionUsers = append(c.Discord.MentionUsers, strings.TrimPrefix(u, "@"))
	}
	c.Discord.Events, err = parseEvents("DISCORD_EVENTS", get("DISCORD_EVENTS", "all"), kinds)
	add(err)
	if w := c.Discord.WebhookURL; w != "" && !strings.HasPrefix(w, "https://") {
		add(errors.New("DISCORD_WEBHOOK_URL は https:// で始まる URL にしてください"))
	}
	if c.Discord.BotEnabled() && c.Discord.RemindChannelID == "" {
		add(errors.New("DISCORD_BOT_TOKEN を使うときは REMIND_CHANNEL_ID も設定してください"))
	}

	// LINE
	c.LINE = LINE{
		AccessToken: get("LINE_CHANNEL_ACCESS_TOKEN", ""),
		To:          get("LINE_TO", ""),
	}
	c.LINE.Events, err = parseEvents("LINE_EVENTS", get("LINE_EVENTS",
		"deadline_1h,digest_morning,digest_night,digest_weekly,forum_digest,new_item,token_expiring,token_expired"), kinds)
	add(err)
	if n, err := strconv.Atoi(get("LINE_SAVING_THRESHOLD", "30")); err != nil || n < 0 {
		add(errors.New("LINE_SAVING_THRESHOLD は 0 以上の整数にしてください"))
	} else {
		c.LINE.SavingThreshold = n
	}
	switch {
	case c.LINE.AccessToken != "" && c.LINE.To == "":
		add(errors.New("LINE を使うときは LINE_TO（宛先の userId）も設定してください"))
	case c.LINE.AccessToken == "" && c.LINE.To != "":
		add(errors.New("LINE を使うときは LINE_CHANNEL_ACCESS_TOKEN も設定してください"))
	case c.LINE.To != "" && !validLINEUserID(c.LINE.To):
		add(errors.New("LINE_TO は U で始まる 33 文字の userId にしてください（LINE Developers のチャネル基本設定で確認できます）"))
	}

	if len(errs) > 0 {
		return nil, &Error{Problems: errs}
	}
	return c, nil
}

// RequireNotifier は送り先が 1 つ以上あることを確かめる（常駐・once・test で使う）。
func (c *Config) RequireNotifier() error {
	if !c.Discord.Enabled() && !c.LINE.Enabled() {
		return errors.New("送り先がありません。DISCORD_WEBHOOK_URL か LINE_CHANNEL_ACCESS_TOKEN を設定してください")
	}
	return nil
}

// Summary は秘密情報を含まない設定の要約（起動ログ用）。
func (c *Config) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "HOPE=%s 取得間隔=%s 対象=%s 通知=%v前 朝=%s 夜=%s 週=%s",
		c.MoodleURL, c.FetchInterval, strings.Join(c.TargetModules, ","), c.RemindBefore, orOff(c.DigestTime), orOff(c.NightTime), weeklyLabel(c))
	if c.Discord.Enabled() {
		fmt.Fprintf(&b, " Discord=%s", c.Discord.Events)
	}
	if c.Discord.BotEnabled() {
		b.WriteString(" DiscordBot=on")
	}
	if c.LINE.Enabled() {
		fmt.Fprintf(&b, " LINE=%s", c.LINE.Events)
	}
	return b.String()
}

// knownKinds は設定で指定できる通知の種類 ID。
func (c *Config) knownKinds() map[string]bool {
	k := map[string]bool{
		KindDigestMorning: true, KindDigestNight: true, KindDigestWeekly: true, KindNewItem: true,
		KindForumPost: true, KindForumDigest: true,
		KindTokenExpiring: true, KindTokenExpired: true,
	}
	for _, d := range c.RemindBefore {
		k[DeadlineKind(d)] = true
	}
	return k
}

// Error は設定の問題をまとめて返す。
type Error struct{ Problems []error }

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("設定に問題があります:")
	for _, p := range e.Problems {
		b.WriteString("\n  - ")
		b.WriteString(p.Error())
	}
	return b.String()
}

func parseEvents(key, v string, known map[string]bool) (EventSet, error) {
	switch strings.ToLower(v) {
	case "all":
		return EventSet{all: true}, nil
	case "none", "off":
		return EventSet{}, nil
	}
	s := EventSet{kinds: map[string]bool{}}
	var bad []string
	for _, k := range splitList(v) {
		if !known[k] {
			bad = append(bad, k)
			continue
		}
		s.kinds[k] = true
	}
	if len(bad) > 0 {
		names := make([]string, 0, len(known))
		for k := range known {
			names = append(names, k)
		}
		sort.Strings(names)
		return s, fmt.Errorf("%s に不明な種類 %s があります（使えるもの: all, none, %s）",
			key, strings.Join(bad, ", "), strings.Join(names, ", "))
	}
	return s, nil
}

var weekdayNames = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday, "thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
	"日": time.Sunday, "月": time.Monday, "火": time.Tuesday, "水": time.Wednesday, "木": time.Thursday, "金": time.Friday, "土": time.Saturday,
}

// weekly は "fri 20:00"（または "金 20:00"）を読む。off なら送らない。
func weekly(v string) (time.Weekday, string, error) {
	if strings.EqualFold(v, "off") {
		return 0, "", nil
	}
	day, at, ok := strings.Cut(strings.TrimSpace(v), " ")
	wd, known := weekdayNames[strings.ToLower(strings.TrimSuffix(day, "曜"))]
	if !ok || !known {
		return 0, "", fmt.Errorf("WEEKLY_DIGEST は \"fri 20:00\" や \"金 20:00\" の形か off にしてください（%q）", v)
	}
	t, err := clock("WEEKLY_DIGEST", strings.TrimSpace(at))
	return wd, t, err
}

func clock(key, v string) (string, error) {
	if strings.EqualFold(v, "off") {
		return "", nil
	}
	t, err := time.Parse("15:04", v)
	if err != nil {
		return "", fmt.Errorf("%s は HH:MM 形式か off にしてください（%q）", key, v)
	}
	return t.Format("15:04"), nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func validLINEUserID(s string) bool {
	if len(s) != 33 || s[0] != 'U' {
		return false
	}
	for _, r := range s[1:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func orOff(s string) string {
	if s == "" {
		return "off"
	}
	return s
}

func weeklyLabel(c *Config) string {
	if c.WeeklyTime == "" {
		return "off"
	}
	return c.WeeklyDay.String()[:3] + " " + c.WeeklyTime
}
