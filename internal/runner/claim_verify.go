package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"minimaxcode-autosignin/internal/config"
	"minimaxcode-autosignin/internal/minimax"
	"minimaxcode-autosignin/internal/oauth"
)

const (
	defaultClaimVerifyAttempts   = 3
	defaultClaimVerifyRetryDelay = 2 * time.Second
)

type claimCall func() (*minimax.ClaimResponse, bool, error)
type statusCall func() (*minimax.SigninPanel, bool, error)

// claimAndVerify claims today's reward and verifies via /signin/status that the
// claim was actually persisted. If the claim response claims success but today's
// status is still not claimed, it retries a limited number of times.
func (r *Runner) claimAndVerify(
	ctx context.Context,
	cfgPath string,
	cfg *config.AccountConfig,
	oauthClient *oauth.Client,
	apiClient *minimax.Client,
	region string,
) (*minimax.ClaimResponse, *minimax.SigninPanel, bool, bool, error) {
	claim := func() (*minimax.ClaimResponse, bool, error) {
		var resp *minimax.ClaimResponse
		rotated, err := r.withTokenRetry(ctx, cfgPath, cfg, oauthClient, region, func(accessToken string) error {
			var claimErr error
			resp, claimErr = apiClient.ClaimSignin(ctx, accessToken)
			return claimErr
		})
		return resp, rotated, err
	}
	status := func() (*minimax.SigninPanel, bool, error) {
		var panel *minimax.SigninPanel
		rotated, err := r.withTokenRetry(ctx, cfgPath, cfg, oauthClient, region, func(accessToken string) error {
			var getErr error
			panel, getErr = apiClient.GetSigninStatus(ctx, accessToken)
			return getErr
		})
		return panel, rotated, err
	}
	return verifyClaimWithRetries(
		ctx,
		defaultClaimVerifyAttempts,
		defaultClaimVerifyRetryDelay,
		sleepContext,
		claim,
		status,
	)
}

func verifyClaimWithRetries(
	ctx context.Context,
	attempts int,
	retryDelay time.Duration,
	sleep func(context.Context, time.Duration) error,
	claim claimCall,
	status statusCall,
) (*minimax.ClaimResponse, *minimax.SigninPanel, bool, bool, error) {
	if attempts < 1 {
		attempts = 1
	}
	anyRotated := false
	claimedNow := false
	var lastErr error

	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 && retryDelay > 0 {
			if err := sleep(ctx, retryDelay); err != nil {
				return nil, nil, claimedNow, anyRotated, err
			}
		}

		resp, rotated, err := claim()
		if rotated {
			anyRotated = true
		}
		if err != nil {
			return nil, nil, claimedNow, anyRotated, err
		}
		if err := resp.Validate(); err != nil {
			return nil, nil, claimedNow, anyRotated, fmt.Errorf("invalid signin claim response: %w", err)
		}
		if resp.ClaimResult == minimax.ClaimResultClaimed {
			claimedNow = true
		}

		panel, statusRotated, err := status()
		if statusRotated {
			anyRotated = true
		}
		if err != nil {
			lastErr = fmt.Errorf("verify signin status after claim: %w", err)
			continue
		}
		if panel == nil {
			lastErr = errors.New("verify signin status: empty panel")
			continue
		}
		if panel.TodayClaimed() {
			return resp, panel, claimedNow, anyRotated, nil
		}
		lastErr = fmt.Errorf("claim claim_result=%d but today's status is still not claimed", resp.ClaimResult)
	}

	return nil, nil, claimedNow, anyRotated, fmt.Errorf("signin not persisted after %d attempts: %w", attempts, lastErr)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
