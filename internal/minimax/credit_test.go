package minimax

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetCreditBalanceWithSummary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != membershipInfoPath {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"base_resp": {"status_code": 0, "status_msg": "ok"},
			"op_credit_summary": {
				"total_remaining_amount": "1,600",
				"purchased_remaining_amount": 400,
				"free_remaining_amount": "1200"
			}
		}`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "cn", srv.Client())
	bal, err := client.GetCreditBalance(context.Background(), "test-at")
	if err != nil {
		t.Fatalf("GetCreditBalance failed: %v", err)
	}
	if bal.Total != "1600" || bal.Purchased != "400" || bal.Free != "1200" {
		t.Fatalf("unexpected balance: %+v", bal)
	}
	want := "1,600（免费 1,200 + 购买 400）"
	if got := bal.Summary(); got != want {
		t.Fatalf("Summary mismatch: got %q, want %q", got, want)
	}
}

func TestGetCreditBalanceFallbackField(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"base_resp": {"status_code": 0, "status_msg": "ok"},
			"opcredit_balance": 850
		}`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "cn", srv.Client())
	bal, err := client.GetCreditBalance(context.Background(), "test-at")
	if err != nil {
		t.Fatalf("GetCreditBalance failed: %v", err)
	}
	if got := bal.Summary(); got != "850" {
		t.Fatalf("Summary mismatch: got %q, want %q", got, "850")
	}
}
