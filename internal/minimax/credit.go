package minimax

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const membershipInfoPath = "/matrix/api/v1/commerce/get_membership_info"

var numericCreditRe = regexp.MustCompile(`^(\d+)(?:\.(\d+))?$`)

// CreditBalance holds the user's current credit balance breakdown.
type CreditBalance struct {
	Total     string
	Purchased string
	Free      string
}

// Summary returns a human-readable credit balance string (e.g. "1,200（免费 800 + 购买 400）").
func (b *CreditBalance) Summary() string {
	if b == nil || b.Total == "" {
		return ""
	}
	totalStr := formatThousands(b.Total)
	if b.Free != "" && b.Purchased != "" {
		return fmt.Sprintf("%s（免费 %s + 购买 %s）", totalStr, formatThousands(b.Free), formatThousands(b.Purchased))
	}
	if b.Free != "" {
		return fmt.Sprintf("%s（免费 %s）", totalStr, formatThousands(b.Free))
	}
	if b.Purchased != "" {
		return fmt.Sprintf("%s（购买 %s）", totalStr, formatThousands(b.Purchased))
	}
	return totalStr
}

type membershipInfoPayload struct {
	OpCreditSummary    *opCreditSummaryPayload `json:"op_credit_summary"`
	OpCreditBalance    json.RawMessage         `json:"opcredit_balance"`
	TotalRemainsCredit json.RawMessage         `json:"total_remains_credit"`
	Data               *membershipInfoPayload  `json:"data"`
}

type opCreditSummaryPayload struct {
	TotalRemainingAmount     json.RawMessage `json:"total_remaining_amount"`
	PurchasedRemainingAmount json.RawMessage `json:"purchased_remaining_amount"`
	PurchasedCredit          json.RawMessage `json:"purchased_credit"`
	FreeRemainingAmount      json.RawMessage `json:"free_remaining_amount"`
	FreeCredit               json.RawMessage `json:"free_credit"`
}

// GetCreditBalance queries /matrix/api/v1/commerce/get_membership_info for the current credit balance.
func (c *Client) GetCreditBalance(ctx context.Context, accessToken string) (*CreditBalance, error) {
	var resp membershipInfoPayload
	if err := c.DoTopLevelJSON(ctx, http.MethodPost, membershipInfoPath, accessToken, map[string]any{}, &resp); err != nil {
		return nil, err
	}

	bal := extractCreditBalance(&resp)
	if bal == nil && resp.Data != nil {
		bal = extractCreditBalance(resp.Data)
	}
	if bal == nil {
		return nil, fmt.Errorf("credit balance fields not found in membership response")
	}
	return bal, nil
}

func extractCreditBalance(p *membershipInfoPayload) *CreditBalance {
	if p == nil {
		return nil
	}
	var total, purchased, free string
	if p.OpCreditSummary != nil {
		total = parseCreditRaw(p.OpCreditSummary.TotalRemainingAmount)
		purchased = firstNonEmpty(
			parseCreditRaw(p.OpCreditSummary.PurchasedRemainingAmount),
			parseCreditRaw(p.OpCreditSummary.PurchasedCredit),
		)
		free = firstNonEmpty(
			parseCreditRaw(p.OpCreditSummary.FreeRemainingAmount),
			parseCreditRaw(p.OpCreditSummary.FreeCredit),
		)
	}
	if total == "" {
		total = firstNonEmpty(
			parseCreditRaw(p.OpCreditBalance),
			parseCreditRaw(p.TotalRemainsCredit),
		)
	}
	if total == "" {
		return nil
	}
	return &CreditBalance{
		Total:     total,
		Purchased: purchased,
		Free:      free,
	}
}

func parseCreditRaw(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if strings.HasPrefix(trimmed, `"`) {
		if err := json.Unmarshal(raw, &s); err != nil {
			return ""
		}
	} else {
		s = trimmed
	}
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	m := numericCreditRe.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	intPart := strings.TrimLeft(m[1], "0")
	if intPart == "" {
		intPart = "0"
	}
	if m[2] == "" {
		return intPart
	}
	return intPart + "." + m[2]
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func formatThousands(numStr string) string {
	intPart := numStr
	if dot := strings.IndexByte(numStr, '.'); dot >= 0 {
		intPart = numStr[:dot]
	}
	n := len(intPart)
	if n <= 3 {
		return intPart
	}
	var b strings.Builder
	rem := n % 3
	if rem > 0 {
		b.WriteString(intPart[:rem])
	}
	for i := rem; i < n; i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(intPart[i : i+3])
	}
	return b.String()
}
