package minimax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	needLoginStatusCode = 1000048
	desktopUserAgent    = "MiniMaxAgent Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) MiniMax/" + desktopVersion + " Chrome/148.0.7778.280 Safari/537.36"
	acceptHeader        = "application/json, text/plain, */*"
)

// ErrUnauthorized indicates the access token was rejected by the API.
var ErrUnauthorized = errors.New("minimax API unauthorized")

// Client calls signed MiniMax Agent API endpoints.
type Client struct {
	baseURL    string
	region     string
	httpClient *http.Client
	now        func() time.Time
	profile    ClientProfile
}

// NewClient constructs a MiniMax API client for the given base URL and region.
func NewClient(baseURL, region string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		region:     region,
		httpClient: httpClient,
		now:        time.Now,
		profile:    ClientProfile{}.normalized(region),
	}
}

// SetProfile updates the stable client fingerprint used for API requests.
// Empty identity fields are generated once and reused by this client.
func (c *Client) SetProfile(profile ClientProfile) {
	c.profile = profile.normalized(c.region)
}

type apiEnvelope struct {
	BaseResp *struct {
		StatusCode int    `json:"status_code"`
		StatusMsg  string `json:"status_msg"`
	} `json:"base_resp"`
	StatusInfo *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"statusInfo"`
	Data json.RawMessage `json:"data"`
}

// DoJSON sends a signed request and decodes the envelope's data payload into out.
func (c *Client) DoJSON(ctx context.Context, method, apiPath, accessToken string, reqBody any, out any) error {
	_, env, err := c.doRaw(ctx, method, apiPath, accessToken, reqBody)
	if err != nil {
		return err
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return fmt.Errorf("API %s %s returned empty data", method, apiPath)
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("decode data for %s %s: %w", method, apiPath, err)
		}
	}
	return nil
}

// DoTopLevelJSON sends a signed request and decodes the top-level JSON body into out.
func (c *Client) DoTopLevelJSON(ctx context.Context, method, apiPath, accessToken string, reqBody any, out any) error {
	raw, _, err := c.doRaw(ctx, method, apiPath, accessToken, reqBody)
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode body for %s %s: %w", method, apiPath, err)
		}
	}
	return nil
}

func (c *Client) doRaw(ctx context.Context, method, apiPath, accessToken string, reqBody any) ([]byte, *apiEnvelope, error) {
	var bodyStr string
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return nil, nil, fmt.Errorf("marshal request body: %w", err)
		}
		bodyStr = string(raw)
		bodyReader = strings.NewReader(bodyStr)
	}

	signed := SignRequestWithProfile(method, apiPath, c.region, bodyStr, c.now(), c.profile)
	fullURL := c.baseURL + signed.PathWithQuery

	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", acceptHeader)
	req.Header.Set("User-Agent", desktopUserAgent)
	req.Header.Set("Origin", c.baseURL)
	req.Header.Set("Referer", c.baseURL+"/")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("x-timestamp", signed.Timestamp)
	req.Header.Set("x-signature", signed.Signature)
	req.Header.Set("yy", signed.YY)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("request %s %s failed: %w", method, apiPath, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("read response %s %s: %w", method, apiPath, err)
	}

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, nil, fmt.Errorf("%w (HTTP 401)", ErrUnauthorized)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("API %s %s returned HTTP %d: %s", method, apiPath, resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, nil, fmt.Errorf("decode response %s %s: %w", method, apiPath, err)
	}
	if env.StatusInfo != nil && env.StatusInfo.Code != 0 {
		if env.StatusInfo.Code == needLoginStatusCode {
			return nil, nil, fmt.Errorf("%w (code %d: %s)", ErrUnauthorized, env.StatusInfo.Code, env.StatusInfo.Message)
		}
		return nil, nil, fmt.Errorf("API error (code %d): %s", env.StatusInfo.Code, env.StatusInfo.Message)
	}
	if env.BaseResp != nil && env.BaseResp.StatusCode != 0 {
		return nil, nil, fmt.Errorf("API error (status_code %d): %s", env.BaseResp.StatusCode, env.BaseResp.StatusMsg)
	}
	return raw, &env, nil
}
