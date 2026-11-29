package notify

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/store"
)

// fakeSender は送られた通知を記録する。failAfter 件目以降は失敗する（-1 なら失敗しない）。
type fakeSender struct {
	name      string
	got       [][]Notification
	failAfter int
}

func (f *fakeSender) Name() string { return f.name }

func (f *fakeSender) Send(_ context.Context, ns []Notification) ([]string, error) {
	f.got = append(f.got, ns)
	var sent []string
	for i, n := range ns {
		if f.failAfter >= 0 && i >= f.failAfter {
			return sent, errors.New("送信失敗")
		}
		sent = append(sent, n.Key)
	}
	return sent, nil
}

func (f *fakeSender) keys(call int) []string {
	var ks []string
	for _, n := range f.got[call] {
		ks = append(ks, n.Key)
	}
	return ks
}

type kinds map[string]bool

func (k kinds) Has(kind string) bool { return k["all"] || k[kind] }

type env struct {
	r       *Router
	discord *fakeSender
	line    *fakeSender
	now     *time.Time
}

func newEnv(t *testing.T) env {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 28, 22, 59, 0, 0, time.UTC)
	d := &fakeSender{name: Discord, failAfter: -1}
	l := &fakeSender{name: LINE, failAfter: -1}
	return env{
		r: &Router{
			Routes: []Route{
				{Sender: d, Events: kinds{"all": true}},
				{Sender: l, Events: kinds{"deadline_1h": true, "digest_morning": true}},
			},
			Store: st,
			Now:   func() time.Time { return now },
		},
		discord: d, line: l, now: &now,
	}
}

func n(kind, key string) Notification { return Notification{Kind: kind, Key: key, Title: key} }

