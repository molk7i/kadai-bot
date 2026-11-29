package infer

import (
	"testing"
	"time"
)

var jst = time.FixedZone("JST", 9*3600)

// 基準日（課題の更新日時）：2026/11/13(金)
var base = time.Date(2026, 11, 13, 10, 0, 0, 0, jst)

func at(y, mo, d, h, mi int) time.Time { return time.Date(y, time.Month(mo), d, h, mi, 0, 0, jst) }

func TestParseConfident(t *testing.T) {
	tests := []struct {
		name string
		text string
		want time.Time
	}{
		{"月日と時刻", "レポートは11月20日 23:59までに提出すること。", at(2026, 11, 20, 23, 59)},
		{"スラッシュ", "提出期限：11/20 23:59", at(2026, 11, 20, 23, 59)},
		{"曜日つき", "締切は11月20日(金)17時まで", at(2026, 11, 20, 17, 0)},
		{"全角", "締切：１１／２０（金）１７：００", at(2026, 11, 20, 17, 0)},
		{"英語の曜日", "Deadline: 11/20 (Fri) 9:00", at(2026, 11, 20, 9, 0)},
		{"正午", "11月20日正午までに提出", at(2026, 11, 20, 12, 0)},
		{"時半", "11/20 の 21時半 まで", at(2026, 11, 20, 21, 30)},
		{"午後", "提出は11月20日 午後3時まで", at(2026, 11, 20, 15, 0)},
		{"24:00", "11/20 24:00 締切", at(2026, 11, 21, 0, 0)},
		{"年つき", "2026年12月1日 10:00 までに提出", at(2026, 12, 1, 10, 0)},
		{"年またぎ", "締切: 1/8 23:59", at(2027, 1, 8, 23, 59)},
		{"HTML", "<p>課題の締切は<strong>11/20</strong> 23:59 です</p>", at(2026, 11, 20, 23, 59)},
		{"同じ日時が 2 回", "11/20 23:59 締切。繰り返しますが11月20日 23:59 までです。", at(2026, 11, 20, 23, 59)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Parse(tt.text, base, jst)
			if r.Deadline == nil {
				t.Fatalf("自動登録されるはず: %+v", r.Candidates)
			}
			if !r.Deadline.At.Equal(tt.want) {
				t.Errorf("got %s, want %s", r.Deadline.At, tt.want)
			}
		})
	}
}

func TestParseNotConfident(t *testing.T) {
	tests := []struct {
		name       string
		text       string
		candidates int
	}{
		{"時刻なし", "11月20日までに提出", 1},
		{"キーワードなし", "11/20 23:59 に講義で説明します", 1},
		{"曜日が合わない", "締切は11月20日(月) 23:59", 0},
		{"相対表現", "来週月曜の 9:00 までに提出", 1},
		{"2 つの締切", "中間は11/20 23:59 まで、最終は12/4 23:59 まで提出", 2},
		{"不正な日付", "2/30 23:59 締切", 0},
		{"日付なし", "授業中に提出してください", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Parse(tt.text, base, jst)
			if r.Deadline != nil {
				t.Errorf("自動登録しない: %+v", *r.Deadline)
			}
			if len(r.Candidates) != tt.candidates {
				t.Errorf("候補 %d 件: %+v", len(r.Candidates), r.Candidates)
			}
		})
	}
}

func TestRelative(t *testing.T) {
	r := Parse("来週月曜の 9:00 までに提出", base, jst)
	if len(r.Candidates) != 1 || !r.Candidates[0].At.Equal(at(2026, 11, 16, 9, 0)) || r.Candidates[0].Exact {
		t.Errorf("来週月曜 = 11/16: %+v", r.Candidates)
	}
	r = Parse("今週金曜まで", base, jst)
	if !r.Candidates[0].At.Equal(at(2026, 11, 13, 23, 59)) || r.Candidates[0].HasTime {
		t.Errorf("今週金曜 = 11/13（時刻なしは 23:59）: %+v", r.Candidates)
	}
}

func TestSnippet(t *testing.T) {
	r := Parse("課題3について。レポートは11月20日 23:59までに提出すること。形式はPDF。", base, jst)
	if r.Deadline == nil || r.Deadline.Snippet == "" {
		t.Fatal("snippet")
	}
}
