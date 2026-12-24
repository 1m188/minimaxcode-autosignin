package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"minimaxcode-autosignin/internal/config"
	"minimaxcode-autosignin/internal/logger"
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
	log        *logger.Logger
	now        func() time.Time
}

// New creates a Runner with sensible HTTP timeouts.
func New(httpClient *http.Client) *Runner {
	return NewWithLogger(httpClient, nil)
}

// NewWithLogger creates a Runner with an optional file logger.
func NewWithLogger(httpClient *http.Client, log *logger.Logger) *Runner {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Runner{
		httpClient: httpClient,
		log:        log,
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
	r.log.Info("[%s] 开始执行签到 (config=%s, region=%s)", outcome.AccountName, cfgPath, region)

	notifier := buildNotifier(cfg, r.httpClient)

	if err := validateClientIdentity(cfg); err != nil {
		r.failOutcome(ctx, notifier, &outcome, err)
		return outcome
	}

	endpoints, err := oauth.ResolveEndpoints(region)
	if err != nil {
		outcome.Event = notify.EventError
		outcome.Detail = err.Error()
		outcome.Err = err
		r.log.Error("[%s] 解析区域端点失败: %v", outcome.AccountName, err)
		r.dispatchNotify(ctx, notifier, &outcome)
		return outcome
	}

	oauthClient := oauth.NewClient(endpoints, r.httpClient)
	apiClient := minimax.NewClient(endpoints.AgentOrigin, region, r.httpClient)
	apiClient.SetProfile(clientProfileFromConfig(cfg))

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
		r.log.Info("[%s] 今日已签到，幂等跳过 (day=%d/7, streak=%d)", outcome.AccountName, outcome.DayNo, outcome.StreakDays)
		r.fetchCreditBestEffort(ctx, cfgPath, cfg, oauthClient, apiClient, region, &outcome.CreditBalance, &outcome.CreditErr, &outcome.TokenRotated)
		r.dispatchNotify(ctx, notifier, &outcome)
		return outcome
	}

	claimResp, verifiedPanel, claimedNow, claimRotated, err := r.claimAndVerify(ctx, cfgPath, cfg, oauthClient, apiClient, region)
	if claimRotated {
		outcome.TokenRotated = true
	}
	if err != nil {
		r.failOutcome(ctx, notifier, &outcome, err)
		return outcome
	}

	outcome.DayNo = claimResp.DayNo
	outcome.Points = claimResp.Points
	outcome.ExpireAt = claimResp.ExpireTime()
	outcome.StreakDays = verifiedPanel.StreakDays()
	r.log.Info("[%s] 签到响应已校验: claim_id=%s claim_result=%d day=%d/7 points=%d expire_at=%s",
		outcome.AccountName, claimResp.ClaimID, claimResp.ClaimResult, outcome.DayNo, outcome.Points,
		outcome.ExpireAt.Local().Format("2006-01-02 15:04:05"))
	if !claimedNow {
		outcome.Event = notify.EventAlreadySigned
		outcome.Detail = "今日已完成签到（服务端返回已领取）"
		r.log.Info("[%s] 服务端返回今日已领取 (day=%d/7, streak=%d)", outcome.AccountName, outcome.DayNo, outcome.StreakDays)
	} else {
		outcome.Event = notify.EventSigninSuccess
		outcome.Detail = "签到领取成功（已校验今日状态）"
		r.log.Info("[%s] 签到成功 (day=%d/7, points=+%d, streak=%d)", outcome.AccountName, outcome.DayNo, outcome.Points, outcome.StreakDays)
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
	r.log.Info("[%s] 开始查询签到状态 (config=%s, region=%s)", outcome.AccountName, cfgPath, region)

	endpoints, err := oauth.ResolveEndpoints(region)
	if err != nil {
		outcome.Err = err
		r.log.Error("[%s] 解析区域端点失败: %v", outcome.AccountName, err)
		return outcome
	}

	oauthClient := oauth.NewClient(endpoints, r.httpClient)
	apiClient := minimax.NewClient(endpoints.AgentOrigin, region, r.httpClient)
	apiClient.SetProfile(clientProfileFromConfig(cfg))

	var panel *minimax.SigninPanel
	rotated, err := r.withTokenRetry(ctx, cfgPath, cfg, oauthClient, region, func(accessToken string) error {
		var getErr error
		panel, getErr = apiClient.GetSigninStatus(ctx, accessToken)
		return getErr
	})
	outcome.TokenRotated = rotated
	outcome.Panel = panel
	outcome.Err = err
	if err != nil {
		r.log.Error("[%s] 查询签到状态失败: %v", outcome.AccountName, err)
		return outcome
	}
	r.log.Info("[%s] 查询签到状态成功 (streak=%d, can_claim=%v)", outcome.AccountName, panel.StreakDays(), panel.CanClaim())
	r.fetchCreditBestEffort(ctx, cfgPath, cfg, oauthClient, apiClient, region, &outcome.CreditBalance, &outcome.CreditErr, &outcome.TokenRotated)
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
	r.log.Info("[%s] 开始手动刷新 Token (config=%s, region=%s)", outcome.AccountName, cfgPath, region)

	endpoints, err := oauth.ResolveEndpoints(region)
	if err != nil {
		outcome.Err = err
		r.log.Error("[%s] 解析区域端点失败: %v", outcome.AccountName, err)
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
	name := cfg.DisplayName(cfgPath)
	if !forceRefresh && cfg.HasValidAccessToken(r.now(), tokenRefreshSkew) {
		r.log.Info("[%s] 复用未过期的 access_token (expires_at=%s)", name, cfg.Auth.ExpiresAt)
		return cfg.Auth.AccessToken, false, nil
	}

	r.log.Info("[%s] 正在刷新 OAuth Token (force=%v)", name, forceRefresh)
	grant, err := oauthClient.RefreshToken(ctx, cfg.Auth.RefreshToken)
	if err != nil {
		r.log.Error("[%s] 刷新 OAuth Token 失败: %v", name, err)
		return "", false, err
	}

	newAuth := config.AuthConfig{
		RefreshToken: grant.RefreshToken,
		AccessToken:  grant.AccessToken,
		ExpiresAt:    grant.ExpiresAt.UTC().Format(time.RFC3339),
	}
	// Persist immediately after rotation so a subsequent API or notify failure never loses the new RT.
	if err := config.SaveAuth(cfgPath, newAuth, region); err != nil {
		r.log.Error("[%s] Token 已在服务端轮换但写回配置文件失败 (%s): %v", name, cfgPath, err)
		return "", true, fmt.Errorf("token rotated on server but failed to save config %q: %w", cfgPath, err)
	}
	cfg.Auth = newAuth
	r.log.Info("[%s] Token 刷新成功并已原子写回 %s (expires_at=%s)", name, cfgPath, newAuth.ExpiresAt)
	return grant.AccessToken, true, nil
}

func clientProfileFromConfig(cfg *config.AccountConfig) minimax.ClientProfile {
	if cfg == nil {
		return minimax.ClientProfile{}
	}
	return minimax.ClientProfile{
		UUID:     cfg.Client.UUID,
		DeviceID: cfg.Client.DeviceID,
		UserID:   cfg.Client.UserID,
	}
}

func validateClientIdentity(cfg *config.AccountConfig) error {
	if cfg == nil || strings.TrimSpace(cfg.Client.UUID) == "" || strings.TrimSpace(cfg.Client.DeviceID) == "" {
		return fmt.Errorf("配置缺少静态客户端身份（client.uuid / client.device_id），请先重新执行 minimaxcode-autosignin login -c <配置文件>")
	}
	return nil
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
	name := cfg.DisplayName(cfgPath)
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
		r.log.Warn("[%s] 查询积分余额失败（不影响主流程）: %v", name, err)
		return
	}
	*outBal = bal
	r.log.Info("[%s] 当前积分余额: %s", name, bal.Summary())
}

func (r *Runner) failOutcome(ctx context.Context, notifier notify.Notifier, outcome *SigninOutcome, err error) {
	if errors.Is(err, oauth.ErrAuthExpired) {
		outcome.Event = notify.EventAuthExpired
		r.log.Error("[%s] 凭据已失效，需重新登录: %v", outcome.AccountName, err)
	} else {
		outcome.Event = notify.EventError
		r.log.Error("[%s] 签到流程异常: %v", outcome.AccountName, err)
	}
	outcome.Detail = err.Error()
	outcome.Err = err
	r.dispatchNotify(ctx, notifier, outcome)
}

func (r *Runner) dispatchNotify(ctx context.Context, notifier notify.Notifier, outcome *SigninOutcome) {
	if notifier == nil {
		r.log.Info("[%s] 未配置通知渠道，跳过推送", outcome.AccountName)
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
	if outcome.NotifyErr != nil {
		r.log.Error("[%s] 钉钉推送失败: %v", outcome.AccountName, outcome.NotifyErr)
	} else {
		r.log.Info("[%s] 钉钉推送成功 (event=%s)", outcome.AccountName, outcome.Event)
	}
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
