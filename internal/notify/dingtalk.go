package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DingTalkNotifier sends Markdown messages via a DingTalk custom robot webhook.
type DingTalkNotifier struct {
	webhook    string
	secret     string
	httpClient *http.Client
	now        func() time.Time
}

// NewDingTalkNotifier creates a DingTalkNotifier. Returns nil if webhook is empty.
func NewDingTalkNotifier(webhook, secret string, httpClient *http.Client) *DingTalkNotifier {
	w := strings.TrimSpace(webhook)
	if w == "" {
		return nil
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &DingTalkNotifier{
		webhook:    w,
		secret:     strings.TrimSpace(secret),
		httpClient: httpClient,
		now:        time.Now,
	}
}

type dingTalkPayload struct {
	MsgType  string           `json:"msgtype"`
	Markdown dingTalkMarkdown `json:"markdown"`
}

type dingTalkMarkdown struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

type dingTalkResponse struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

// Send formats and posts the notification to DingTalk.
func (d *DingTalkNotifier) Send(ctx context.Context, msg Message) error {
	targetURL, err := d.signedURL()
	if err != nil {
		return err
	}

	title, text := formatMarkdown(msg)
	payload := dingTalkPayload{
		MsgType: "markdown",
		Markdown: dingTalkMarkdown{
			Title: title,
			Text:  text,
		},
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal dingtalk payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build dingtalk request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("send dingtalk notification: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read dingtalk response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("dingtalk returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var dtResp dingTalkResponse
	if err := json.Unmarshal(body, &dtResp); err != nil {
		return fmt.Errorf("decode dingtalk response: %w", err)
	}
	if dtResp.ErrCode != 0 {
		return fmt.Errorf("dingtalk error (errcode=%d): %s", dtResp.ErrCode, dtResp.ErrMsg)
	}
	return nil
}

func (d *DingTalkNotifier) signedURL() (string, error) {
	if d.secret == "" {
		return d.webhook, nil
	}
	parsed, err := url.Parse(d.webhook)
	if err != nil {
		return "", fmt.Errorf("invalid dingtalk webhook URL: %w", err)
	}
	ts := strconv.FormatInt(d.now().UnixMilli(), 10)
	stringToSign := ts + "\n" + d.secret
	mac := hmac.New(sha256.New, []byte(d.secret))
	mac.Write([]byte(stringToSign))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	q := parsed.Query()
	q.Set("timestamp", ts)
	q.Set("sign", sign)
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

func formatMarkdown(msg Message) (string, string) {
	ts := msg.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	timeStr := ts.Format("2006-01-02 15:04:05")

	var statusLabel string
	switch msg.Event {
	case EventSigninSuccess:
		statusLabel = "签到成功"
	case EventAlreadySigned:
		statusLabel = "今日已签到"
	case EventAuthExpired:
		statusLabel = "登录凭据已失效"
	default:
		statusLabel = "签到失败"
	}

	title := fmt.Sprintf("MiniMax 签到 - %s（%s）", statusLabel, msg.AccountName)

	var lines []string
	lines = append(lines, fmt.Sprintf("### MiniMax Code 自动签到：%s", statusLabel))
	lines = append(lines, fmt.Sprintf("- **账号**：%s（%s）", msg.AccountName, strings.ToUpper(msg.Region)))
	if msg.DayNo > 0 {
		lines = append(lines, fmt.Sprintf("- **周期进度**：第 %d/7 天（连续签到 %d 天）", msg.DayNo, msg.StreakDays))
	}
	if msg.Points > 0 {
		lines = append(lines, fmt.Sprintf("- **获得积分**：+%d", msg.Points))
	}
	if strings.TrimSpace(msg.CreditBalance) != "" {
		lines = append(lines, fmt.Sprintf("- **当前积分余额**：%s", msg.CreditBalance))
	}
	if !msg.ExpireAt.IsZero() {
		lines = append(lines, fmt.Sprintf("- **积分有效期至**：%s", msg.ExpireAt.Local().Format("2006-01-02 15:04:05")))
	}
	if strings.TrimSpace(msg.Detail) != "" {
		lines = append(lines, fmt.Sprintf("- **说明**：%s", msg.Detail))
	}
	if msg.Event == EventAuthExpired {
		lines = append(lines, "- **处理建议**：请重新执行 `minimaxcode-autosignin login` 更新该账号的 `refresh_token`。")
	}
	lines = append(lines, fmt.Sprintf("- **时间**：%s", timeStr))

	return title, strings.Join(lines, "\n\n")
}
