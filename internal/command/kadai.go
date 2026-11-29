package command

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/molk7i/kadai-bot/internal/format"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/htmltext"
	"github.com/molk7i/kadai-bot/internal/infer"
	"github.com/molk7i/kadai-bot/internal/store"
)

// assignments は今週（日曜 24:00 まで）の未提出の課題（FR-42）。
// HOPE から最後に取得した一覧と、説明文から読み取った締切を使う（HOPE には問い合わせない）。
func (h *Handler) assignments(key string, now time.Time) string {
	l := now.In(h.Location)
	today := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, h.Location)
	end := today.AddDate(0, 0, (7-int(l.Weekday()))%7+1) // 次の月曜 0:00 ＝ 日曜 24:00

	var list []hope.Assignment
	var fetched time.Time
	h.Store.View(func(s *store.State) {
		list = append(append(list, s.HopeCache.Assignments...), infer.Active(s)...)
		fetched = s.HopeCache.FetchedAt
	})
	var week []hope.Assignment
	for _, a := range list {
		if a.Due.After(now) && !a.Due.After(end) {
			week = append(week, a)
		}
	}
	sort.SliceStable(week, func(i, j int) bool { return week[i].Due.Before(week[j].Due) })
	h.mu.Lock()
	if h.lastLists == nil {
		h.lastLists = map[string][]hope.Assignment{}
	}
	h.lastLists[key] = week
	h.mu.Unlock()

	lines := []string{fmt.Sprintf("📚 今週（%s まで）の未提出の課題: %d 件", format.Due(end, h.Location), len(week))}
	if len(week) == 0 {
		lines = append(lines, "ありません 🎉")
	}
	for i, a := range week {
		lines = append(lines, fmt.Sprintf("%d. %s　%s［%s］（あと %s）", i+1, format.Due(a.Due, h.Location), a.Name, a.Course, format.Remaining(a.Due.Sub(now))))
	}
	if len(week) > 0 {
		lines = append(lines, "", "説明文は「詳細 番号」で見られます。")
	}
	if !fetched.IsZero() {
		lines = append(lines, "", fmt.Sprintf("（%s 時点の HOPE の情報）", fetched.In(h.Location).Format("1/2 15:04")))
	}
	return strings.Join(lines, "\n")
}

// inferredList は説明文から読み取った締切の一覧（FR-43）。
func (h *Handler) inferredList() string {
	var es []store.Inferred
	h.Store.View(func(s *store.State) {
		for _, e := range s.Inferred {
			es = append(es, *e)
		}
	})
	if len(es) == 0 {
		return "説明文から読み取った締切はありません。"
	}
	sort.Slice(es, func(i, j int) bool { return es[i].No < es[j].No })
	lines := []string{"🔎 説明文から読み取った締切"}
	for _, e := range es {
		line := fmt.Sprintf("%d. %s　%s［%s］", e.No, format.Due(e.Due, h.Location), e.Name, e.Course)
		if !e.HopeDue.IsZero() {
			line += "（HOPE の締切: " + format.Due(e.HopeDue, h.Location) + "）"
		}
		if e.Removed {
			line += "　※取り消し済み"
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", "読み間違いは「推定削除 番号」で取り消せます。")
	return strings.Join(lines, "\n")
}

// inferredDelete は推定締切を取り消す（以後、その締切では通知しない）。
func (h *Handler) inferredDelete(no int) string {
	var name string
	var already bool
	h.Store.Update(func(s *store.State) error {
		for _, e := range s.Inferred {
			if e.No == no {
				name, already = e.Name, e.Removed
				e.Removed = true
			}
		}
		return nil
	})
	switch {
	case name == "":
		return fmt.Sprintf("⚠️ %d 番の推定締切はありません。「推定一覧」で番号を確かめてください。", no)
	case already:
		return fmt.Sprintf("%d 番「%s」はもう取り消してあります。", no, name)
	}
	return fmt.Sprintf("🗑 %d 番「%s」の推定締切を取り消しました。この締切では通知しません。", no, name)
}

// detailChunk は 1 通の文字数（Discord の上限 2,000 文字に余裕を持たせる）。
const detailChunk = 1800

// detail は最後に「課題」で見せた一覧の no 番の説明文を返す。
func (h *Handler) detail(key string, no int, now time.Time) Response {
	h.mu.Lock()
	list := h.lastLists[key]
	h.mu.Unlock()
	if list == nil {
		h.assignments(key, now) // まだ一覧を見ていなければ、今の一覧で番号を付ける
		h.mu.Lock()
		list = h.lastLists[key]
		h.mu.Unlock()
	}
	if no < 1 || no > len(list) {
		return reply(fmt.Sprintf("⚠️ %d 番の課題はありません。「課題」で番号を確かめてください。", no))
	}
	a := list[no-1]
	var d store.Description
	var ok bool
	h.Store.View(func(s *store.State) { d, ok = s.Descriptions[a.InstanceID] })

	head := fmt.Sprintf("📄 %s［%s］\n締切: %s（あと %s）\n%s", a.Name, a.Course, format.Due(a.Due, h.Location), format.Remaining(a.Due.Sub(now)), a.URL)
	switch {
	case !ok:
		return reply(head + "\n\n説明文はまだ取得できていません（1 時間以内に取得します）。")
	case d.Text == "":
		return reply(head + "\n\n説明文はありません。")
	}
	parts := htmltext.Split(d.Text, detailChunk)
	return Response{Text: head + "\n\n" + parts[0], Extra: parts[1:]}
}
