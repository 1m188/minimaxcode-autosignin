package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrAuthExpired indicates that the refresh token or authorization is no longer valid
// and the user must run `login` again.
var ErrAuthExpired = errors.New("oauth authorization expired or revoked")

// DeviceAuthorization holds the response from /oauth2/device/code.
type DeviceAuthorization struct {
	DeviceCode              string
	UserCode                string
	CodeVerifier            string
	TokenPollingParam       string // "device_code" or "user_code"
	VerificationURI         string
	VerificationURIComplete string
	ExpiresIn               time.Duration
	Interval                time.Duration
}

// TokenGrant represents a successful OAuth token response.
type TokenGrant struct {
	AccessToken  string
	RefreshToken string
	TokenType    string
	Scope        string
	ExpiresIn    time.Duration
	ExpiresAt    time.Time
}

// Client handles OAuth 2.0 Device Authorization and Refresh Token flows.
type Client struct {
	endpoints  Endpoints
	httpClient *http.Client
	now        func() time.Time
}

// NewClient creates an OAuth client for the given region endpoints.
func NewClient(endpoints Endpoints, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		endpoints:  endpoints,
		httpClient: httpClient,
		now:        time.Now,
	}
}

// StartDeviceAuthorization initiates the RFC 8628 + PKCE (S256) device flow.
func (c *Client) StartDeviceAuthorization(ctx context.Context) (*DeviceAuthorization, error) {
	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		return nil, fmt.Errorf("generate PKCE verifier: %w", err)
	}
	codeVerifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	sum := sha256.Sum256([]byte(codeVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(sum[:])

	form := url.Values{
		"client_id":             {ClientID},
		"scope":                 {Scope},
		"audience":              {Audience},
		"code_challenge":        {codeChallenge},
		"code_challenge_method": {"S256"},
	}

	status, body, err := c.postForm(ctx, c.endpoints.DeviceAuthorizationEndpoint, form)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 || readString(body, "error") != "" {
		return nil, formatOAuthError(status, body)
	}

	userCode := readString(body, "user_code")
	standardDeviceCode := readString(body, "device_code")
	expiredIn := readFloat(body, "expired_in")
	usesUserCodePolling := standardDeviceCode == "" && userCode != "" && expiredIn > 0
	deviceCode := standardDeviceCode
	if usesUserCodePolling {
		deviceCode = userCode
	}

	verificationURI := readString(body, "verification_uri")
	if verificationURI == "" {
		verificationURI = readString(body, "verification_url")
	}
	verificationComplete := readString(body, "verification_uri_complete")
	if verificationComplete == "" {
		verificationComplete = verificationURI
	}

	expiresSec := readFloat(body, "expires_in")
	if expiresSec <= 0 && expiredIn > 0 {
		if expiredIn < 1e12 {
			expiresSec = expiredIn
		} else {
			remMs := expiredIn - float64(c.now().UnixMilli())
			if remMs > 0 {
				expiresSec = remMs / 1000
			}
		}
	}

	intervalSec := readFloat(body, "interval")
	if usesUserCodePolling && intervalSec > 0 {
		intervalSec /= 1000
	}
	if intervalSec <= 0 {
		intervalSec = 5
	}

	if deviceCode == "" || userCode == "" || verificationURI == "" || expiresSec <= 0 {
		return nil, errors.New("invalid device authorization response from server")
	}

	pollingParam := "device_code"
	if usesUserCodePolling {
		pollingParam = "user_code"
	}

	return &DeviceAuthorization{
		DeviceCode:              deviceCode,
		UserCode:                userCode,
		CodeVerifier:            codeVerifier,
		TokenPollingParam:       pollingParam,
		VerificationURI:         verificationURI,
		VerificationURIComplete: verificationComplete,
		ExpiresIn:               time.Duration(expiresSec) * time.Second,
		Interval:                time.Duration(intervalSec * float64(time.Second)),
	}, nil
}

// PollDeviceToken polls /oauth2/token until the user completes authorization or it expires.
func (c *Client) PollDeviceToken(ctx context.Context, auth *DeviceAuthorization) (*TokenGrant, error) {
	deadline := c.now().Add(auth.ExpiresIn)
	interval := auth.Interval
	if interval < time.Second {
		interval = 3 * time.Second
	}

	for c.now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		form := url.Values{
			"grant_type":    {DeviceGrantType},
			"client_id":     {ClientID},
			"code_verifier": {auth.CodeVerifier},
		}
		if auth.TokenPollingParam == "user_code" {
			form.Set("user_code", auth.UserCode)
		} else {
			form.Set("device_code", auth.DeviceCode)
		}

		status, body, err := c.postForm(ctx, c.endpoints.TokenEndpoint, form)
		if err != nil {
			return nil, err
		}

		ok := status >= 200 && status < 300 && readString(body, "error") == ""
		pollStatus := readString(body, "status")

		if ok {
			switch pollStatus {
			case "pending":
				if err := sleepContext(ctx, interval); err != nil {
					return nil, err
				}
				continue
			case "slow_down":
				interval += 5 * time.Second
				if err := sleepContext(ctx, interval); err != nil {
					return nil, err
				}
				continue
			case "denied", "access_denied":
				return nil, fmt.Errorf("%w: user denied authorization", ErrAuthExpired)
			case "expired", "expired_token":
				return nil, fmt.Errorf("%w: device authorization expired", ErrAuthExpired)
			default:
				return c.parseTokenGrant(body, "")
			}
		}

		oauthErr := readString(body, "error")
		switch oauthErr {
		case "authorization_pending":
			if err := sleepContext(ctx, interval); err != nil {
				return nil, err
			}
			continue
		case "slow_down":
			interval += 5 * time.Second
			if err := sleepContext(ctx, interval); err != nil {
				return nil, err
			}
			continue
		default:
			return nil, formatOAuthError(status, body)
		}
	}

	return nil, fmt.Errorf("%w: device authorization timed out", ErrAuthExpired)
}

