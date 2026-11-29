package hope

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testToken = "tok-0123456789abcdef"

// fakeHOPE は wsfunction ごとに応答を返す偽の HOPE。
type fakeHOPE struct {
	t        *testing.T
	handlers map[string]func(r *http.Request) string
	calls    []string
}

func (f *fakeHOPE) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/webservice/rest/server.php" {
		f.t.Errorf("想定外のリクエスト: %s %s", r.Method, r.URL)
	}
	if strings.Contains(r.URL.RawQuery, testToken) {
		f.t.Error("トークンが URL に入っている")
	}
	r.ParseForm()
	if r.PostForm.Get("wstoken") != testToken {
		fmt.Fprint(w, `{"exception":"moodle_exception","errorcode":"invalidtoken","message":"Invalid token - token not found"}`)
		return
	}
	if r.PostForm.Get("moodlewsrestformat") != "json" {
		f.t.Error("moodlewsrestformat=json が無い")
	}
	fn := r.PostForm.Get("wsfunction")
	f.calls = append(f.calls, fn)
	h, ok := f.handlers[fn]
	if !ok {
		f.t.Errorf("想定外の関数: %s", fn)
		w.WriteHeader(http.StatusNotFound)
		return
	}
	fmt.Fprint(w, h(r))
}

func newTest(t *testing.T, handlers map[string]func(*http.Request) string) (*Client, *fakeHOPE) {
	f := &fakeHOPE{t: t, handlers: handlers}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", StaticToken(testToken)), f
}

func TestSiteInfo(t *testing.T) {
	c, _ := newTest(t, map[string]func(*http.Request) string{
		"core_webservice_get_site_info": func(*http.Request) string {
			return `{"userid":42,"fullname":"未来 太郎","sitename":"HOPE"}`
		},
	})
	si, err := c.SiteInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if si.UserID != 42 || si.FullName != "未来 太郎" {
		t.Errorf("got %+v", si)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name    string
		token   TokenFunc
		resp    string
		status  int
		check   func(error) bool
		wantMsg string
	}{
		{name: "トークン無効", token: StaticToken("wrong"),
			check: func(err error) bool { return errors.Is(err, ErrInvalidToken) }},
		{name: "accessexception もトークン扱い", token: StaticToken(testToken),
			resp:  `{"exception":"webservice_access_exception","errorcode":"accessexception","message":"Access control exception"}`,
			check: func(err error) bool { return errors.Is(err, ErrInvalidToken) }},
		{name: "トークン未設定", token: StaticToken(""),
			check: func(err error) bool { return errors.Is(err, ErrNoToken) }},
		{name: "トークンを読めない", token: func() (string, error) { return "", errors.New("permission denied") },
			wantMsg: "permission denied"},
		{name: "その他の API エラー", token: StaticToken(testToken),
			resp: `{"exception":"invalid_parameter_exception","errorcode":"invalidparameter","message":"Invalid parameter value detected"}`,
			check: func(err error) bool {
				var ae *APIError
				return errors.As(err, &ae) && ae.ErrorCode == "invalidparameter"
			}},
		{name: "HTTP 500", token: StaticToken(testToken), status: 500, wantMsg: "HTTP 500"},
		{name: "壊れた JSON", token: StaticToken(testToken), resp: `{"userid":`, wantMsg: "読み取れません"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newTest(t, map[string]func(*http.Request) string{
				"core_webservice_get_site_info": func(*http.Request) string { return tt.resp },
			})
			if tt.status != 0 {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tt.status) }))
				t.Cleanup(srv.Close)
				c.BaseURL = srv.URL
			}
			c.Token = tt.token
			_, err := c.SiteInfo(context.Background())
			if err == nil {
				t.Fatal("エラーになるはず")
			}
			if tt.check != nil && !tt.check(err) {
				t.Errorf("想定と違うエラー: %v", err)
			}
			if tt.wantMsg != "" && !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("err = %v, want contains %q", err, tt.wantMsg)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Errorf("エラーにトークンが含まれる: %v", err)
			}
		})
	}
}

func TestTokenIsReadEveryCall(t *testing.T) {
	c, _ := newTest(t, map[string]func(*http.Request) string{
		"core_webservice_get_site_info": func(*http.Request) string { return `{"userid":1}` },
	})
	current := "old"
	c.Token = func() (string, error) { return current, nil }
	if _, err := c.SiteInfo(context.Background()); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("古いトークンは無効: %v", err)
	}
	current = testToken // ファイルが書き換わった想定
	if _, err := c.SiteInfo(context.Background()); err != nil {
		t.Fatalf("新しいトークンに切り替わる: %v", err)
	}
}

