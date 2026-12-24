package minimax

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func validStatusResponse() []byte {
	return []byte(`{
		"base_resp": {"status_code": 0, "status_msg": "ok"},
		"data": {
			"scene": 2,
			"days": [
				{"day_no": 1, "points": 400, "status": 3, "is_today": false, "bonus_points": 0},
				{"day_no": 2, "points": 400, "status": 2, "is_today": true, "bonus_points": 0},
				{"day_no": 3, "points": 400, "status": 1, "is_today": false, "bonus_points": 0},
				{"day_no": 4, "points": 1000, "status": 1, "is_today": false, "bonus_points": 0},
				{"day_no": 5, "points": 400, "status": 1, "is_today": false, "bonus_points": 0},
				{"day_no": 6, "points": 400, "status": 1, "is_today": false, "bonus_points": 0},
				{"day_no": 7, "points": 1000, "status": 1, "is_today": false, "bonus_points": 0}
			]
		}
	}`)
}

func validClaimPanel() SigninPanel {
	return SigninPanel{
		Scene: 2,
		Days: []SigninDay{
			{DayNo: 1, Points: 400, IsToday: true, Status: DayStatusClaimed},
			{DayNo: 2, Points: 400, Status: DayStatusUpcoming},
			{DayNo: 3, Points: 400, Status: DayStatusUpcoming},
			{DayNo: 4, Points: 1000, Status: DayStatusUpcoming},
			{DayNo: 5, Points: 400, Status: DayStatusUpcoming},
			{DayNo: 6, Points: 400, Status: DayStatusUpcoming},
			{DayNo: 7, Points: 1000, Status: DayStatusUpcoming},
		},
	}
}

func TestClaimResponseValidate(t *testing.T) {
	valid := func() *ClaimResponse {
		return &ClaimResponse{
			ClaimID:     "2135893767771697329",
			ClaimResult: ClaimResultClaimed,
			DayNo:       1,
			Points:      400,
			ExpireAtMs:  1800633600000,
			Panel:       validClaimPanel(),
		}
	}
	if err := valid().Validate(); err != nil {
		t.Fatalf("valid claim rejected: %v", err)
	}
	already := valid()
	already.ClaimResult = ClaimResultAlreadyClaimed
	if err := already.Validate(); err != nil {
		t.Fatalf("valid already-claimed response rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*ClaimResponse)
	}{
		{"empty claim_id", func(r *ClaimResponse) { r.ClaimID = " " }},
		{"invalid claim_result 0", func(r *ClaimResponse) { r.ClaimResult = 0 }},
		{"invalid claim_result 3", func(r *ClaimResponse) { r.ClaimResult = 3 }},
		{"invalid day_no", func(r *ClaimResponse) { r.DayNo = 8 }},
		{"negative points", func(r *ClaimResponse) { r.Points = -1 }},
		{"invalid expire_at_ms", func(r *ClaimResponse) { r.ExpireAtMs = 0 }},
		{"panel wrong length", func(r *ClaimResponse) { r.Panel.Days = r.Panel.Days[:6] }},
		{"panel duplicate day", func(r *ClaimResponse) { r.Panel.Days[1].DayNo = 1 }},
		{"panel multiple today", func(r *ClaimResponse) { r.Panel.Days[1].IsToday = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := valid()
			tc.mutate(r)
			if err := r.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestClaimSigninRejectsInvalidResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Official client requires a non-empty claim_id; claim_result=0 must not count as success.
		_, _ = w.Write([]byte(`{
			"base_resp": {"status_code": 0, "status_msg": "ok"},
			"data": {
				"claim_result": 0,
				"day_no": 1,
				"points": 400,
				"expire_at_ms": 1800633600000,
				"panel": {"scene": 2, "days": []}
			}
		}`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "cn", srv.Client())
	if _, err := client.ClaimSignin(context.Background(), "test-token"); err == nil {
		t.Fatal("expected invalid claim response to be rejected")
	}
}