func TestRoutesByKind(t *testing.T) {
	e := newEnv(t)
	res, err := e.r.Deliver(context.Background(), []Notification{
		n("deadline_24h", "d:1:24h"),
		n("deadline_1h", "d:2:1h"),
		n("new_item", "new:3"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.discord.keys(0); !reflect.DeepEqual(got, []string{"d:1:24h", "d:2:1h", "new:3"}) {
		t.Errorf("Discord は全部: %v", got)
	}
	if got := e.line.keys(0); !reflect.DeepEqual(got, []string{"d:2:1h"}) {
		t.Errorf("LINE は設定した種類だけ: %v", got)
	}
	if len(res) != 2 || res[0].Sent != 3 || res[1].Sent != 1 {
		t.Errorf("results = %+v", res)
	}
}

func TestNoDuplicateAcrossCalls(t *testing.T) {
	e := newEnv(t)
	ns := []Notification{n("deadline_1h", "d:2:1h")}
	e.r.Deliver(context.Background(), ns)
	res, _ := e.r.Deliver(context.Background(), ns)
	if len(e.discord.got) != 1 || len(e.line.got) != 1 || len(res) != 0 {
		t.Errorf("2 回目は送らない: discord %d 回, line %d 回", len(e.discord.got), len(e.line.got))
	}
}

func TestOneDestFailsOtherIsNotResent(t *testing.T) {
	e := newEnv(t)
	e.line.failAfter = 0 // LINE だけ失敗
	ns := []Notification{n("deadline_1h", "d:2:1h")}

	_, err := e.r.Deliver(context.Background(), ns)
	if err == nil {
		t.Fatal("LINE の失敗がエラーとして返るはず")
	}
	// 次の回：LINE が直った
	e.line.failAfter = -1
	if _, err := e.r.Deliver(context.Background(), ns); err != nil {
		t.Fatal(err)
	}
	if len(e.discord.got) != 1 {
		t.Errorf("Discord には二重に送らない: %d 回", len(e.discord.got))
	}
	if len(e.line.got) != 2 || e.line.keys(1)[0] != "d:2:1h" {
		t.Errorf("LINE は再送する: %v", e.line.got)
	}
}

func TestPartialFailureRecordsOnlySent(t *testing.T) {
	e := newEnv(t)
	e.discord.failAfter = 1 // 1 件目だけ送れる
	ns := []Notification{n("new_item", "a"), n("new_item", "b"), n("new_item", "c")}
	res, err := e.r.Deliver(context.Background(), ns)
	if err == nil || res[0].Sent != 1 || res[0].Pending != 3 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	e.discord.failAfter = -1
	e.r.Deliver(context.Background(), ns)
	if got := e.discord.keys(1); !reflect.DeepEqual(got, []string{"b", "c"}) {
		t.Errorf("送れなかった分だけ再送: %v", got)
	}
}

func TestExpiredIsNotSent(t *testing.T) {
	e := newEnv(t)
	past := n("deadline_1h", "old")
	past.ExpiresAt = *e.now
	future := n("deadline_1h", "new")
	future.ExpiresAt = e.now.Add(time.Minute)
	e.r.Deliver(context.Background(), []Notification{past, future})
	if got := e.discord.keys(0); !reflect.DeepEqual(got, []string{"new"}) {
		t.Errorf("期限切れは送らない: %v", got)
	}
}

func TestAlsoMark(t *testing.T) {
	e := newEnv(t)
	oneHour := n("deadline_1h", "d:9:1h")
	oneHour.AlsoMark = []string{"d:9:24h"}
	e.r.Deliver(context.Background(), []Notification{oneHour})
	// 1 時間前を送ったあとに 24 時間前が来ても送らない（FR-11）
	e.r.Deliver(context.Background(), []Notification{n("deadline_24h", "d:9:24h")})
	if len(e.discord.got) != 1 {
		t.Errorf("24 時間前は送信済み扱い: %v", e.discord.got)
	}
}

func TestOnlyTo(t *testing.T) {
	e := newEnv(t)
	warn := n("line_quota", "quota:saving:2026-11")
	warn.OnlyTo = Discord
	e.r.Deliver(context.Background(), []Notification{warn})
	if len(e.discord.got) != 1 || len(e.line.got) != 0 {
		t.Errorf("OnlyTo の送り先にだけ: discord=%v line=%v", e.discord.got, e.line.got)
	}
}

func TestDuplicateKeysInOneCall(t *testing.T) {
	e := newEnv(t)
	e.r.Deliver(context.Background(), []Notification{n("new_item", "x"), n("new_item", "x")})
	if len(e.discord.keys(0)) != 1 {
		t.Errorf("同じキーは 1 回だけ: %v", e.discord.keys(0))
	}
}

func TestEmptyKeyIsIgnored(t *testing.T) {
	e := newEnv(t)
	res, _ := e.r.Deliver(context.Background(), []Notification{n("new_item", "")})
	if len(res) != 0 {
		t.Error("キーの無い通知は送らない（重複を防げないため）")
	}
}

func TestNeedsSending(t *testing.T) {
	e := newEnv(t)
	x := n("deadline_1h", "x")
	if !e.r.NeedsSending(x) {
		t.Error("未送信なら true")
	}
	e.line.failAfter = 0
	e.r.Deliver(context.Background(), []Notification{x})
	if !e.r.NeedsSending(x) {
		t.Error("LINE がまだなら true")
	}
	e.line.failAfter = -1
	e.r.Deliver(context.Background(), []Notification{x})
	if e.r.NeedsSending(x) {
		t.Error("全部送ったら false")
	}
	if e.r.NeedsSending(n("unknown_kind", "y")) == false {
		t.Error("Discord は all なので true")
	}
}

func TestNotTo(t *testing.T) {
	e := newEnv(t)
	d := n("digest_morning", "forum_digest:x")
	d.NotTo = Discord
	e.r.Deliver(context.Background(), []Notification{d})
	if len(e.discord.got) != 0 || len(e.line.got) != 1 {
		t.Errorf("NotTo の送り先には送らない: discord=%v line=%v", e.discord.got, e.line.got)
	}
}