func TestRedact(t *testing.T) {
	err := redact(errors.New("Post https://x?wstoken="+testToken+": timeout"), testToken)
	if strings.Contains(err.Error(), testToken) || !strings.Contains(err.Error(), "***") {
		t.Errorf("伏せ字になっていない: %v", err)
	}
}

func eventJSON(id int, module, activity string, due int64, cmid int) string {
	return fmt.Sprintf(`{"id":%d,"name":"%s の期限","activityname":"%s","modulename":"%s","instance":%d,
"timesort":%d,"url":"https://hope.fun.ac.jp/mod/%s/view.php?id=%d",
"course":{"id":7,"fullname":"情報システム論","shortname":"ISR"}}`,
		id, activity, activity, module, id*10, due, module, cmid)
}

func TestAssignments(t *testing.T) {
	due := time.Date(2026, 11, 28, 23, 59, 0, 0, time.FixedZone("JST", 9*3600)).Unix()
	var gotParams []map[string]string
	c, _ := newTest(t, map[string]func(*http.Request) string{
		"core_calendar_get_action_events_by_timesort": func(r *http.Request) string {
			gotParams = append(gotParams, map[string]string{
				"from": r.PostForm.Get("timesortfrom"), "to": r.PostForm.Get("timesortto"),
				"after": r.PostForm.Get("aftereventid"), "limit": r.PostForm.Get("limitnum"),
			})
			return `{"events":[` +
				eventJSON(1, "assign", "レポート課題3", due, 101) + `,` +
				eventJSON(2, "quiz", "小テスト1", due, 102) + `,` +
				eventJSON(3, "attendance", "出席", due, 103) + `,` +
				eventJSON(4, "feedback", "授業アンケート", due, 104) +
				`],"firstid":1,"lastid":4}`
		},
	})
	from := time.Unix(1764000000, 0)
	to := from.Add(8 * 24 * time.Hour)
	got, err := c.Assignments(context.Background(), from, to, []string{"assign"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("課題だけが残るはず: %+v", got)
	}
	a := got[0]
	want := Assignment{EventID: 1, CMID: 101, InstanceID: 10, Module: "assign", Name: "レポート課題3",
		CourseID: 7, Course: "情報システム論", Due: time.Unix(due, 0), URL: "https://hope.fun.ac.jp/mod/assign/view.php?id=101"}
	if a != want {
		t.Errorf("got  %+v\nwant %+v", a, want)
	}
	if len(gotParams) != 1 || gotParams[0]["from"] != strconv.FormatInt(from.Unix(), 10) ||
		gotParams[0]["to"] != strconv.FormatInt(to.Unix(), 10) || gotParams[0]["after"] != "" {
		t.Errorf("パラメーター: %+v", gotParams)
	}

	// 対象に quiz を加えると 2 件
	got, _ = c.Assignments(context.Background(), from, to, []string{"assign", "quiz"})
	if len(got) != 2 {
		t.Errorf("assign と quiz で 2 件: %d", len(got))
	}
}

func TestAssignmentsPaging(t *testing.T) {
	page := 0
	c, f := newTest(t, map[string]func(*http.Request) string{
		"core_calendar_get_action_events_by_timesort": func(r *http.Request) string {
			page++
			n := timelinePageSize
			if page == 2 {
				n = 3 // 2 ページ目で終わり
				if r.PostForm.Get("aftereventid") != strconv.Itoa(timelinePageSize) {
					t.Errorf("aftereventid = %s", r.PostForm.Get("aftereventid"))
				}
			}
			start := (page - 1) * timelinePageSize
			var evs []string
			for i := 1; i <= n; i++ {
				evs = append(evs, eventJSON(start+i, "assign", "課題", 1764000000, start+i))
			}
			return fmt.Sprintf(`{"events":[%s],"lastid":%d}`, strings.Join(evs, ","), start+n)
		},
	})
	got, err := c.Assignments(context.Background(), time.Unix(0, 0), time.Unix(2e9, 0), []string{"assign"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != timelinePageSize+3 || len(f.calls) != 2 {
		t.Errorf("件数 %d、呼び出し %d 回", len(got), len(f.calls))
	}
}

func TestAssignmentNameFallback(t *testing.T) {
	e := event{Name: "古い Moodle の名前", URL: "::bad::"}
	e.Course.ShortName = "ISR"
	a := e.toAssignment()
	if a.Name != "古い Moodle の名前" || a.Course != "ISR" || a.CMID != 0 {
		t.Errorf("got %+v", a)
	}
}

func TestAssignmentsInvalidToken(t *testing.T) {
	c, _ := newTest(t, nil)
	c.Token = StaticToken("expired")
	_, err := c.Assignments(context.Background(), time.Now(), time.Now().Add(time.Hour), []string{"assign"})
	if !errors.Is(err, ErrInvalidToken) {
		t.Errorf("トークン無効を判別できる: %v", err)
	}
}

func TestSubmitted(t *testing.T) {
	tests := map[string]bool{
		`{"lastattempt":{"submission":{"status":"submitted"}}}`:                                   true,
		`{"lastattempt":{"submission":{"status":"new"}}}`:                                         false,
		`{"lastattempt":{"submission":{"status":"draft"}}}`:                                       false,
		`{"lastattempt":{"submission":{"status":"new"},"teamsubmission":{"status":"submitted"}}}`: true,
		`{"lastattempt":{}}`: false,
	}
	for resp, want := range tests {
		var gotID string
		c, _ := newTest(t, map[string]func(*http.Request) string{
			"mod_assign_get_submission_status": func(r *http.Request) string { gotID = r.PostForm.Get("assignid"); return resp },
		})
		got, err := c.Submitted(context.Background(), 678)
		if err != nil || got != want || gotID != "678" {
			t.Errorf("%s → %v %v (assignid=%s)", resp, got, err, gotID)
		}
	}
}

func TestCoursesAndCourseAssignments(t *testing.T) {
	var gotCourseIDs []string
	c, _ := newTest(t, map[string]func(*http.Request) string{
		"core_enrol_get_users_courses": func(r *http.Request) string {
			if r.PostForm.Get("userid") != "42" {
				t.Errorf("userid = %s", r.PostForm.Get("userid"))
			}
			return `[{"id":1,"fullname":"情報システム論","visible":1,"enddate":0,"completed":false},
{"id":2,"fullname":"","shortname":"OLD","visible":0,"enddate":1700000000}]`
		},
		"mod_assign_get_assignments": func(r *http.Request) string {
			gotCourseIDs = append(gotCourseIDs, r.PostForm.Get("courseids[0]"), r.PostForm.Get("courseids[1]"))
			return `{"courses":[{"id":1,"fullname":"情報システム論","assignments":[
{"id":678,"cmid":12345,"name":"レポート課題3","duedate":1764341940,"allowsubmissionsfromdate":0,"intro":"<p>11/28 23:59 まで</p>","timemodified":1764000000}]}],"warnings":[]}`
		},
	})
	cs, err := c.Courses(context.Background(), 42)
	if err != nil || len(cs) != 2 || !cs[0].Visible || cs[1].Visible || cs[1].Name != "OLD" || cs[1].EndDate.Unix() != 1700000000 || !cs[0].EndDate.IsZero() {
		t.Fatalf("courses = %+v %v", cs, err)
	}
	list, err := c.CourseAssignments(context.Background(), []int{1, 2})
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v %v", list, err)
	}
	a := list[0]
	if a.ID != 678 || a.CMID != 12345 || a.CourseID != 1 || a.Due.Unix() != 1764341940 || !a.OpenFrom.IsZero() || a.Intro == "" {
		t.Errorf("a = %+v", a)
	}
	if gotCourseIDs[0] != "1" || gotCourseIDs[1] != "2" {
		t.Errorf("courseids = %v", gotCourseIDs)
	}
	if a.URL(c.SiteURL()) != c.BaseURL+"/mod/assign/view.php?id=12345" {
		t.Errorf("URL = %s", a.URL(c.SiteURL()))
	}
}

func TestForumsAndDiscussions(t *testing.T) {
	c, _ := newTest(t, map[string]func(*http.Request) string{
		"mod_forum_get_forums_by_courses": func(r *http.Request) string {
			return `[{"id":1,"course":10,"type":"news","name":"お知らせ"},{"id":2,"course":10,"type":"general","name":"質問"}]`
		},
		"mod_forum_get_forum_discussions": func(r *http.Request) string {
			if r.PostForm.Get("forumid") != "1" || r.PostForm.Get("perpage") != "10" {
				t.Errorf("params: %v", r.PostForm)
			}
			return `{"discussions":[{"id":555,"discussion":77,"name":"休講","subject":"Re: 休講","message":"<p>本文</p>","userfullname":"先生","created":1764500000,"timemodified":1764500100}]}`
		},
	})
	fs, err := c.Forums(context.Background(), []int{10})
	if err != nil || len(fs) != 2 || fs[0].Type != "news" || fs[0].CourseID != 10 {
		t.Fatalf("forums = %+v %v", fs, err)
	}
	ds, err := c.Discussions(context.Background(), 1, 10)
	if err != nil || len(ds) != 1 || ds[0].ID != 77 || ds[0].Subject != "休講" || ds[0].Author != "先生" || ds[0].Created.Unix() != 1764500000 {
		t.Fatalf("discussions = %+v %v", ds, err)
	}
	if ds[0].URL(c.SiteURL()) != c.BaseURL+"/mod/forum/discuss.php?d=77" {
		t.Errorf("URL = %s", ds[0].URL(c.SiteURL()))
	}
}
