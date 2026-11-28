package hope

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Assignment はアプリで扱う「未提出の課題」1 件。
type Assignment struct {
	EventID    int       `json:"id"`       // カレンダーイベントの ID
	CMID       int       `json:"cmid"`     // コースモジュール ID（URL の id）
	InstanceID int       `json:"instance"` // 課題の ID（mod_assign の assignid）
	Module     string    `json:"module"`   // "assign" など
	Name       string    `json:"name"`     // 課題名
	CourseID   int       `json:"course_id"`
	Course     string    `json:"course"` // 科目名
	Due        time.Time `json:"due"`
	URL        string    `json:"url"`
}

// event は core_calendar_get_action_events_by_timesort の 1 件（使う項目だけ）。
type event struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`         // 例: 「レポート課題3 の期限」
	ActivityName string `json:"activityname"` // 例: 「レポート課題3」（Moodle 4.0 以降）
	ModuleName   string `json:"modulename"`
	Instance     int    `json:"instance"`
	TimeSort     int64  `json:"timesort"`
	URL          string `json:"url"`
	Course       struct {
		ID        int    `json:"id"`
		FullName  string `json:"fullname"`
		ShortName string `json:"shortname"`
	} `json:"course"`
}

const (
	timelinePageSize = 50
	timelineMaxPages = 10
)

// Assignments はタイムラインから from〜to に締切がある、対象の活動（modules）だけを返す。
// 提出済みのものは HOPE 側でタイムラインから除かれる（FR-01, FR-02）。
func (c *Client) Assignments(ctx context.Context, from, to time.Time, modules []string) ([]Assignment, error) {
	want := map[string]bool{}
	for _, m := range modules {
		want[m] = true
	}
	var out []Assignment
	afterID := 0
	for page := 0; page < timelineMaxPages; page++ {
		p := url.Values{}
		p.Set("timesortfrom", strconv.FormatInt(from.Unix(), 10))
		p.Set("timesortto", strconv.FormatInt(to.Unix(), 10))
		p.Set("limitnum", strconv.Itoa(timelinePageSize))
		p.Set("limittononsuspendedevents", "1")
		if afterID > 0 {
			p.Set("aftereventid", strconv.Itoa(afterID))
		}
		var res struct {
			Events []event `json:"events"`
			LastID int     `json:"lastid"`
		}
		if err := c.call(ctx, "core_calendar_get_action_events_by_timesort", p, &res); err != nil {
			return nil, err
		}
		for _, e := range res.Events {
			if want[e.ModuleName] {
				out = append(out, e.toAssignment())
			}
		}
		if len(res.Events) < timelinePageSize || res.LastID == 0 || res.LastID == afterID {
			break
		}
		afterID = res.LastID
	}
	return out, nil
}

func (e event) toAssignment() Assignment {
	name := strings.TrimSpace(e.ActivityName)
	if name == "" {
		name = e.Name
	}
	course := e.Course.FullName
	if course == "" {
		course = e.Course.ShortName
	}
	return Assignment{
		EventID:    e.ID,
		CMID:       cmidFromURL(e.URL),
		InstanceID: e.Instance,
		Module:     e.ModuleName,
		Name:       name,
		CourseID:   e.Course.ID,
		Course:     course,
		Due:        time.Unix(e.TimeSort, 0),
		URL:        e.URL,
	}
}

// cmidFromURL は https://…/mod/assign/view.php?id=123 の 123 を返す。
func cmidFromURL(s string) int {
	u, err := url.Parse(s)
	if err != nil {
		return 0
	}
	id, _ := strconv.Atoi(u.Query().Get("id"))
	return id
}
