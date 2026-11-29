package command

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/remind"
	"github.com/molk7i/kadai-bot/internal/store"
)

var jst = time.FixedZone("JST", 9*3600)

type env struct {
	h   *Handler
	now *time.Time
}

func newEnv(t *testing.T) env {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 14, 5, 0, 0, jst) // 日曜
	return env{h: &Handler{Store: st, Location: jst, Now: func() time.Time { return now }}, now: &now}
}

func (e env) say(t *testing.T, text string) string {
	t.Helper()
	r, ok := e.h.Handle(Request{Source: "discord", UserID: "u1", ChannelID: "c1", Text: text})
	if !ok {
		t.Fatalf("%q に返事がない", text)
	}
	return r.Text
}

func must(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("返事 %q に %q が含まれない", got, want)
	}
}

func TestOneShot(t *testing.T) {
	e := newEnv(t)
	must(t, e.say(t, "明日9時にレポート提出"), "11/30(月) 09:00 に「レポート提出」をリマインドします（1 番）")
	must(t, e.say(t, "30分後に洗濯物"), "11/29(日) 14:35 に「洗濯物」")
	l := e.say(t, "一覧")
	if strings.Index(l, "洗濯物") > strings.Index(l, "レポート") {
		t.Errorf("時刻順: %s", l)
	}
}

func TestAskTime(t *testing.T) {
	e := newEnv(t)
	must(t, e.say(t, "レポート提出"), "「レポート提出」を何時にリマインドしますか？")
	must(t, e.say(t, "あいうえお時"), "")
	must(t, e.say(t, "レポート提出"), "何時に")
	must(t, e.say(t, "明日の9時"), "「レポート提出」をリマインドします")
	if len(remind.List(e.h.Store, "discord", "u1")) != 1 {
		t.Error("1 件予約")
	}
}

func TestAskTimeThenCancelOrExpire(t *testing.T) {
	e := newEnv(t)
	e.say(t, "洗濯")
	must(t, e.say(t, "キャンセル"), "やめました")
	must(t, e.say(t, "キャンセル"), "やめる予約はありません")

	e.say(t, "洗濯")
	*e.now = e.now.Add(SessionTTL + time.Minute)
	must(t, e.say(t, "明日の9時"), "何をリマインドしますか") // 期限切れなので内容のない時刻として扱う
}

func TestChangeDelete(t *testing.T) {
	e := newEnv(t)
	e.say(t, "明日9時にレポート")
	must(t, e.say(t, "変更 1 明日の10時"), "1 番「レポート」を 11/30(月) 10:00 に変更しました")
	must(t, e.say(t, "変更 1 あとで"), "時刻が分かりませんでした")
	must(t, e.say(t, "変更 9 明日の10時"), "その番号の予約はありません")
	must(t, e.say(t, "削除 １"), "1 番「レポート」を削除しました") // 全角の数字
	must(t, e.say(t, "一覧"), "予約はありません")
}

func TestPastAndEmpty(t *testing.T) {
	e := newEnv(t)
	must(t, e.say(t, "今日の8時にご飯"), "過去の時刻です")
	must(t, e.say(t, "明日の9時"), "何をリマインドしますか")
	if _, ok := e.h.Handle(Request{Source: "discord", UserID: "u1", Text: "  "}); ok {
		t.Error("空なら返事しない")
	}
}

func TestSnooze(t *testing.T) {
	e := newEnv(t)
	e.h.Store.Update(func(s *store.State) error {
		s.Fired["m1"] = store.FiredReminder{Reminder: store.Reminder{ID: 7, Source: "discord", UserID: "u1", Content: "洗濯物"}}
		return nil
	})
	r, _ := e.h.Handle(Request{Source: "discord", UserID: "u1", ChannelID: "c1", Text: "スヌーズ", ReplyTo: "m1"})
	must(t, r.Text, "11/29(日) 14:15 に「洗濯物」")
	r, _ = e.h.Handle(Request{Source: "discord", UserID: "u1", ChannelID: "c1", Text: "1時間後", ReplyTo: "m1"})
	must(t, r.Text, "15:05 に「洗濯物」")
	r, _ = e.h.Handle(Request{Source: "discord", UserID: "u1", ChannelID: "c1", Text: "ありがとう", ReplyTo: "m1"})
	must(t, r.Text, "時刻が分かりませんでした")
	// 他人の通知への返信はスヌーズにしない
	r, _ = e.h.Handle(Request{Source: "discord", UserID: "u2", ChannelID: "c1", Text: "10分後", ReplyTo: "m1"})
	must(t, r.Text, "何をリマインドしますか")
}

func TestHelp(t *testing.T) {
	e := newEnv(t)
	must(t, e.say(t, "ヘルプ"), "使い方")
}
