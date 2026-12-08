package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"minimaxcode-autosignin/internal/config"
	"minimaxcode-autosignin/internal/minimax"
	"minimaxcode-autosignin/internal/notify"
	"minimaxcode-autosignin/internal/oauth"
)

const tokenRefreshSkew = 5 * time.Minute

// SigninOutcome summarizes a single account's sign-in run.
type SigninOutcome struct {
	ConfigPath    string
	AccountName   string
	Region        string
	Event         notify.EventType
	TokenRotated  bool
	DayNo         int
	Points        int
	StreakDays    int
	CreditBalance *minimax.CreditBalance
	CreditErr     error
	ExpireAt      time.Time
	Detail        string
	NotifyErr     error
	Err           error
}

// StatusOutcome summarizes a single account's status query.
type StatusOutcome struct {
	ConfigPath    string
	AccountName   string
	Region        string
	TokenRotated  bool
	Panel         *minimax.SigninPanel
	CreditBalance *minimax.CreditBalance
	CreditErr     error
	Err           error
}

// RefreshOutcome summarizes a single account's token refresh.
type RefreshOutcome struct {
	ConfigPath  string
	AccountName string
	Region      string
	ExpiresAt   time.Time
	Err         error
}

// Runner coordinates OAuth refresh, atomic config persistence, API calls, and notifications.
type Runner struct {
	httpClient *http.Client
	now        func() time.Time
}

// New creates a Runner with sensible HTTP timeouts.
func New(httpClient *http.Client) *Runner {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Runner{
		httpClient: httpClient,
		now:        time.Now,
	}
}

// SigninAccount executes the idempotent daily sign-in flow for one account config file.
func (r *Runner) SigninAccount(ctx context.Context, cfgPath string) SigninOutcome {
	outcome := SigninOutcome{ConfigPath: cfgPath}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		outcome.AccountName = cfgPath
		outcome.Event = notify.EventError
		outcome.Detail = err.Error()
		outcome.Err = err
		return outcome
	}

	region, err := cfg.NormalizedRegion()
	if err != nil {
		outcome.AccountName = cfg.DisplayName(cfgPath)
		outcome.Event = notify.EventError
		outcome.Detail = err.Error()
		outcome.Err = err
		return outcome
	}

	outcome.AccountName = cfg.DisplayName(cfgPath)
	outcome.Region = region

	notifier := buildNotifier(cfg, r.httpClient)

	endpoints, err := oauth.ResolveEndpoints(region)
	if err != nil {
		outcome.Event = notify.EventError
		outcome.Detail = err.Error()
		outcome.Err = err
		r.dispatchNotify(ctx, notifier, &outcome)
		return outcome
	}

	oauthClient := oauth.NewClient(endpoints, r.httpClient)
	apiClient := minimax.NewClient(endpoints.AgentOrigin, region, r.httpClient)

	var panel *minimax.SigninPanel
	rotated, err := r.withTokenRetry(ctx, cfgPath, cfg, oauthClient, region, func(accessToken string) error {
		var getErr error
		panel, getErr = apiClient.GetSigninStatus(ctx, accessToken)
		return getErr
	})
	outcome.TokenRotated = rotated
	if err != nil {
		r.failOutcome(ctx, notifier, &outcome, err)
		return outcome
	}

	if panel.TodayClaimed() || !panel.CanClaim() {
		outcome.Event = notify.EventAlreadySigned
		if today := panel.Today(); today != nil {
			outcome.DayNo = today.DayNo
		}
		outcome.StreakDays = panel.StreakDays()
		outcome.Detail = "今日已完成签到，本次幂等跳过"
		r.fetchCreditBestEffort(ctx, cfgPath, cfg, oauthClient, apiClient, region, &outcome.CreditBalance, &outcome.CreditErr, &outcome.TokenRotated)
		r.dispatchNotify(ctx, notifier, &outcome)
		return outcome
	}

	var claimResp *minimax.ClaimResponse
	rotated2, err := r.withTokenRetry(ctx, cfgPath, cfg, oauthClient, region, func(accessToken string) error {
		var claimErr error
		claimResp, claimErr = apiClient.ClaimSignin(ctx, accessToken)
		return claimErr
	})
	if rotated2 {
		outcome.TokenRotated = true
	}
	if err != nil {
		r.failOutcome(ctx, notifier, &outcome, err)
		return outcome
	}

	outcome.DayNo = claimResp.DayNo
	outcome.Points = claimResp.Points
	outcome.ExpireAt = claimResp.ExpireTime()
	outcome.StreakDays = claimResp.Panel.StreakDays()
	if claimResp.ClaimResult == minimax.ClaimResultAlreadyClaimed {
		outcome.Event = notify.EventAlreadySigned
		outcome.Detail = "今日已完成签到（服务端返回已领取）"
	} else {
		outcome.Event = notify.EventSigninSuccess
		outcome.Detail = "签到领取成功"
	}
	r.fetchCreditBestEffort(ctx, cfgPath, cfg, oauthClient, apiClient, region, &outcome.CreditBalance, &outcome.CreditErr, &outcome.TokenRotated)
	r.dispatchNotify(ctx, notifier, &outcome)
	return outcome
}

