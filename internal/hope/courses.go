package hope

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// Course は履修中の科目。
type Course struct {
	ID       int
	Name     string
	Visible  bool
	EndDate  time.Time // ゼロ値は終了日なし
	Finished bool      // HOPE 上で「完了」になっている
}

// Courses は userID が履修している科目を返す（core_enrol_get_users_courses）。
func (c *Client) Courses(ctx context.Context, userID int) ([]Course, error) {
	p := url.Values{}
	p.Set("userid", strconv.Itoa(userID))
	var res []struct {
		ID        int    `json:"id"`
		FullName  string `json:"fullname"`
		ShortName string `json:"shortname"`
		Visible   int    `json:"visible"`
		EndDate   int64  `json:"enddate"`
		Completed *bool  `json:"completed"`
	}
	if err := c.call(ctx, "core_enrol_get_users_courses", p, &res); err != nil {
		return nil, err
	}
	out := make([]Course, 0, len(res))
	for _, r := range res {
		name := r.FullName
		if name == "" {
			name = r.ShortName
		}
		co := Course{ID: r.ID, Name: name, Visible: r.Visible != 0, Finished: r.Completed != nil && *r.Completed}
		if r.EndDate > 0 {
			co.EndDate = time.Unix(r.EndDate, 0)
		}
		out = append(out, co)
	}
	return out, nil
}

// CourseAssignment は科目の中の課題 1 件（mod_assign_get_assignments）。
type CourseAssignment struct {
	ID         int       // assignid（提出状況の確認に使う）
	CMID       int       // URL の id
	CourseID   int       //
	Course     string    // 科目名
	Name       string    // 課題名
	Due        time.Time // ゼロ値は締切なし
	OpenFrom   time.Time // 提出開始日時（ゼロ値は制限なし）
	Intro      string    // 説明文（HTML）。締切の推定に使う
	ModifiedAt time.Time
}

// URL は課題のページ。
func (a CourseAssignment) URL(siteURL string) string {
	return fmt.Sprintf("%s/mod/assign/view.php?id=%d", siteURL, a.CMID)
}

// CourseAssignments は科目の課題を返す。科目が多いときは分けて呼ぶ。
func (c *Client) CourseAssignments(ctx context.Context, courseIDs []int) ([]CourseAssignment, error) {
	const chunk = 20
	var out []CourseAssignment
	for i := 0; i < len(courseIDs); i += chunk {
		end := min(i+chunk, len(courseIDs))
		p := url.Values{}
		for j, id := range courseIDs[i:end] {
			p.Set(fmt.Sprintf("courseids[%d]", j), strconv.Itoa(id))
		}
		var res struct {
			Courses []struct {
				ID          int    `json:"id"`
				FullName    string `json:"fullname"`
				Assignments []struct {
					ID                       int    `json:"id"`
					CMID                     int    `json:"cmid"`
					Name                     string `json:"name"`
					DueDate                  int64  `json:"duedate"`
					AllowSubmissionsFromDate int64  `json:"allowsubmissionsfromdate"`
					Intro                    string `json:"intro"`
					TimeModified             int64  `json:"timemodified"`
				} `json:"assignments"`
			} `json:"courses"`
		}
		if err := c.call(ctx, "mod_assign_get_assignments", p, &res); err != nil {
			return nil, err
		}
		for _, co := range res.Courses {
			for _, a := range co.Assignments {
				ca := CourseAssignment{ID: a.ID, CMID: a.CMID, CourseID: co.ID, Course: co.FullName, Name: a.Name, Intro: a.Intro}
				if a.DueDate > 0 {
					ca.Due = time.Unix(a.DueDate, 0)
				}
				if a.AllowSubmissionsFromDate > 0 {
					ca.OpenFrom = time.Unix(a.AllowSubmissionsFromDate, 0)
				}
				if a.TimeModified > 0 {
					ca.ModifiedAt = time.Unix(a.TimeModified, 0)
				}
				out = append(out, ca)
			}
		}
	}
	return out, nil
}

// SiteURL はクライアントの HOPE の URL。
func (c *Client) SiteURL() string { return c.BaseURL }
