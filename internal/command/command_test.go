package command

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/infer"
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

func TestKadai(t *testing.T) {
	e := newEnv(t) // 2026/11/29(日) 14:05
	e.h.Store.Update(func(s *store.State) error {
		s.HopeCache.FetchedAt = e.now.Add(-10 * time.Minute)
		s.HopeCache.Assignments = []hope.Assignment{
			{Name: "今日", Course: "A", Due: time.Date(2026, 11, 29, 23, 59, 0, 0, jst)},
			{Name: "日曜24時", Course: "B", Due: time.Date(2026, 11, 30, 0, 0, 0, 0, jst)},
			{Name: "来週", Course: "C", Due: time.Date(2026, 11, 30, 9, 0, 0, 0, jst)},
			{Name: "過去", Course: "D", Due: time.Date(2026, 11, 29, 9, 0, 0, 0, jst)},
		}
		s.Inferred["assign:1"] = &store.Inferred{No: 1, AssignID: 1, Name: "推定", Course: "E", Due: time.Date(2026, 11, 29, 20, 0, 0, 0, jst)}
		return nil
	})
	r := e.say(t, "課題")
	must(t, r, "今週（11/29(日) 24:00 まで）の未提出の課題: 3 件")
	must(t, r, "1. 11/29(日) 20:00　推定（説明文から推定）［E］")
	must(t, r, "「詳細 番号」")
	must(t, r, "13:55 時点の HOPE の情報")
	if strings.Contains(r, "来週") || strings.Contains(r, "過去") {
		t.Errorf("今週の未来の分だけ: %s", r)
	}
	if strings.Index(r, "推定") > strings.Index(r, "今日") {
		t.Errorf("締切順: %s", r)
	}
}

func TestKadaiEmptyOnWeekday(t *testing.T) {
	e := newEnv(t)
	*e.now = time.Date(2026, 11, 25, 10, 0, 0, 0, jst) // 水曜
	r := e.say(t, "課題")
	must(t, r, "11/29(日) 24:00 まで")
	must(t, r, "ありません")
}

func TestInferred(t *testing.T) {
	e := newEnv(t)
	must(t, e.say(t, "推定一覧"), "ありません")
	e.h.Store.Update(func(s *store.State) error {
		s.Inferred["assign:5"] = &store.Inferred{No: 2, AssignID: 5, Name: "レポート4", Course: "情報", Due: time.Date(2026, 12, 4, 23, 59, 0, 0, jst)}
		s.Inferred["assign:6"] = &store.Inferred{No: 3, AssignID: 6, Name: "演習", Course: "数学", Due: time.Date(2026, 12, 1, 9, 0, 0, 0, jst),
			HopeDue: time.Date(2026, 12, 8, 9, 0, 0, 0, jst)}
		return nil
	})
	l := e.say(t, "推定一覧")
	must(t, l, "2. 12/4(金) 23:59　レポート4［情報］")
	must(t, l, "（HOPE の締切: 12/8(火) 09:00）")
	must(t, e.say(t, "推定削除 2"), "2 番「レポート4」の推定締切を取り消しました")
	must(t, e.say(t, "推定削除 2"), "もう取り消してあります")
	must(t, e.say(t, "推定削除 9"), "9 番の推定締切はありません")
	must(t, e.say(t, "推定一覧"), "※取り消し済み")
	var s store.State
	e.h.Store.View(func(st *store.State) { s = *st })
	if len(infer.Active(&s)) != 1 {
		t.Error("取り消したものは通知の対象から外れる")
	}
}

func TestDetail(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("あ", 1700) + "\n" + strings.Repeat("い", 500)
	e.h.Store.Update(func(s *store.State) error {
		s.HopeCache.Assignments = []hope.Assignment{
			{InstanceID: 10, Name: "短い", Course: "A", Due: e.now.Add(2 * time.Hour), URL: "https://hope/10"},
			{InstanceID: 20, Name: "長い", Course: "B", Due: e.now.Add(3 * time.Hour), URL: "https://hope/20"},
			{InstanceID: 30, Name: "未取得", Course: "C", Due: e.now.Add(4 * time.Hour)},
			{InstanceID: 40, Name: "空", Course: "D", Due: e.now.Add(5 * time.Hour)},
		}
		s.Descriptions[10] = store.Description{Name: "短い", Text: "12/4 までに PDF で提出"}
		s.Descriptions[20] = store.Description{Name: "長い", Text: long}
		s.Descriptions[40] = store.Description{Name: "空", Text: ""}
		return nil
	})
	e.say(t, "課題")
	r, _ := e.h.Handle(Request{Source: "discord", UserID: "u1", Text: "詳細 1"})
	must(t, r.Text, "📄 短い［A］")
	must(t, r.Text, "https://hope/10")
	must(t, r.Text, "12/4 までに PDF で提出")
	if len(r.Extra) != 0 {
		t.Errorf("短ければ 1 通: %d", len(r.Extra))
	}
	r, _ = e.h.Handle(Request{Source: "discord", UserID: "u1", Text: "詳細２"}) // 全角・空白なし
	if len(r.Extra) != 1 || !strings.HasPrefix(r.Extra[0], "いい") {
		t.Errorf("長ければ改行で分けて続けて送る: extra=%d", len(r.Extra))
	}
	must(t, e.say(t, "詳細 3"), "まだ取得できていません")
	must(t, e.say(t, "詳細 4"), "説明文はありません")
	must(t, e.say(t, "詳細 9"), "9 番の課題はありません")
}

func TestDetailWithoutListFirst(t *testing.T) {
	e := newEnv(t)
	e.h.Store.Update(func(s *store.State) error {
		s.HopeCache.Assignments = []hope.Assignment{{InstanceID: 10, Name: "課題", Due: e.now.Add(time.Hour)}}
		s.Descriptions[10] = store.Description{Text: "本文"}
		return nil
	})
	must(t, e.say(t, "詳細 1"), "本文")
}
