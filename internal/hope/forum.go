package hope

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// Forum は科目のフォーラム。お知らせは Type が "news"。
type Forum struct {
	ID       int
	CourseID int
	Type     string
	Name     string
}

// Forums は科目のフォーラムを返す（mod_forum_get_forums_by_courses）。
func (c *Client) Forums(ctx context.Context, courseIDs []int) ([]Forum, error) {
	p := url.Values{}
	for i, id := range courseIDs {
		p.Set(fmt.Sprintf("courseids[%d]", i), strconv.Itoa(id))
	}
	var res []struct {
		ID     int    `json:"id"`
		Course int    `json:"course"`
		Type   string `json:"type"`
		Name   string `json:"name"`
	}
	if err := c.call(ctx, "mod_forum_get_forums_by_courses", p, &res); err != nil {
		return nil, err
	}
	out := make([]Forum, 0, len(res))
	for _, r := range res {
		out = append(out, Forum{ID: r.ID, CourseID: r.Course, Type: r.Type, Name: r.Name})
	}
	return out, nil
}

// Discussion はフォーラムの投稿（スレッドの最初の投稿）。
type Discussion struct {
	ID       int // スレッド（discussion）の ID
	Subject  string
	Message  string // HTML
	Author   string
	Created  time.Time
	Modified time.Time
}

// URL は投稿のページ。
func (d Discussion) URL(siteURL string) string {
	return fmt.Sprintf("%s/mod/forum/discuss.php?d=%d", siteURL, d.ID)
}

// Discussions はフォーラムの新しい順のスレッドを perPage 件返す（mod_forum_get_forum_discussions）。
func (c *Client) Discussions(ctx context.Context, forumID, perPage int) ([]Discussion, error) {
	p := url.Values{}
	p.Set("forumid", strconv.Itoa(forumID))
	p.Set("page", "0")
	p.Set("perpage", strconv.Itoa(perPage))
	var res struct {
		Discussions []struct {
			Discussion   int    `json:"discussion"`
			Name         string `json:"name"`
			Subject      string `json:"subject"`
			Message      string `json:"message"`
			UserFullName string `json:"userfullname"`
			Created      int64  `json:"created"`
			TimeModified int64  `json:"timemodified"`
		} `json:"discussions"`
	}
	if err := c.call(ctx, "mod_forum_get_forum_discussions", p, &res); err != nil {
		return nil, err
	}
	out := make([]Discussion, 0, len(res.Discussions))
	for _, d := range res.Discussions {
		subj := d.Name
		if subj == "" {
			subj = d.Subject
		}
		out = append(out, Discussion{ID: d.Discussion, Subject: subj, Message: d.Message, Author: d.UserFullName,
			Created: time.Unix(d.Created, 0), Modified: time.Unix(d.TimeModified, 0)})
	}
	return out, nil
}
