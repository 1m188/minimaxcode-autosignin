package minimax

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	signinStatusPath = "/minimax-cloud/api/v1/signin/status"
	signinClaimPath  = "/minimax-cloud/api/v1/signin/claim"
)

// DayStatus represents the state of a day in the 7-day sign-in cycle.
type DayStatus int

const (
	DayStatusUpcoming  DayStatus = 1
	DayStatusClaimable DayStatus = 2
	DayStatusClaimed   DayStatus = 3
	DayStatusDisabled  DayStatus = 4
)

func (s DayStatus) String() string {
	switch s {
	case DayStatusUpcoming:
		return "待解锁"
	case DayStatusClaimable:
		return "可领取"
	case DayStatusClaimed:
		return "已签到"
	case DayStatusDisabled:
		return "不可用"
	default:
		return "未知"
	}
}

// ClaimResult represents the outcome returned by /signin/claim.
type ClaimResult int

const (
	ClaimResultClaimed        ClaimResult = 1
	ClaimResultAlreadyClaimed ClaimResult = 2
)

// SigninDay describes a single day entry in the 7-day sign-in panel.
type SigninDay struct {
	DayNo       int       `json:"day_no"`
	Points      int       `json:"points"`
	BonusPoints int       `json:"bonus_points"`
	IsToday     bool      `json:"is_today"`
	Status      DayStatus `json:"status"`
}

// SigninPanel holds the 7-day check-in cycle returned by /signin/status.
type SigninPanel struct {
	Scene int         `json:"scene"`
	Days  []SigninDay `json:"days"`
}

// ClaimResponse holds the result returned by /signin/claim.
type ClaimResponse struct {
	ClaimID     string      `json:"claim_id"`
	ClaimResult ClaimResult `json:"claim_result"`
	DayNo       int         `json:"day_no"`
	Points      int         `json:"points"`
	ExpireAtMs  int64       `json:"expire_at_ms"`
	Panel       SigninPanel `json:"panel"`
}

// ExpireTime converts ExpireAtMs to a UTC time.Time.
func (r *ClaimResponse) ExpireTime() time.Time {
	if r == nil || r.ExpireAtMs <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(r.ExpireAtMs)
}

// SortedDays returns a copy of Days ordered by DayNo ascending.
func (p *SigninPanel) SortedDays() []SigninDay {
	if p == nil {
		return nil
	}
	days := make([]SigninDay, len(p.Days))
	copy(days, p.Days)
	sort.Slice(days, func(i, j int) bool { return days[i].DayNo < days[j].DayNo })
	return days
}

// CanClaim reports whether any day in the panel is currently claimable.
func (p *SigninPanel) CanClaim() bool {
	if p == nil {
		return false
	}
	for _, d := range p.Days {
		if d.Status == DayStatusClaimable {
			return true
		}
	}
	return false
}

// TodayClaimed reports whether today's reward has already been claimed.
func (p *SigninPanel) TodayClaimed() bool {
	if p == nil {
		return false
	}
	for _, d := range p.Days {
		if d.IsToday && d.Status == DayStatusClaimed {
			return true
		}
	}
	return false
}

// Today returns the day entry marked as today, or nil if not present.
func (p *SigninPanel) Today() *SigninDay {
	if p == nil {
		return nil
	}
	for i := range p.Days {
		if p.Days[i].IsToday {
			d := p.Days[i]
			return &d
		}
	}
	return nil
}

// StreakDays counts consecutive claimed days up to today (matching desktop logic).
func (p *SigninPanel) StreakDays() int {
	days := p.SortedDays()
	todayIdx := -1
	for i, d := range days {
		if d.IsToday {
			todayIdx = i
			break
		}
	}
	if todayIdx < 0 {
		return 0
	}
	idx := -1
	switch days[todayIdx].Status {
	case DayStatusClaimed:
		idx = todayIdx
	case DayStatusClaimable:
		idx = todayIdx - 1
	}
	if idx < 0 {
		return 0
	}
	streak := 0
	for i := idx; i >= 0 && days[i].Status == DayStatusClaimed; i-- {
		streak++
	}
	return streak
}

// Validate checks that the sign-in panel matches the official client's expected shape.
func (p *SigninPanel) Validate() error {
	if p == nil {
		return fmt.Errorf("signin panel is nil")
	}
	if p.Scene < 0 || p.Scene > 4 {
		return fmt.Errorf("invalid signin scene %d", p.Scene)
	}
	if len(p.Days) != 7 {
		return fmt.Errorf("signin panel must contain 7 days, got %d", len(p.Days))
	}
	seen := make(map[int]bool, 7)
	claimable := 0
	today := 0
	for _, d := range p.Days {
		if d.DayNo < 1 || d.DayNo > 7 || seen[d.DayNo] {
			return fmt.Errorf("invalid or duplicate day_no %d", d.DayNo)
		}
		seen[d.DayNo] = true
		if d.Points < 0 || d.BonusPoints < 0 {
			return fmt.Errorf("day %d has negative points", d.DayNo)
		}
		if d.Status < DayStatusUpcoming || d.Status > DayStatusDisabled {
			return fmt.Errorf("day %d has invalid status %d", d.DayNo, d.Status)
		}
		if d.Status == DayStatusClaimable {
			claimable++
		}
		if d.IsToday {
			today++
		}
	}
	if claimable > 1 {
		return fmt.Errorf("signin panel has %d claimable days", claimable)
	}
	if today > 1 {
		return fmt.Errorf("signin panel has %d today entries", today)
	}
	return nil
}

// Validate checks that the claim response matches the official client's expected shape.
func (r *ClaimResponse) Validate() error {
	if r == nil {
		return fmt.Errorf("signin claim response is nil")
	}
	if strings.TrimSpace(r.ClaimID) == "" {
		return fmt.Errorf("signin claim response has empty claim_id")
	}
	if r.ClaimResult != ClaimResultClaimed && r.ClaimResult != ClaimResultAlreadyClaimed {
		return fmt.Errorf("invalid claim_result %d", r.ClaimResult)
	}
	if r.DayNo < 1 || r.DayNo > 7 {
		return fmt.Errorf("invalid claim day_no %d", r.DayNo)
	}
	if r.Points < 0 {
		return fmt.Errorf("negative claim points %d", r.Points)
	}
	if r.ExpireAtMs <= 0 {
		return fmt.Errorf("invalid expire_at_ms %d", r.ExpireAtMs)
	}
	if err := r.Panel.Validate(); err != nil {
		return fmt.Errorf("invalid claim panel: %w", err)
	}
	return nil
}

// GetSigninStatus fetches the current 7-day sign-in panel.
func (c *Client) GetSigninStatus(ctx context.Context, accessToken string) (*SigninPanel, error) {
	var panel SigninPanel
	if err := c.DoJSON(ctx, http.MethodGet, signinStatusPath, accessToken, nil, &panel); err != nil {
		return nil, err
	}
	if err := panel.Validate(); err != nil {
		return nil, fmt.Errorf("invalid signin status response: %w", err)
	}
	return &panel, nil
}

// ClaimSignin claims today's daily sign-in reward.
func (c *Client) ClaimSignin(ctx context.Context, accessToken string) (*ClaimResponse, error) {
	var resp ClaimResponse
	if err := c.DoJSON(ctx, http.MethodPost, signinClaimPath, accessToken, map[string]any{}, &resp); err != nil {
		return nil, err
	}
	if err := resp.Validate(); err != nil {
		return nil, fmt.Errorf("invalid signin claim response: %w", err)
	}
	return &resp, nil
}
