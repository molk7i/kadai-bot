package format

import (
	"testing"
	"time"
)

var jst = time.FixedZone("JST", 9*3600)

func TestDue(t *testing.T) {
	tests := []struct {
		t    time.Time
		want string
	}{
		{time.Date(2026, 11, 28, 23, 59, 0, 0, jst), "11/28(土) 23:59"},
		{time.Date(2026, 11, 29, 0, 0, 0, 0, jst), "11/28(土) 24:00"},
		{time.Date(2026, 12, 1, 0, 0, 0, 0, jst), "11/30(月) 24:00"},
		{time.Date(2027, 1, 1, 0, 0, 0, 0, jst), "12/31(木) 24:00"},
		{time.Date(2026, 11, 30, 9, 5, 0, 0, jst), "11/30(月) 09:05"},
		// UTC で渡しても JST で表示する
		{time.Date(2026, 11, 28, 14, 59, 0, 0, time.UTC), "11/28(土) 23:59"},
	}
	for _, tt := range tests {
		if got := Due(tt.t, jst); got != tt.want {
			t.Errorf("Due(%s) = %s, want %s", tt.t, got, tt.want)
		}
	}
}

func TestRemaining(t *testing.T) {
	tests := map[time.Duration]string{
		-time.Minute:                    "締切を過ぎています",
		30 * time.Second:                "1分",
		20 * time.Second:                "1分未満",
		8 * time.Minute:                 "8分",
		time.Hour:                       "1時間",
		5*time.Hour + 12*time.Minute:    "5時間12分",
		58*time.Minute + 40*time.Second: "59分",
		24 * time.Hour:                  "1日",
		51 * time.Hour:                  "2日3時間",
		2*24*time.Hour + 10*time.Minute: "2日",
	}
	for d, want := range tests {
		if got := Remaining(d); got != want {
			t.Errorf("Remaining(%s) = %s, want %s", d, got, want)
		}
	}
}
