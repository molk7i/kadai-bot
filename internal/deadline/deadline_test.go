package deadline

import (
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/notify"
)

var jst = time.FixedZone("JST", 9*3600)

var ths = []time.Duration{time.Hour, 24 * time.Hour} // 短い順で渡しても長い順に扱う

func assign(id int, due time.Time) hope.Assignment {
	return hope.Assignment{EventID: id, InstanceID: id * 10, Name: "レポート課題3", Course: "情報システム論", Due: due, URL: "https://hope/x"}
}

func TestPlanThresholds(t *testing.T) {
	due := time.Date(2026, 11, 28, 23, 59, 0, 0, jst)
	tests := []struct {
		name      string
		now       time.Time
		wantKind  string
		wantAlso  []string
		wantLevel notify.Level
	}{
		{"25 時間前は何も出ない", due.Add(-25 * time.Hour), "", nil, 0},
		{"ちょうど 24 時間前", due.Add(-24 * time.Hour), "deadline_24h", nil, notify.Medium},
		{"5 時間前（停止明け）は 24 時間前だけ", due.Add(-5 * time.Hour), "deadline_24h", nil, notify.Medium},
		{"1 時間前", due.Add(-time.Hour), "deadline_1h", []string{"deadline:1:" + itoa(due.Unix()) + ":24h"}, notify.High},
		{"10 分前", due.Add(-10 * time.Minute), "deadline_1h", []string{"deadline:1:" + itoa(due.Unix()) + ":24h"}, notify.High},
		{"締切ちょうどは出ない", due, "", nil, 0},
		{"締切後は出ない", due.Add(time.Minute), "", nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Plan([]hope.Assignment{assign(1, due)}, ths, tt.now, jst)
			if tt.wantKind == "" {
				if len(got) != 0 {
					t.Fatalf("出ないはず: %+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("1 件出るはず: %+v", got)
			}
			n := got[0].Notification
			if n.Kind != tt.wantKind || !reflect.DeepEqual(n.AlsoMark, tt.wantAlso) || n.Level != tt.wantLevel {
				t.Errorf("kind=%s also=%v level=%v", n.Kind, n.AlsoMark, n.Level)
			}
			if !n.ExpiresAt.Equal(due) {
				t.Error("有効期限は締切")
			}
		})
	}
}

func TestPlanContent(t *testing.T) {
	due := time.Date(2026, 11, 29, 0, 0, 0, 0, jst)
	got := Plan([]hope.Assignment{assign(7, due)}, ths, due.Add(-58*time.Minute), jst)
	n := got[0].Notification
	if n.Title != "⏰ 締切1時間前" {
		t.Errorf("title = %s", n.Title)
	}
	want := []string{"レポート課題3", "情報システム論", "締切: 11/28(土) 24:00（あと 58分）"}
	if !reflect.DeepEqual(n.Lines, want) {
		t.Errorf("lines = %q", n.Lines)
	}
	if n.Key != "deadline:7:"+itoa(due.Unix())+":1h" || n.URL != "https://hope/x" {
		t.Errorf("key=%s url=%s", n.Key, n.URL)
	}
	if got[0].Assignment.InstanceID != 70 {
		t.Error("元の課題を返す（提出確認に使う）")
	}

	got = Plan([]hope.Assignment{assign(7, due)}, ths, due.Add(-20*time.Hour), jst)
	if got[0].Notification.Title != "📅 締切24時間前" {
		t.Errorf("title = %s", got[0].Notification.Title)
	}
}

func TestPlanSortedAndMinutes(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, jst)
	list := []hope.Assignment{assign(1, now.Add(80*time.Minute)), assign(2, now.Add(30*time.Minute))}
	got := Plan(list, []time.Duration{90 * time.Minute}, now, jst)
	if len(got) != 2 || got[0].Assignment.EventID != 2 {
		t.Fatalf("締切の早い順: %+v", got)
	}
	if got[0].Notification.Kind != "deadline_90m" || got[0].Notification.Title != "📅 締切90分前" {
		t.Errorf("分単位の閾値: %s %s", got[0].Notification.Kind, got[0].Notification.Title)
	}
}

func TestThreeDays(t *testing.T) {
	due := time.Date(2026, 12, 4, 23, 59, 0, 0, jst)
	all := []time.Duration{72 * time.Hour, 24 * time.Hour, time.Hour}
	got := Plan([]hope.Assignment{assign(1, due)}, all, due.Add(-70*time.Hour), jst)
	if len(got) != 1 || got[0].Notification.Kind != "deadline_72h" || got[0].Notification.Title != "📅 締切3日前" {
		t.Fatalf("3 日前: %+v", got)
	}
	if got[0].Notification.Level != notify.Medium || got[0].Notification.Lines[2] != "締切: 12/4(金) 23:59（あと 2日22時間）" {
		t.Errorf("中身: %+v", got[0].Notification)
	}
	got = Plan([]hope.Assignment{assign(1, due)}, all, due.Add(-30*time.Minute), jst)
	if len(got[0].Notification.AlsoMark) != 2 {
		t.Errorf("1 時間前を送ったら 3 日前・24 時間前も送信済み: %v", got[0].Notification.AlsoMark)
	}
}

func TestKeyChangesWhenDueChanges(t *testing.T) {
	a := assign(1, time.Unix(1000, 0))
	b := a
	b.Due = time.Unix(2000, 0) // 締切延長
	if Key(a, time.Hour) == Key(b, time.Hour) {
		t.Error("締切が変わったら別のキー（新しい締切でもう一度知らせる）")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