// StatusAccount queries the 7-day sign-in panel for one account config file.
func (r *Runner) StatusAccount(ctx context.Context, cfgPath string) StatusOutcome {
	outcome := StatusOutcome{ConfigPath: cfgPath}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		outcome.AccountName = cfgPath
		outcome.Err = err
		return outcome
	}

	region, err := cfg.NormalizedRegion()
	if err != nil {
		outcome.AccountName = cfg.DisplayName(cfgPath)
		outcome.Err = err
		return outcome
	}

	outcome.AccountName = cfg.DisplayName(cfgPath)
	outcome.Region = region

	endpoints, err := oauth.ResolveEndpoints(region)
	if err != nil {
		outcome.Err = err
		return outcome
	}

	oauthClient := oauth.NewClient(endpoints, r.httpClient)
	apiClient := minimax.NewClient(endpoints.AgentOrigin, region, r.httpClient)

	var panel *minimax.SigninPanel
	rotated, err := r.withTokenRetry(ctx, cfgPath, cfg, oauthClient, region, func(accessToken string) error {
		var getErr error
		panel, getErr = apiClient.GetSigninStatus(ctx, accessToken)
		return getErr
	})
	outcome.TokenRotated = rotated
	outcome.Panel = panel
	outcome.Err = err
	if err == nil {
		r.fetchCreditBestEffort(ctx, cfgPath, cfg, oauthClient, apiClient, region, &outcome.CreditBalance, &outcome.CreditErr, &outcome.TokenRotated)
	}
	return outcome
}

// RefreshAccount forces a refresh_token exchange and atomically writes the rotated tokens back.
func (r *Runner) RefreshAccount(ctx context.Context, cfgPath string) RefreshOutcome {
	outcome := RefreshOutcome{ConfigPath: cfgPath}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		outcome.AccountName = cfgPath
		outcome.Err = err
		return outcome
	}

	region, err := cfg.NormalizedRegion()
	if err != nil {
		outcome.AccountName = cfg.DisplayName(cfgPath)
		outcome.Err = err
		return outcome
	}

	outcome.AccountName = cfg.DisplayName(cfgPath)
	outcome.Region = region

	endpoints, err := oauth.ResolveEndpoints(region)
	if err != nil {
		outcome.Err = err
		return outcome
	}

	oauthClient := oauth.NewClient(endpoints, r.httpClient)
	_, _, err = r.ensureAccessToken(ctx, cfgPath, cfg, oauthClient, region, true)
	if err != nil {
		outcome.Err = err
		return outcome
	}
	if exp, parseErr := time.Parse(time.RFC3339, cfg.Auth.ExpiresAt); parseErr == nil {
		outcome.ExpiresAt = exp
	}
	return outcome
}