// RefreshToken exchanges a refresh_token for a new access_token and rotated refresh_token.
func (c *Client) RefreshToken(ctx context.Context, refreshToken string) (*TokenGrant, error) {
	rt := strings.TrimSpace(refreshToken)
	if rt == "" {
		return nil, fmt.Errorf("%w: refresh_token is empty", ErrAuthExpired)
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {rt},
		"client_id":     {ClientID},
		"scope":         {Scope},
		"audience":      {Audience},
	}

	status, body, err := c.postForm(ctx, c.endpoints.TokenEndpoint, form)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 || readString(body, "error") != "" {
		return nil, formatOAuthError(status, body)
	}

	return c.parseTokenGrant(body, rt)
}

func (c *Client) parseTokenGrant(body map[string]any, fallbackRefreshToken string) (*TokenGrant, error) {
	accessToken := readString(body, "access_token")
	refreshToken := readString(body, "refresh_token")
	if refreshToken == "" {
		refreshToken = fallbackRefreshToken
	}
	tokenType := readString(body, "token_type")
	expiresSec := readFloat(body, "expires_in")

	if accessToken == "" || refreshToken == "" || !strings.EqualFold(tokenType, "bearer") || expiresSec <= 0 {
		return nil, errors.New("invalid token grant response from OAuth server")
	}

	expiresIn := time.Duration(expiresSec) * time.Second
	return &TokenGrant{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		Scope:        readString(body, "scope"),
		ExpiresIn:    expiresIn,
		ExpiresAt:    c.now().UTC().Add(expiresIn),
	}, nil
}

func (c *Client) postForm(ctx context.Context, endpoint string, form url.Values) (int, map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, fmt.Errorf("build OAuth request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("OAuth request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("read OAuth response: %w", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return resp.StatusCode, nil, fmt.Errorf("OAuth server returned non-JSON response (HTTP %d)", resp.StatusCode)
	}
	return resp.StatusCode, parsed, nil
}

func formatOAuthError(status int, body map[string]any) error {
	code := readString(body, "error")
	desc := readString(body, "error_description")
	msg := code
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", status)
	}
	if desc != "" {
		msg += ": " + desc
	}
	if code == "invalid_grant" || code == "expired_token" || code == "access_denied" || status == http.StatusUnauthorized {
		return fmt.Errorf("%w (%s)", ErrAuthExpired, msg)
	}
	return fmt.Errorf("OAuth error (%s)", msg)
}

func readString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func readFloat(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	f, ok := v.(float64)
	if !ok {
		return 0
	}
	return f
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
