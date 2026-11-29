// Package command は Bot に届いたメッセージを解釈して返事を作る（FR-44）。
// Discord にも LINE にも依存しない。Bot の部品は Request を作って Handle を呼び、Response を送るだけ。
package command

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/remind"
	"github.com/molk7i/kadai-bot/internal/store"
	"github.com/molk7i/kadai-bot/internal/when"
)

// Request は届いたメッセージ。
type Request struct {
	Source    string // "discord"（将来 "line"）
	UserID    string
	ChannelID string
	Text      string
	ReplyTo   string // 返信先のメッセージ ID（スヌーズ用）
}

// Response は返事。Extra は続けて送る追加のメッセージ（長い説明文を分けて送るときなど）。
type Response struct {
	Text  string
	Extra []string
}

// SessionTTL は「何時に？」と聞いてから返事を待つ時間。
const SessionTTL = 10 * time.Minute

// Handler はメッセージを解釈する。複数のゴルーチンから呼んでよい。
type Handler struct {
	Store    *store.Store
	Location *time.Location
	Now      func() time.Time

	mu        sync.Mutex
	sessions  map[string]session           // 「何時に？」の返事待ち（Source+UserID ごと）
	lastLists map[string][]hope.Assignment // 最後に「課題」で見せた一覧（「詳細 番号」用）
}

type session struct {
	content string
	expires time.Time
}

var (
	reDetail   = regexp.MustCompile(`^詳細\s*(\d+)$`)
	reInferDel = regexp.MustCompile(`^推定(?:削除|取り消し|とりけし)\s*(\d+)$`)
	reDelete   = regexp.MustCompile(`^(?:削除|消して|けして)\s*(\d+)$`)
	reChange   = regexp.MustCompile(`^変更\s*(\d+)\s+(.+)$`)
)

// Handle はメッセージを解釈して返事を返す。返事が要らなければ ok=false。
func (h *Handler) Handle(req Request) (Response, bool) {
	text := normalize(req.Text)
	if text == "" {
		return Response{}, false
	}
	now := h.Now()
	key := req.Source + ":" + req.UserID

	switch text {
	case "ヘルプ", "help", "使い方", "？", "?":
		return reply(helpText), true
	case "キャンセル", "やめて", "やめる", "取り消し", "とりけし":
		if h.takeSession(key, now) != nil {
			return reply("入力中の予約をやめました。"), true
		}
		return reply("やめる予約はありません。予約を消すときは「一覧」で番号を確かめて「削除 番号」と送ってください。"), true
	case "一覧", "リスト", "予約":
		return reply(h.list(req)), true
	case "課題", "かだい", "締切", "しめきり":
		return reply(h.assignments(key, now)), true
	case "推定一覧", "推定":
		return reply(h.inferredList()), true
	}
	if m := reDetail.FindStringSubmatch(text); m != nil {
		no, _ := strconv.Atoi(m[1])
		return h.detail(key, no, now), true
	}
	if m := reInferDel.FindStringSubmatch(text); m != nil {
		no, _ := strconv.Atoi(m[1])
		return reply(h.inferredDelete(no)), true
	}
	if m := reDelete.FindStringSubmatch(text); m != nil {
		id, _ := strconv.Atoi(m[1])
		r, err := remind.Delete(h.Store, req.Source, req.UserID, id)
		if err != nil {
			return reply(errText(err)), true
		}
		return reply(fmt.Sprintf("🗑 %d 番「%s」を削除しました。", r.ID, r.Content)), true
	}
	if m := reChange.FindStringSubmatch(text); m != nil {
		id, _ := strconv.Atoi(m[1])
		at, err := when.ParseOnly(m[2], now, h.Location)
		if err != nil {
			return reply(errText(err) + "\n例: 変更 3 明日の10時"), true
		}
		r, err := remind.Change(h.Store, req.Source, req.UserID, id, at)
		if err != nil {
			return reply(errText(err)), true
		}
		return reply(fmt.Sprintf("✏️ %d 番「%s」を %s に変更しました。", r.ID, r.Content, format.Due(r.At, h.Location))), true
	}

	// 通知への返信：スヌーズ
	if req.ReplyTo != "" {
		if f, ok := remind.Fired(h.Store, req.ReplyTo); ok && f.UserID == req.UserID {
			at := now.Add(remind.DefaultSnooze).Truncate(time.Minute)
			if text != "スヌーズ" && text != "snooze" {
				var err error
				if at, err = when.ParseOnly(text, now, h.Location); err != nil {
					return reply(errText(err) + "\n例: 10分後 / 明日の9時 / スヌーズ（10分後）"), true
				}
			}
			return h.add(req, f.Content, at)
		}
	}

	// 「何時に？」への返事
	if s := h.peekSession(key, now); s != nil {
		at, err := when.ParseOnly(text, now, h.Location)
		if err == nil {
			h.takeSession(key, now)
			return h.add(req, s.content, at)
		}
		if !errors.Is(err, when.ErrNoTime) {
			return reply(errText(err)), true
		}
		// 時刻でなければ、別の新しい予約として扱う（下へ）
		h.takeSession(key, now)
	}

	// 「明日9時にレポート」
	at, rest, err := when.Parse(text, now, h.Location)
	switch {
	case err == nil && rest != "":
		return h.add(req, rest, at)
	case err == nil:
		return reply("何をリマインドしますか？ 内容も書いてください。\n例: 明日9時にレポート提出"), true
	case errors.Is(err, when.ErrPast):
		return reply(errText(err)), true
	}

	// 時刻が無い → 内容として受け取り、時刻を聞く
	if len([]rune(text)) > remind.MaxContent {
		return reply(fmt.Sprintf("内容は %d 文字までにしてください。", remind.MaxContent)), true
	}
	h.setSession(key, session{content: text, expires: now.Add(SessionTTL)})
	return reply(fmt.Sprintf("「%s」を何時にリマインドしますか？\n例: 明日の9時 / 30分後 / 月曜の18時（やめるときは「キャンセル」）", text)), true
}