// withTokenRetry obtains an access token (reusing cached AT when valid), runs fn,
// and retries once with a forced refresh if a cached token receives 401/unauthorized.
func (r *Runner) withTokenRetry(
	ctx context.Context,
	cfgPath string,
	cfg *config.AccountConfig,
	oauthClient *oauth.Client,
	region string,
	fn func(accessToken string) error,
) (bool, error) {
	accessToken, rotated, err := r.ensureAccessToken(ctx, cfgPath, cfg, oauthClient, region, false)
	if err != nil {
		return rotated, err
	}

	err = fn(accessToken)
	if err == nil {
		return rotated, nil
	}

	if errors.Is(err, minimax.ErrUnauthorized) && !rotated {
		accessToken, _, refreshErr := r.ensureAccessToken(ctx, cfgPath, cfg, oauthClient, region, true)
		if refreshErr != nil {
			return false, refreshErr
		}
		rotated = true
		err = fn(accessToken)
	}

	if errors.Is(err, minimax.ErrUnauthorized) {
		return rotated, fmt.Errorf("%w: %v", oauth.ErrAuthExpired, err)
	}
	return rotated, err
}

// ensureAccessToken reuses a valid cached access_token or refreshes via refresh_token
// and IMMEDIATELY persists the rotated credentials atomically before returning.
func (r *Runner) ensureAccessToken(
	ctx context.Context,
	cfgPath string,
	cfg *config.AccountConfig,
	oauthClient *oauth.Client,
	region string,
	forceRefresh bool,
) (string, bool, error) {
	if !forceRefresh && cfg.HasValidAccessToken(r.now(), tokenRefreshSkew) {
		return cfg.Auth.AccessToken, false, nil
	}

	grant, err := oauthClient.RefreshToken(ctx, cfg.Auth.RefreshToken)
	if err != nil {
		return "", false, err
	}

	newAuth := config.AuthConfig{
		RefreshToken: grant.RefreshToken,
		AccessToken:  grant.AccessToken,
		ExpiresAt:    grant.ExpiresAt.UTC().Format(time.RFC3339),
	}
	// Persist immediately after rotation so a subsequent API or notify failure never loses the new RT.
	if err := config.SaveAuth(cfgPath, newAuth, region); err != nil {
		return "", true, fmt.Errorf("token rotated on server but failed to save config %q: %w", cfgPath, err)
	}
	cfg.Auth = newAuth
	return grant.AccessToken, true, nil
}

func (r *Runner) fetchCreditBestEffort(
	ctx context.Context,
	cfgPath string,
	cfg *config.AccountConfig,
	oauthClient *oauth.Client,
	apiClient *minimax.Client,
	region string,
	outBal **minimax.CreditBalance,
	outErr *error,
	outRotated *bool,
) {
	var bal *minimax.CreditBalance
	rotated, err := r.withTokenRetry(ctx, cfgPath, cfg, oauthClient, region, func(accessToken string) error {
		var getErr error
		bal, getErr = apiClient.GetCreditBalance(ctx, accessToken)
		return getErr
	})
	if rotated {
		*outRotated = true
	}
	if err != nil {
		*outErr = err
		return
	}
	*outBal = bal
}

func (r *Runner) failOutcome(ctx context.Context, notifier notify.Notifier, outcome *SigninOutcome, err error) {
	if errors.Is(err, oauth.ErrAuthExpired) {
		outcome.Event = notify.EventAuthExpired
	} else {
		outcome.Event = notify.EventError
	}
	outcome.Detail = err.Error()
	outcome.Err = err
	r.dispatchNotify(ctx, notifier, outcome)
}

func (r *Runner) dispatchNotify(ctx context.Context, notifier notify.Notifier, outcome *SigninOutcome) {
	if notifier == nil {
		return
	}
	msg := notify.Message{
		AccountName:   outcome.AccountName,
		Region:        outcome.Region,
		Event:         outcome.Event,
		DayNo:         outcome.DayNo,
		Points:        outcome.Points,
		StreakDays:    outcome.StreakDays,
		CreditBalance: outcome.CreditBalance.Summary(),
		ExpireAt:      outcome.ExpireAt,
		Detail:        outcome.Detail,
		Timestamp:     r.now(),
	}
	outcome.NotifyErr = notifier.Send(ctx, msg)
}

func buildNotifier(cfg *config.AccountConfig, httpClient *http.Client) notify.Notifier {
	if cfg == nil || cfg.Notify.DingTalk == nil {
		return nil
	}
	n := notify.NewDingTalkNotifier(cfg.Notify.DingTalk.Webhook, cfg.Notify.DingTalk.Secret, httpClient)
	if n == nil {
		return nil
	}
	return n
}
