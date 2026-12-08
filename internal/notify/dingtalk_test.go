package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDingTalkNotifierSendSigned(t *testing.T) {
	var gotQuery string
	var gotPayload dingTalkPayload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()

	n := NewDingTalkNotifier(srv.URL+"/robot/send?access_token=tok", "SECtestsecret", srv.Client())
	n.now = func() time.Time { return time.UnixMilli(1765156800000) }

	err := n.Send(context.Background(), Message{
		AccountName:   "主账号",
		Region:        "cn",
		Event:         EventSigninSuccess,
		DayNo:         2,
		Points:        400,
		StreakDays:    2,
		CreditBalance: "1,600（免费 1,200 + 购买 400）",
		Timestamp:     time.UnixMilli(1765156800000),
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	if !strings.Contains(gotQuery, "timestamp=1765156800000") || !strings.Contains(gotQuery, "sign=") {
		t.Fatalf("expected signed query params, got: %s", gotQuery)
	}
	if gotPayload.MsgType != "markdown" || !strings.Contains(gotPayload.Markdown.Text, "+400") || !strings.Contains(gotPayload.Markdown.Text, "当前积分余额**：1,600（免费 1,200 + 购买 400）") {
		t.Fatalf("unexpected payload: %+v", gotPayload)
	}
}
