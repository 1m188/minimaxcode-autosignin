package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	"minimaxcode-autosignin/internal/minimax"
)

func testPanel(todayClaimed bool) *minimax.SigninPanel {
	status := minimax.DayStatusClaimable
	if todayClaimed {
		status = minimax.DayStatusClaimed
	}
	days := make([]minimax.SigninDay, 0, 7)
	days = append(days, minimax.SigninDay{DayNo: 1, Points: 400, IsToday: true, Status: status})
	for i := 2; i <= 7; i++ {
		days = append(days, minimax.SigninDay{DayNo: i, Points: 400, Status: minimax.DayStatusUpcoming})
	}
	return &minimax.SigninPanel{Scene: 2, Days: days}
}

func testClaimResponse(result minimax.ClaimResult) *minimax.ClaimResponse {
	panel := testPanel(true)
	return &minimax.ClaimResponse{
		ClaimID:     "2135893767771697329",
		ClaimResult: result,
		DayNo:       1,
		Points:      400,
		ExpireAtMs:  1800633600000,
		Panel:       *panel,
	}
}

func TestVerifyClaimWithRetriesSuccessFirstAttempt(t *testing.T) {
	claimCalls, statusCalls, sleeps := 0, 0, 0
	resp := testClaimResponse(minimax.ClaimResultClaimed)
	panel := testPanel(true)

	gotResp, gotPanel, claimedNow, _, err := verifyClaimWithRetries(
		context.Background(), 3, time.Millisecond,
		func(context.Context, time.Duration) error { sleeps++; return nil },
		func() (*minimax.ClaimResponse, bool, error) { claimCalls++; return resp, false, nil },
		func() (*minimax.SigninPanel, bool, error) { statusCalls++; return panel, false, nil },
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotResp != resp || gotPanel != panel || !claimedNow {
		t.Fatalf("unexpected result: resp=%v panel=%v claimedNow=%v", gotResp, gotPanel, claimedNow)
	}
	if claimCalls != 1 || statusCalls != 1 || sleeps != 0 {
		t.Fatalf("unexpected call counts: claim=%d status=%d sleeps=%d", claimCalls, statusCalls, sleeps)
	}
}

func TestVerifyClaimWithRetriesRecoversAfterPhantomSuccess(t *testing.T) {
	claimCalls, statusCalls, sleeps := 0, 0, 0
	resp := testClaimResponse(minimax.ClaimResultClaimed)
	unclaimed := testPanel(false)
	claimed := testPanel(true)

	_, _, claimedNow, _, err := verifyClaimWithRetries(
		context.Background(), 3, time.Millisecond,
		func(context.Context, time.Duration) error { sleeps++; return nil },
		func() (*minimax.ClaimResponse, bool, error) { claimCalls++; return resp, false, nil },
		func() (*minimax.SigninPanel, bool, error) {
			statusCalls++
			if statusCalls < 3 {
				return unclaimed, false, nil
			}
			return claimed, false, nil
		},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !claimedNow {
		t.Fatal("expected claimedNow=true")
	}
	if claimCalls != 3 || statusCalls != 3 || sleeps != 2 {
		t.Fatalf("unexpected call counts: claim=%d status=%d sleeps=%d", claimCalls, statusCalls, sleeps)
	}
}

func TestVerifyClaimWithRetriesFailsWhenNeverPersisted(t *testing.T) {
	claimCalls, statusCalls, sleeps := 0, 0, 0
	resp := testClaimResponse(minimax.ClaimResultClaimed)
	unclaimed := testPanel(false)

	_, _, _, _, err := verifyClaimWithRetries(
		context.Background(), 3, time.Millisecond,
		func(context.Context, time.Duration) error { sleeps++; return nil },
		func() (*minimax.ClaimResponse, bool, error) { claimCalls++; return resp, false, nil },
		func() (*minimax.SigninPanel, bool, error) { statusCalls++; return unclaimed, false, nil },
	)
	if err == nil {
		t.Fatal("expected error when claim never persists")
	}
	if !strings.Contains(err.Error(), "not persisted") {
		t.Fatalf("unexpected error: %v", err)
	}
	if claimCalls != 3 || statusCalls != 3 || sleeps != 2 {
		t.Fatalf("unexpected call counts: claim=%d status=%d sleeps=%d", claimCalls, statusCalls, sleeps)
	}
}

func TestVerifyClaimWithRetriesAlreadyClaimedAndDelayedLanding(t *testing.T) {
	// claim_result=2 with today already claimed should be treated as already signed.
	already := testClaimResponse(minimax.ClaimResultAlreadyClaimed)
	claimed := testPanel(true)
	_, _, claimedNow, _, err := verifyClaimWithRetries(
		context.Background(), 3, 0,
		func(context.Context, time.Duration) error { return nil },
		func() (*minimax.ClaimResponse, bool, error) { return already, false, nil },
		func() (*minimax.SigninPanel, bool, error) { return claimed, false, nil },
	)
	if err != nil || claimedNow {
		t.Fatalf("expected already-claimed success, got claimedNow=%v err=%v", claimedNow, err)
	}

	// First attempt claimed now but status lags; retry returns claim_result=2 and then status shows claimed.
	first := testClaimResponse(minimax.ClaimResultClaimed)
	unclaimed := testPanel(false)
	claimCalls := 0
	statusCalls := 0
	_, _, claimedNow, _, err = verifyClaimWithRetries(
		context.Background(), 3, 0,
		func(context.Context, time.Duration) error { return nil },
		func() (*minimax.ClaimResponse, bool, error) {
			claimCalls++
			if claimCalls == 1 {
				return first, false, nil
			}
			return already, false, nil
		},
		func() (*minimax.SigninPanel, bool, error) {
			statusCalls++
			if statusCalls == 1 {
				return unclaimed, false, nil
			}
			return claimed, false, nil
		},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !claimedNow {
		t.Fatal("expected claimedNow=true because first attempt claimed reward")
	}
}

func TestVerifyClaimWithRetriesRejectsInvalidClaim(t *testing.T) {
	invalid := testClaimResponse(minimax.ClaimResultClaimed)
	invalid.ClaimID = ""
	statusCalls := 0
	_, _, _, _, err := verifyClaimWithRetries(
		context.Background(), 3, 0,
		func(context.Context, time.Duration) error { return nil },
		func() (*minimax.ClaimResponse, bool, error) { return invalid, false, nil },
		func() (*minimax.SigninPanel, bool, error) { statusCalls++; return testPanel(true), false, nil },
	)
	if err == nil {
		t.Fatal("expected validation error")
	}
	if statusCalls != 0 {
		t.Fatalf("status should not be called for invalid claim response, got %d calls", statusCalls)
	}
}
