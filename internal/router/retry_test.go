package router

import (
	"testing"
	"time"

	"github.com/kpatdev/quota-router/internal/config"
	"github.com/kpatdev/quota-router/internal/session"
)

type retryRig struct {
	*harness
	session string
}

func newRetryRig(t *testing.T, mods ...func(*config.Config)) *retryRig {
	h := newHarness(t, mods...)
	h.roster("claude", "A", "B", "C")
	h.poll("A", weekly(0, 10*time.Hour))
	h.poll("B", weekly(0, 20*time.Hour))
	h.poll("C", weekly(0, 30*time.Hour))
	return &retryRig{h, "s"}
}

func (g *retryRig) req(key, last string, offered ...string) PickRequest {
	req := PickRequest{Provider: "claude", Model: "m", RequestKey: key, LastAuthID: last, HasSession: true}
	req.Session, _ = session.FromRequest(claudeSession(g.session), nil)
	for _, id := range offered {
		req.Candidates = append(req.Candidates, Candidate{ID: id, Provider: "claude"})
	}
	return req
}

func (g *retryRig) result(auth string, status int, network bool) {
	ref, _ := session.FromRequest(claudeSession(g.session), nil)
	g.r.Observe(Outcome{At: g.now, StartedAt: g.now, AuthID: auth, Provider: "claude", Model: "m", Session: ref, HasSession: true, Status: status, Failed: status != 200, Network: network})
}

func (g *retryRig) verdict(req PickRequest, want RetryVerdict, delay time.Duration) {
	g.t.Helper()
	if d, v := g.r.NetworkRetry(req); v != want || d != delay {
		g.t.Fatalf("got verdict %d after %s, want %d after %s", v, d, want, delay)
	}
}

// fail runs one request that fails on A with network errors until it moves to B.
func (g *retryRig) fail(key string) {
	g.t.Helper()
	expectRetry(g.t, g.r.Pick(g.req(key, "", "A", "B", "C")), "A", 0)
	for n := 1; n <= 2; n++ {
		g.result("A", 0, true)
		g.verdict(g.req(key, "A", "B", "C"), RetryYes, retryDelayBase<<(n-1))
		expectRetry(g.t, g.r.Pick(g.req(key, "", "A", "B", "C")), "A", n)
	}
	g.result("A", 0, true)
	g.verdict(g.req(key, "A", "B", "C"), RetryNo, 0)
	expect(g.t, g.r.Pick(g.req(key, "A", "B", "C")), OutcomeFailover, "B")
}

func expectRetry(t *testing.T, d Decision, auth string, retry int) {
	t.Helper()
	if d.AuthID != auth || d.Retry != retry {
		t.Fatalf("got %s retry %d (%s, %s), want %s retry %d", d.AuthID, d.Retry, d.Outcome, d.Cause, auth, retry)
	}
}

func TestNetworkErrorStaysOnTheAccount(t *testing.T) {
	g := newRetryRig(t)
	g.fail("r1")
	// The account that took over is not retried: the request already moved.
	g.result("B", 0, true)
	g.verdict(g.req("r1", "B", "C"), RetryNo, 0)
	expect(t, g.r.Pick(g.req("r1", "B", "C")), OutcomeFailover, "C")
	g.result("C", 200, false)
	expect(t, g.r.Pick(g.req("r2", "", "A", "B", "C")), OutcomeAffinity, "A")
	if n := g.r.Counters().NetworkRetries; n != 2 {
		t.Fatalf("network retries: %d", n)
	}
}

func TestRetriedRequestCountsAsOneFailure(t *testing.T) {
	g := newRetryRig(t)
	paused := func() bool { return g.now.Before(g.r.accounts["A"].Health.CircuitUntil) }
	for _, key := range []string{"r1", "r2"} {
		g.fail(key)
		if paused() {
			t.Fatalf("paused after %s", key)
		}
	}
	g.fail("r3")
	if !paused() {
		t.Fatal("three failed requests did not pause the account")
	}
	// A retry that succeeds clears the failures.
	g = newRetryRig(t)
	g.fail("r1")
	g.r.Pick(g.req("r2", "", "A", "B", "C"))
	g.result("A", 0, true)
	g.verdict(g.req("r2", "A", "B", "C"), RetryYes, retryDelayBase)
	expectRetry(t, g.r.Pick(g.req("r2", "", "A", "B", "C")), "A", 1)
	g.result("A", 200, false)
	if n := g.r.accounts["A"].Health.TransientCount; n != 0 {
		t.Fatalf("failures after success: %d", n)
	}
}

