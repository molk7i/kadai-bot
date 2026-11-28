package hope

import (
	"context"
	"net/url"
	"strconv"
)

// Submitted は課題（assignid）を提出済みかを返す（FR-08：送る直前の確認）。
// 個人提出・グループ提出のどちらかが "submitted" なら提出済みとする。
func (c *Client) Submitted(ctx context.Context, assignID int) (bool, error) {
	p := url.Values{}
	p.Set("assignid", strconv.Itoa(assignID))
	var res struct {
		LastAttempt struct {
			Submission *struct {
				Status string `json:"status"`
			} `json:"submission"`
			TeamSubmission *struct {
				Status string `json:"status"`
			} `json:"teamsubmission"`
		} `json:"lastattempt"`
	}
	if err := c.call(ctx, "mod_assign_get_submission_status", p, &res); err != nil {
		return false, err
	}
	la := res.LastAttempt
	return (la.Submission != nil && la.Submission.Status == "submitted") ||
		(la.TeamSubmission != nil && la.TeamSubmission.Status == "submitted"), nil
}
