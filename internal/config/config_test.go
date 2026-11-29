package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testLINEUser = "U0123456789abcdef0123456789abcdef"

func envOf(m map[string]string) Getenv { return func(k string) string { return m[k] } }

func TestLoadDefaults(t *testing.T) {
	c, err := Load(envOf(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.MoodleURL != "https://hope.fun.ac.jp" || c.FetchInterval != 20*time.Minute ||
		c.HopeTokenFile != "/data/secrets/hope_token" || c.DataDir != "/data" {
		t.Errorf("既定値が違う: %+v", c)
	}
	if !reflect.DeepEqual(c.TargetModules, []string{"assign"}) {
		t.Errorf("TargetModules = %v", c.TargetModules)
	}
	if !reflect.DeepEqual(c.RemindBefore, []time.Duration{72 * time.Hour, 24 * time.Hour, time.Hour}) {
		t.Errorf("RemindBefore = %v", c.RemindBefore)
	}
	if c.ForumInterval != 3*time.Hour || !c.LINE.Events.Has("forum_digest") || c.LINE.Events.Has("forum_post") {
		t.Errorf("お知らせの既定: %s", c.ForumInterval)
	}
	if c.WeeklyDay != time.Friday || c.WeeklyTime != "20:00" || !c.LINE.Events.Has("digest_weekly") {
		t.Errorf("週のまとめの既定: %v %s", c.WeeklyDay, c.WeeklyTime)
	}
	if c.DigestTime != "07:00" || c.NightTime != "20:00" || c.Location.String() != "Asia/Tokyo" {
		t.Errorf("時刻の既定値が違う: %s %s %s", c.DigestTime, c.NightTime, c.Location)
	}
	if !c.Discord.Events.Has("deadline_24h") || !c.Discord.Events.Has(KindNewItem) {
		t.Error("Discord は既定で all")
	}
	if c.LINE.Events.Has("deadline_72h") || c.LINE.Events.Has("deadline_24h") || !c.LINE.Events.Has("deadline_1h") || !c.LINE.Events.Has(KindTokenExpired) {
		t.Errorf("LINE の既定 = %s", c.LINE.Events)
	}
	if c.LINE.SavingThreshold != 30 {
		t.Errorf("SavingThreshold = %d", c.LINE.SavingThreshold)
	}
	if c.Discord.Enabled() || c.LINE.Enabled() || c.Discord.BotEnabled() {
		t.Error("既定では送り先なし")
	}
	if err := c.RequireNotifier(); err == nil {
		t.Error("送り先なしは RequireNotifier でエラー")
	}
}

func TestLoadFull(t *testing.T) {
	c, err := Load(envOf(map[string]string{
		"MOODLE_URL":                "https://example.ac.jp/",
		"HOPE_FETCH_INTERVAL":       "30m",
		"TARGET_MODULES":            "assign, quiz",
		"REMIND_BEFORE":             "1h, 3h,1h,90m",
		"DIGEST_TIME":               "off",
		"NIGHT_DIGEST_TIME":         "21:30",
		"DISCORD_WEBHOOK_URL":       "https://discord.com/api/webhooks/1/x",
		"DISCORD_EVENTS":            "deadline_3h,new_item",
		"DISCORD_BOT_TOKEN":         "bot",
		"REMIND_CHANNEL_ID":         "123",
		"REMIND_MENTION_USERS":      "@alice, 456",
		"LINE_CHANNEL_ACCESS_TOKEN": "secret-line-token",
		"LINE_TO":                   testLINEUser,
		"LINE_EVENTS":               "deadline_90m",
		"LINE_SAVING_THRESHOLD":     "10",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.MoodleURL != "https://example.ac.jp" {
		t.Errorf("末尾の / を除く: %s", c.MoodleURL)
	}
	if !reflect.DeepEqual(c.RemindBefore, []time.Duration{3 * time.Hour, 90 * time.Minute, time.Hour}) {
		t.Errorf("重複を除いて大きい順: %v", c.RemindBefore)
	}
	if c.DigestTime != "" || c.NightTime != "21:30" {
		t.Errorf("digest=%q night=%q", c.DigestTime, c.NightTime)
	}
	if !c.Discord.Events.Has("deadline_3h") || c.Discord.Events.Has("deadline_1h") {
		t.Errorf("Discord events = %s", c.Discord.Events)
	}
	if !reflect.DeepEqual(c.Discord.MentionUsers, []string{"alice", "456"}) {
		t.Errorf("MentionUsers = %v", c.Discord.MentionUsers)
	}
	if !c.LINE.Events.Has("deadline_90m") || c.LINE.SavingThreshold != 10 {
		t.Errorf("LINE = %+v", c.LINE)
	}
	if err := c.RequireNotifier(); err != nil {
		t.Error(err)
	}
	s := c.Summary()
	if strings.Contains(s, "secret-line-token") || strings.Contains(s, "webhooks") {
		t.Errorf("Summary に秘密情報が含まれる: %s", s)
	}
}

func TestLoadNone(t *testing.T) {
	c, err := Load(envOf(map[string]string{"DISCORD_EVENTS": "none", "LINE_EVENTS": "off"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Discord.Events.Has(KindNewItem) || c.LINE.Events.Has("deadline_1h") {
		t.Error("none / off は何も送らない")
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"http の URL", map[string]string{"MOODLE_URL": "http://hope.fun.ac.jp"}, "MOODLE_URL"},
		{"取得間隔が短い", map[string]string{"HOPE_FETCH_INTERVAL": "1m"}, "5m0s 以上"},
		{"取得間隔の書式", map[string]string{"HOPE_FETCH_INTERVAL": "20"}, "HOPE_FETCH_INTERVAL"},
		{"不明な活動", map[string]string{"TARGET_MODULES": "assign,forum"}, "TARGET_MODULES"},
		{"閾値が負", map[string]string{"REMIND_BEFORE": "-1h"}, "REMIND_BEFORE"},
		{"閾値が秒単位", map[string]string{"REMIND_BEFORE": "90s"}, "REMIND_BEFORE"},
		{"時刻の書式", map[string]string{"DIGEST_TIME": "7時"}, "DIGEST_TIME"},
		{"週のまとめの書式", map[string]string{"WEEKLY_DIGEST": "friday"}, "WEEKLY_DIGEST"},
		{"お知らせの間隔が短い", map[string]string{"FORUM_INTERVAL": "30m"}, "FORUM_INTERVAL"},
		{"不明な通知の種類", map[string]string{"LINE_EVENTS": "deadline_1h,deadline_2h"}, "deadline_2h"},
		{"Bot にチャンネルが無い", map[string]string{"DISCORD_BOT_TOKEN": "x"}, "REMIND_CHANNEL_ID"},
		{"LINE に宛先が無い", map[string]string{"LINE_CHANNEL_ACCESS_TOKEN": "x"}, "LINE_TO"},
		{"LINE にトークンが無い", map[string]string{"LINE_TO": testLINEUser}, "LINE_CHANNEL_ACCESS_TOKEN"},
		{"LINE の userId の形", map[string]string{"LINE_CHANNEL_ACCESS_TOKEN": "x", "LINE_TO": "U123"}, "LINE_TO"},
		{"節約の閾値", map[string]string{"LINE_SAVING_THRESHOLD": "-1"}, "LINE_SAVING_THRESHOLD"},
		{"Webhook が https でない", map[string]string{"DISCORD_WEBHOOK_URL": "http://x"}, "DISCORD_WEBHOOK_URL"},
		{"タイムゾーン", map[string]string{"TZ_NAME": "Mars/Base"}, "TZ_NAME"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(envOf(tt.env))
			if err == nil {
				t.Fatal("エラーになるはず")
			}
			var ce *Error
			if !errors.As(err, &ce) {
				t.Fatalf("*Error ではない: %T", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want contains %q", err, tt.want)
			}
		})
	}
}

func TestLoadReportsAllProblems(t *testing.T) {
	_, err := Load(envOf(map[string]string{"HOPE_FETCH_INTERVAL": "1m", "DIGEST_TIME": "x"}))
	var ce *Error
	if !errors.As(err, &ce) || len(ce.Problems) != 2 {
		t.Fatalf("問題を 2 つまとめて返す: %v", err)
	}
}

func TestDeadlineKind(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Hour: "deadline_1h", 24 * time.Hour: "deadline_24h", 48 * time.Hour: "deadline_48h",
		90 * time.Minute: "deadline_90m", 30 * time.Minute: "deadline_30m",
	} {
		if got := DeadlineKind(d); got != want {
			t.Errorf("DeadlineKind(%s) = %s, want %s", d, got, want)
		}
	}
}

func TestParseDotEnvLine(t *testing.T) {
	tests := []struct {
		line, k, v string
		ok, err    bool
	}{
		{"", "", "", false, false},
		{"# comment", "", "", false, false},
		{"A=1", "A", "1", true, false},
		{"  B = two words ", "B", "two words", true, false},
		{`C="quoted # not comment"`, "C", "quoted # not comment", true, false},
		{"D='x'", "D", "x", true, false},
		{"E=value # comment", "E", "value", true, false},
		{"export F=1", "F", "1", true, false},
		{"G=", "G", "", true, false},
		{"H=https://x/y?a=b", "H", "https://x/y?a=b", true, false},
		{"NOEQUAL", "", "", false, true},
		{"=x", "", "", false, true},
	}
	for _, tt := range tests {
		k, v, ok, err := parseDotEnvLine(tt.line)
		if (err != nil) != tt.err || ok != tt.ok || k != tt.k || v != tt.v {
			t.Errorf("%q → (%q, %q, %v, %v)", tt.line, k, v, ok, err)
		}
	}
}

func TestLoadDotEnv(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(p, []byte("KB_TEST_A=from-file\nKB_TEST_B=from-file\n"), 0o600)
	t.Setenv("KB_TEST_A", "from-env")
	os.Unsetenv("KB_TEST_B")
	t.Cleanup(func() { os.Unsetenv("KB_TEST_B") })

	if err := LoadDotEnv(p); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("KB_TEST_A") != "from-env" {
		t.Error("既にある環境変数は上書きしない")
	}
	if os.Getenv("KB_TEST_B") != "from-file" {
		t.Error("無い環境変数はファイルから設定する")
	}
	if err := LoadDotEnv(filepath.Join(t.TempDir(), "none")); err != nil {
		t.Errorf("ファイルが無くてもエラーにしない: %v", err)
	}
	bad := filepath.Join(t.TempDir(), "bad")
	os.WriteFile(bad, []byte("OK=1\nBROKEN\n"), 0o600)
	if err := LoadDotEnv(bad); err == nil || !strings.Contains(err.Error(), "2 行目") {
		t.Errorf("壊れた行は行番号付きでエラー: %v", err)
	}
}

func TestWeeklyConfig(t *testing.T) {
	for in, want := range map[string]time.Weekday{"金 21:00": time.Friday, "sun 18:30": time.Sunday, "土曜 09:00": time.Saturday} {
		c, err := Load(envOf(map[string]string{"WEEKLY_DIGEST": in}))
		if err != nil || c.WeeklyDay != want || c.WeeklyTime == "" {
			t.Errorf("%q: %v %v", in, c, err)
		}
	}
	c, _ := Load(envOf(map[string]string{"WEEKLY_DIGEST": "off"}))
	if c.WeeklyTime != "" {
		t.Error("off")
	}
}
