package minimax

import (
	"strings"
	"testing"
	"time"
)

func TestEncodeURIComponentMatchesJS(t *testing.T) {
	got := encodeURIComponent("/minimax-cloud/api/v1/signin/status?a=1&b=hello world!")
	want := "%2Fminimax-cloud%2Fapi%2Fv1%2Fsignin%2Fstatus%3Fa%3D1%26b%3Dhello%20world!"
	if got != want {
		t.Fatalf("encodeURIComponent mismatch:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestSignRequestHeaders(t *testing.T) {
	fixed := time.UnixMilli(1765156800123).UTC()
	signed := SignRequest("POST", signinClaimPath, "cn", "{}", fixed)

	if signed.Timestamp != "1765156800" {
		t.Fatalf("unexpected timestamp: %s", signed.Timestamp)
	}
	wantSig := md5Hex("1765156800" + sigSalt + "{}")
	if signed.Signature != wantSig {
		t.Fatalf("signature mismatch: got %s, want %s", signed.Signature, wantSig)
	}
	wantYY := md5Hex(encodeURIComponent(signed.PathWithQuery) + "_{}" + md5Hex("1765156800123") + yySuffix)
	if signed.YY != wantYY {
		t.Fatalf("yy mismatch: got %s, want %s", signed.YY, wantYY)
	}
	if !strings.Contains(signed.PathWithQuery, "client=desktop") || !strings.Contains(signed.PathWithQuery, "app_id=3001") {
		t.Fatalf("missing expected query params in %s", signed.PathWithQuery)
	}
}

func TestSigninPanelHelpers(t *testing.T) {
	panel := &SigninPanel{
		Days: []SigninDay{
			{DayNo: 1, Points: 400, Status: DayStatusClaimed},
			{DayNo: 2, Points: 400, Status: DayStatusClaimable, IsToday: true},
			{DayNo: 3, Points: 400, Status: DayStatusUpcoming},
		},
	}
	if !panel.CanClaim() {
		t.Fatal("expected CanClaim=true")
	}
	if panel.TodayClaimed() {
		t.Fatal("expected TodayClaimed=false")
	}
	if got := panel.StreakDays(); got != 1 {
		t.Fatalf("expected StreakDays=1 before claiming today, got %d", got)
	}

	panel.Days[1].Status = DayStatusClaimed
	if panel.CanClaim() {
		t.Fatal("expected CanClaim=false after claim")
	}
	if !panel.TodayClaimed() {
		t.Fatal("expected TodayClaimed=true after claim")
	}
	if got := panel.StreakDays(); got != 2 {
		t.Fatalf("expected StreakDays=2 after claiming today, got %d", got)
	}
}
