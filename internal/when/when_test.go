package when

import (
	"errors"
	"testing"
	"time"
)

var jst = time.FixedZone("JST", 9*3600)

// 基準：2026/11/29(日) 14:05
var now = time.Date(2026, 11, 29, 14, 5, 30, 0, jst)

func at(mo, d, h, mi int) time.Time { return time.Date(2026, time.Month(mo), d, h, mi, 0, 0, jst) }

func TestParse(t *testing.T) {
	tests := []struct {
		in   string
		want time.Time
		rest string
	}{
		{"明日の9時", at(11, 30, 9, 0), ""},
		{"明日9時にレポート", at(11, 30, 9, 0), "レポート"},
		{"あした 21時半 洗濯", at(11, 30, 21, 30), "洗濯"},
		{"明後日", at(12, 1, 9, 0), ""},
		{"10/12 9:00", time.Date(2027, 10, 12, 9, 0, 0, 0, jst), ""},
		{"12/1 9:00 提出", at(12, 1, 9, 0), "提出"},
		{"12月3日の13時", at(12, 3, 13, 0), ""},
		{"月曜の18時、バイト", at(11, 30, 18, 0), "バイト"},
		{"来週の水曜 10時", at(12, 2, 10, 0), ""},
		{"日曜の15時", at(11, 29, 15, 0), ""},
		{"日曜の14時", at(12, 6, 14, 0), ""}, // 今日の 14 時は過ぎたので来週
		{"午後3時", at(11, 29, 15, 0), ""},
		{"21時半", at(11, 29, 21, 30), ""},
		{"9時", at(11, 30, 9, 0), ""}, // 今日の 9 時は過ぎたので明日
		{"正午に昼休み", at(11, 30, 12, 0), "昼休み"},
		{"30分後に洗濯物", at(11, 29, 14, 35), "洗濯物"},
		{"1時間半後", at(11, 29, 15, 35), ""},
		{"2時間15分後", at(11, 29, 16, 20), ""},
		{"3日後", at(12, 2, 14, 5), ""},
		{"１０分後", at(11, 29, 14, 15), ""},
		{"夜8時", at(11, 29, 20, 0), ""},
	}
	for _, tt := range tests {
		got, rest, err := Parse(tt.in, now, jst)
		if err != nil {
			t.Errorf("%q: %v", tt.in, err)
			continue
		}
		if !got.Equal(tt.want) || rest != tt.rest {
			t.Errorf("%q → %s %q, want %s %q", tt.in, got.Format("01/02 15:04"), rest, tt.want.Format("01/02 15:04"), tt.rest)
		}
	}
}

func TestParseErrors(t *testing.T) {
	tests := map[string]error{
		"レポート提出":  ErrNoTime,
		"今日の8時":   ErrPast,
		"2/30 9時": ErrNoTime,
		"0分後":     ErrNoTime,
		"25時":     ErrNoTime,
	}
	for in, want := range tests {
		if _, _, err := Parse(in, now, jst); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", in, err, want)
		}
	}
}

func TestParseOnly(t *testing.T) {
	if got, err := ParseOnly("明日の10時", now, jst); err != nil || !got.Equal(at(11, 30, 10, 0)) {
		t.Errorf("%s %v", got, err)
	}
	if got, err := ParseOnly("明日の10時に", now, jst); err != nil || !got.Equal(at(11, 30, 10, 0)) {
		t.Errorf("末尾の「に」は許す: %s %v", got, err)
	}
	if _, err := ParseOnly("明日の10時にレポート", now, jst); !errors.Is(err, ErrNoTime) {
		t.Errorf("内容が付いていたら時刻だけではない: %v", err)
	}
}
