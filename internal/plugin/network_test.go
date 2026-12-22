package plugin

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kpatdev/quota-router/internal/session"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const connectionReset = `Post "https://api.anthropic.com/v1/messages?beta=true": claude tls: handshake upstream: read tcp 127.0.0.1:1->127.0.0.1:2: read: connection reset by peer`

func TestNetworkErrorTexts(t *testing.T) {
	for text, want := range map[string]bool{
		connectionReset: true,
		`Post "https://api.anthropic.com/v1/messages": EOF`:                                                                                                true,
		`Post "https://api.anthropic.com/v1/messages": claude tls: handshake upstream: EOF`:                                                                true,
		`Post "https://chatgpt.com/x": utls: dial upstream: socks connect tcp 127.0.0.1:7890->chatgpt.com:443: unknown error general SOCKS server failure`: true,
		`dial tcp: lookup api.anthropic.com: no such host`:                                                                                                 true,
		`Post "https://x": net/http: TLS handshake timeout`:                                                                                                true,
		// CPA does not start another round for these.
		`Post "https://x": claude tls: dial upstream: proxy CONNECT returned status 502 Bad Gateway`: false,
		`Post "https://x": context canceled`: false,
		`decode response: EOF`:               false,
		``:                                   false,
	} {
		if got := networkError(pluginapi.UsageFailure{Body: text}); got != want {
			t.Errorf("%q: got %v", text, got)
		}
	}
	if networkError(pluginapi.UsageFailure{StatusCode: 502, Body: "connection refused"}) {
		t.Error("an HTTP response is not a network error")
	}
}

func TestRequestKeySeparatesRequests(t *testing.T) {
	h := http.Header{"Content-Length": {"100"}, "X-Claude-Code-Session-Id": {"s"}}
	key := requestKey(h, "m", "k")
	if key != requestKey(h.Clone(), "m", "k") {
		t.Fatal("key is not stable")
	}
	h.Set("Content-Length", "101")
	if key == requestKey(h, "m", "k") {
		t.Fatal("different requests share a key")
	}
}

// TestNetworkRetryThroughRPC plays CPA's side: a rejected pick ends the round,
// and the next round offers every account again without a last account.
func TestNetworkRetryThroughRPC(t *testing.T) {
	g := newRig(t, t.TempDir())
	g.host.set("claude", "A", "B")
	g.fetcher.set("A", 10, 10*time.Hour)
	g.fetcher.set("B", 10, 20*time.Hour)
	var slept time.Duration
	var onSleep func()
	g.p.Sleep = func(d time.Duration) {
		slept += d
		g.advance(d)
		if f := onSleep; f != nil {
			onSleep = nil
			f()
		}
	}
	g.register("mode: active")
	g.refreshQuota()

	headers := headersFor("claude", "s")
	pick := func(last string, ids ...string) (resp pluginapi.SchedulerPickResponse) {
		t.Helper()
		req := pluginapi.SchedulerPickRequest{Provider: "claude", Providers: []string{"claude"}, Model: "m"}
		req.Options.Headers = headers
		req.Options.Metadata = map[string]any{"caller_scope": session.CallerScope(clientKey)}
		if last != "" {
			req.Options.Metadata["selected_auth_id"] = last
		}
		for _, id := range ids {
			req.Candidates = append(req.Candidates, pluginapi.SchedulerAuthCandidate{ID: id, Provider: "claude"})
		}
		if err := json.Unmarshal(g.call(pluginabi.MethodSchedulerPick, req), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	drop := func() {
		g.call(pluginabi.MethodUsageHandle, pluginapi.UsageRecord{Provider: "claude", Model: "m", AuthID: "A", SessionID: "claude:s", APIKey: clientKey,
			RequestedAt: g.clock(), Failed: true, Failure: pluginapi.UsageFailure{Body: connectionReset}})
	}

	if r := pick("", "A", "B"); r.AuthID != "A" {
		t.Fatalf("%+v", r)
	}
	onSleep = drop // the record arrives while the pick is waiting for it
	if r := pick("A", "B"); !r.Handled || !r.Reject || r.AuthID != "" || slept != retryReportStep+500*time.Millisecond {
		t.Fatalf("%+v after %s", r, slept)
	}
	if r := pick("", "A", "B"); r.AuthID != "A" {
		t.Fatalf("%+v", r)
	}
	drop()
	if r := pick("A", "B"); !r.Reject {
		t.Fatalf("%+v", r)
	}
	if r := pick("", "A", "B"); r.AuthID != "A" {
		t.Fatalf("%+v", r)
	}
	drop()
	if r := pick("A", "B"); r.Reject || r.AuthID != "B" {
		t.Fatalf("retries used up: %+v", r)
	}

	// Without a failure record the request moves on after a short wait.
	headers = headersFor("claude", "s2")
	first := pick("", "A", "B").AuthID
	slept = 0
	if r := pick(first, "B"); first != "A" || r.Reject || r.AuthID != "B" || slept > retryReportWait {
		t.Fatalf("%s then %+v after %s", first, r, slept)
	}

	_, body := g.mgmt(http.MethodGet, "/v0/management/plugins/kpatdev-quota-router/activity", nil, "")
	if !strings.Contains(body, `"retry":2`) || !strings.Contains(body, `"network":true`) || strings.Contains(body, "handshake") {
		t.Fatalf("activity: %s", body)
	}
}