func TestOnlyFastNetworkErrorsAreRetried(t *testing.T) {
	for name, status := range map[string]int{"unauthorized": 401, "rate limited": 429, "server error": 503, "unknown error": 0} {
		g := newRetryRig(t)
		g.r.Pick(g.req("r", "", "A", "B", "C"))
		g.result("A", status, false)
		if _, v := g.r.NetworkRetry(g.req("r", "A", "B", "C")); v != RetryNo {
			t.Errorf("%s: verdict %d", name, v)
		}
	}
	g := newRetryRig(t)
	g.r.Pick(g.req("r", "", "A", "B", "C"))
	g.advance(retryAttemptMax + time.Second)
	g.result("A", 0, true)
	g.verdict(g.req("r", "A", "B", "C"), RetryNo, 0)
	if n := g.r.accounts["A"].Health.TransientCount; n != 1 {
		t.Fatalf("a failure without retry must count: %d", n)
	}

	for name, mod := range map[string]func(*config.Config){
		"disabled": func(c *config.Config) { c.NetworkRetries = 0 },
		"shadow":   func(c *config.Config) { c.Mode = config.ModeShadow },
	} {
		g := newRetryRig(t, mod)
		g.r.Pick(g.req("r", "", "A", "B", "C"))
		g.result("A", 0, true)
		if _, v := g.r.NetworkRetry(g.req("r", "A", "B", "C")); v != RetryNo {
			t.Errorf("%s: verdict %d", name, v)
		}
	}
}

func TestRetryWaitsForTheFailureReport(t *testing.T) {
	g := newRetryRig(t)
	g.r.Pick(g.req("r", "", "A", "B", "C"))
	g.verdict(g.req("r", "A", "B", "C"), RetryPending, 0)
	g.result("A", 0, true)
	g.verdict(g.req("r", "A", "B", "C"), RetryYes, retryDelayBase)
}

func TestConcurrentRequestsRetryIndependently(t *testing.T) {
	g := newRetryRig(t)
	g.r.Pick(g.req("r1", "", "A", "B", "C"))
	g.advance(time.Millisecond)
	g.session = "other"
	g.r.Pick(g.req("r2", "", "A", "B", "C"))
	g.result("A", 503, false)
	g.session = "s"
	g.result("A", 0, true)
	g.verdict(g.req("r1", "A", "B", "C"), RetryYes, retryDelayBase)
	g.session = "other"
	g.verdict(g.req("r2", "A", "B", "C"), RetryNo, 0)
}

func TestUnansweredRejectionsLowerTheLimit(t *testing.T) {
	g := newRetryRig(t)
	reject := func(key string) {
		t.Helper()
		g.r.Pick(g.req(key, "", "A", "B", "C"))
		g.result("A", 0, true)
		g.verdict(g.req(key, "A", "B", "C"), RetryYes, retryDelayBase)
		g.advance(retryDelayBase + retryAnswerWait + time.Millisecond)
	}
	reject("r1")
	if n := g.r.NetworkRetryLimit(); n != 2 {
		t.Fatalf("one cancelled request lowered the limit to %d", n)
	}
	reject("r2")
	if n := g.r.NetworkRetryLimit(); n != 0 {
		t.Fatalf("limit %d after CPA ignored two rejections", n)
	}
	g.r.Pick(g.req("r3", "", "A", "B", "C"))
	g.result("A", 0, true)
	g.verdict(g.req("r3", "A", "B", "C"), RetryNo, 0)
	expect(t, g.r.Pick(g.req("r3", "A", "B", "C")), OutcomeFailover, "B")

	g.advance(retryMissExpires + time.Second)
	if n := g.r.NetworkRetryLimit(); n != 2 {
		t.Fatalf("limit was not restored: %d", n)
	}
	reject("r4")
	reject("r5")
	g.r.Configure(g.r.Config())
	if n := g.r.NetworkRetryLimit(); n != 2 {
		t.Fatalf("saving settings did not restore the limit: %d", n)
	}
}

func TestAttemptsAreForgotten(t *testing.T) {
	g := newRetryRig(t)
	for _, key := range []string{"r1", "r2", "r3"} {
		g.r.Pick(g.req(key, "", "A", "B", "C"))
	}
	g.advance(attemptKeep + time.Second)
	g.r.Pick(g.req("r4", "", "A", "B", "C"))
	if n := len(g.r.attempts); n != 1 {
		t.Fatalf("%d attempts kept", n)
	}
}
