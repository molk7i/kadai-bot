package digest

import (
	"reflect"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
)

var jst = time.FixedZone("JST", 9*3600)

func at(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, jst) }

func TestDue(t *testing.T) {
	tests := []struct {
		clock string
		now   time.Time
		ok    bool
	}{
		{"07:00", at(28, 6, 59), false},
		{"07:00", at(28, 7, 0), true},
		{"07:00", at(28, 9, 59), true},
		{"07:00", at(28, 10, 0), false}, // 3 時間を過ぎたら送らない
		{"20:00", at(28, 21, 0), true},
		{"", at(28, 7, 0), false},
		{"bad", at(28, 7, 0), false},
	}
	for _, tt := range tests {
		s, ok := Due(tt.clock, tt.now, jst)
		if ok != tt.ok {
			t.Errorf("Due(%s, %s) = %v", tt.clock, tt.now.Format("15:04"), ok)
		}
		if ok && (s.Hour() != tt.now.Hour() && s.Format("15:04") != tt.clock) {
			t.Errorf("scheduled = %s", s)
		}
	}
	// UTC で渡しても、その地域の日付で判定する
	if s, ok := Due("07:00", at(28, 7, 30).UTC(), jst); !ok || s.Day() != 28 {
		t.Errorf("UTC: %s %v", s, ok)
	}
}

func list() []hope.Assignment {
	return []hope.Assignment{
		{EventID: 4, Name: "演習5", Course: "プログラミング基礎", Due: at(30, 0, 0)}, // 11/29 の 24:00
		{EventID: 1, Name: "小レポート", Course: "英語", Due: at(28, 12, 0)},
		{EventID: 2, Name: "レポート課題3", Course: "情報システム論", Due: at(29, 0, 0)}, // 11/28 の 24:00
		{EventID: 3, Name: "朝の課題", Course: "数学", Due: at(28, 6, 0)},         // もう過ぎた
		{EventID: 5, Name: "来週", Course: "物理", Due: at(30, 10, 0)},
	}
}

func TestMorning(t *testing.T) {
	s := at(28, 7, 0)
	n := Build(Morning, list(), s, at(28, 7, 1), jst)
	if n.Title != "☀️ 今日の締切 11/28(土)" || n.Key != "digest:morning:2026-11-28" || n.Kind != "digest_morning" {
		t.Errorf("title=%q key=%q kind=%q", n.Title, n.Key, n.Kind)
	}
	want := []string{"・12:00 小レポート［英語］", "・24:00 レポート課題3［情報システム論］"}
	if !reflect.DeepEqual(n.Lines, want) {
		t.Errorf("lines = %q", n.Lines)
	}
	if !n.ExpiresAt.Equal(s.Add(Window)) {
		t.Error("有効期限は指定時刻 + 3 時間")
	}
}

func TestNight(t *testing.T) {
	n := Build(Night, list(), at(28, 20, 0), at(28, 20, 0), jst)
	if n.Title != "🌙 今日の残りと明日の締切 11/28(土)" || n.Key != "digest:night:2026-11-28" {
		t.Errorf("title=%q key=%q", n.Title, n.Key)
	}
	want := []string{
		"【今日の残り】", "・24:00 レポート課題3［情報システム論］", "",
		"【明日】", "・24:00 演習5［プログラミング基礎］",
	}
	if !reflect.DeepEqual(n.Lines, want) {
		t.Errorf("lines = %q", n.Lines)
	}
}

func TestEmpty(t *testing.T) {
	m := Build(Morning, nil, at(28, 7, 0), at(28, 7, 0), jst)
	if !reflect.DeepEqual(m.Lines, []string{"今日締切の課題はありません 🎉"}) {
		t.Errorf("morning = %q", m.Lines)
	}
	n := Build(Night, nil, at(28, 20, 0), at(28, 20, 0), jst)
	if !reflect.DeepEqual(n.Lines, []string{"【今日の残り】", "ありません", "", "【明日】", "ありません"}) {
		t.Errorf("night = %q", n.Lines)
	}
}

func TestDueWeekly(t *testing.T) {
	fri := time.Date(2026, 12, 4, 20, 1, 0, 0, jst)
	if _, ok := DueWeekly(time.Friday, "20:00", fri, jst); !ok {
		t.Error("金曜 20:01 は送る")
	}
	if _, ok := DueWeekly(time.Friday, "20:00", fri.AddDate(0, 0, 1), jst); ok {
		t.Error("土曜は送らない")
	}
	if _, ok := DueWeekly(time.Friday, "", fri, jst); ok {
		t.Error("off")
	}
}

func TestWeekly(t *testing.T) {
	fri := time.Date(2026, 12, 4, 20, 0, 0, 0, jst) // 金曜
	list := []hope.Assignment{
		{Name: "今日", Course: "A", Due: time.Date(2026, 12, 4, 23, 59, 0, 0, jst)}, // 範囲外（今日）
		{Name: "土曜", Course: "B", Due: time.Date(2026, 12, 5, 12, 0, 0, 0, jst)},
		{Name: "月曜24時", Course: "C", Due: time.Date(2026, 12, 8, 0, 0, 0, 0, jst)}, // 12/7(月) の 24:00
		{Name: "次の日曜", Course: "D", Due: time.Date(2026, 12, 13, 23, 59, 0, 0, jst)},
		{Name: "次の日曜24時", Course: "E", Due: time.Date(2026, 12, 14, 0, 0, 0, 0, jst)}, // 12/13(日) の 24:00
		{Name: "範囲外", Course: "F", Due: time.Date(2026, 12, 14, 9, 0, 0, 0, jst)},
	}
	n := Build(Weekly, list, fri, fri, jst)
	if n.Title != "🗓 週のまとめ 12/5(土)〜12/13(日)" || n.Key != "digest:weekly:2026-12-04" || n.Kind != "digest_weekly" {
		t.Errorf("title=%q key=%q kind=%q", n.Title, n.Key, n.Kind)
	}
	want := []string{
		"締切 4 件",
		"", "【12/5(土)】", "・12:00 土曜［B］",
		"", "【12/7(月)】", "・24:00 月曜24時［C］",
		"", "【12/13(日)】", "・23:59 次の日曜［D］", "・24:00 次の日曜24時［E］",
	}
	if !reflect.DeepEqual(n.Lines, want) {
		t.Errorf("lines =\n%q\nwant\n%q", n.Lines, want)
	}
	if e := Build(Weekly, nil, fri, fri, jst); !reflect.DeepEqual(e.Lines, []string{"この期間に締切の課題はありません 🎉"}) {
		t.Errorf("0 件: %q", e.Lines)
	}
}