func (h *Handler) add(req Request, content string, at time.Time) (Response, bool) {
	r, err := remind.Add(h.Store, store.Reminder{
		Source: req.Source, UserID: req.UserID, ChannelID: req.ChannelID,
		Content: content, At: at, CreatedAt: h.Now(),
	})
	if err != nil {
		return reply(errText(err)), true
	}
	return reply(fmt.Sprintf("⏰ %s に「%s」をリマインドします（%d 番）", format.Due(r.At, h.Location), r.Content, r.ID)), true
}

func (h *Handler) list(req Request) string {
	rs := remind.List(h.Store, req.Source, req.UserID)
	if len(rs) == 0 {
		return "予約はありません。\n例: 明日9時にレポート提出"
	}
	lines := []string{"📋 予約の一覧"}
	for _, r := range rs {
		lines = append(lines, fmt.Sprintf("%d. %s　%s", r.ID, format.Due(r.At, h.Location), r.Content))
	}
	lines = append(lines, "", "変更: 「変更 番号 明日の10時」　削除: 「削除 番号」")
	return strings.Join(lines, "\n")
}

func (h *Handler) setSession(key string, s session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions == nil {
		h.sessions = map[string]session{}
	}
	h.sessions[key] = s
}

func (h *Handler) peekSession(key string, now time.Time) *session {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[key]
	if !ok || now.After(s.expires) {
		delete(h.sessions, key)
		return nil
	}
	return &s
}

func (h *Handler) takeSession(key string, now time.Time) *session {
	s := h.peekSession(key, now)
	h.mu.Lock()
	delete(h.sessions, key)
	h.mu.Unlock()
	return s
}

func errText(err error) string {
	switch {
	case errors.Is(err, when.ErrPast):
		return "⚠️ 過去の時刻です。これから先の時刻を指定してください。"
	case errors.Is(err, when.ErrNoTime):
		return "⚠️ 時刻が分かりませんでした。"
	}
	return "⚠️ " + err.Error()
}

func reply(s string) Response { return Response{Text: s} }

func normalize(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= '０' && r <= '９':
			return r - '０' + '0'
		case r == '　':
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

const helpText = `📖 使い方
・予約: 「明日9時にレポート」「30分後に洗濯物」「月曜の18時、バイト」
　　　　内容だけ送ると「何時に？」と聞き返します（やめるときは「キャンセル」）
・一覧: 「一覧」
・変更: 「変更 3 明日の10時」
・削除: 「削除 3」
・スヌーズ: 届いたリマインドに「10分後」「明日の9時」「スヌーズ」と返信
・課題: 今週（日曜 24:00 まで）の未提出の課題（「詳細 番号」で説明文）
・推定一覧 / 推定削除 3: 説明文から読み取った締切の確認・取り消し

時刻の書き方: 明日の9時 / 10/12 9:00 / 12月3日の13時 / 来週の水曜 10時 / 午後3時 / 21時半 / 1時間半後 / 3日後`
