package router

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/kpatdev/quota-router/internal/config"
	"github.com/kpatdev/quota-router/internal/quota"
)

func exclusive(c *config.Config) {
	c.ExclusiveAccounts = true
	c.PollInterval = 6 * time.Hour
	c.MaxAge = 24 * time.Hour
}

func sonnetWeekly(used float64, reset time.Duration) win {
	return win{quota.ModelWeekly, "sonnet", used, reset}
}

// claudeHeaders reports the five-hour and weekly windows as fractions.
func (h *harness) claudeHeaders(fiveHour, weekly float64) http.Header {
	set := func(out http.Header, name string, used float64, reset time.Duration) {
		base := "Anthropic-Ratelimit-Unified-" + name + "-"
		out.Set(base+"Utilization", strconv.FormatFloat(used, 'f', -1, 64))
		out.Set(base+"Reset", strconv.FormatInt(h.now.Add(reset).Unix(), 10))
	}
	out := http.Header{}
	set(out, "5h", fiveHour, 5*time.Hour)
	set(out, "7d", weekly, 7*24*time.Hour)
	return out
}

func (h *harness) wantDue(want int, when string) {
	h.t.Helper()
	if due := h.r.DuePolls(); len(due) != want {
		h.t.Fatalf("%s: %d polls due, want %d", when, len(due), want)
	}
	if next := h.r.NextPollAt(); want == 0 && !next.IsZero() && !next.After(h.now) {
		h.t.Fatalf("%s: poller would wake for nothing at %s", when, next)
	}
}

func TestExclusiveIdleAccountIsPolledOnce(t *testing.T) {
	h := newHarness(t, exclusive)
	h.roster("claude", "A")
	h.wantDue(1, "new account")
	h.poll("A", fiveHour(20, 3*time.Hour), weekly(40, 50*time.Hour), sonnetWeekly(30, 50*time.Hour))
	for range 14 * 24 * 2 { // two weeks, across every reset
		h.advance(30 * time.Minute)
		h.wantDue(0, "idle")
	}
	h.relogin("A")
	h.wantDue(0, "token refresh")
	expect(t, h.pick("claude", "claude-sonnet-5", nil, "A"), OutcomeNoSession, "A")

	acc := h.r.Accounts()[0]
	if acc.NextPollAt != nil || !acc.PollNotNeeded || acc.QuotaState != "ready" {
		t.Fatalf("idle account view: %+v", acc)
	}
	for _, w := range acc.Windows {
		if w.Used != 0 || w.Stale || w.Passed || w.Source != string(quota.SourceReset) {
			t.Fatalf("window not restated after its reset: %+v", w)
		}
		// Weekly windows reset at the same time every week: 50 h after t0, plus two weeks.
		if w.Kind == string(quota.FiveHour) {
			if w.ResetsAt != nil {
				t.Fatalf("a five-hour window starts with a request: %+v", w)
			}
		} else if want := t0.Add(50*time.Hour + 14*24*time.Hour); w.ResetsAt == nil || !w.ResetsAt.Equal(want) {
			t.Fatalf("next weekly reset %v, want %s", w.ResetsAt, want)
		}
	}

	restarted := New(h.r.Config(), func() time.Time { return h.now })
	restarted.Import(h.r.Export())
	h.r = restarted
	h.roster("claude")
	h.wantDue(0, "restart")
	expect(t, h.pick("claude", "claude-sonnet-5", nil, "A"), OutcomeNoSession, "A")
}

func TestExclusiveExhaustedWindowResetsOnTime(t *testing.T) {
	h := newHarness(t, exclusive)
	h.roster("claude", "A", "B")
	h.poll("A", fiveHour(100, time.Hour), weekly(40, 50*time.Hour))
	h.poll("B", weekly(50, 100*time.Hour))
	h.advance(59 * time.Minute)
	expect(t, h.pick("claude", "m", nil, "A", "B"), OutcomeNoSession, "B")
	h.advance(time.Minute)
	expect(t, h.pick("claude", "m", nil, "A", "B"), OutcomeNoSession, "B")
	h.advance(time.Minute)
	expect(t, h.pick("claude", "m", nil, "A", "B"), OutcomeNoSession, "A")
	h.wantDue(0, "after the reset")

	// The provider disagrees: its headers win.
	hdr := h.claudeHeaders(1, 0.4)
	hdr.Set("Anthropic-Ratelimit-Unified-5h-Status", "rejected")
	h.observe("claude", "m", "A", nil, 429, hdr)
	expect(t, h.pick("claude", "m", nil, "A", "B"), OutcomeNoSession, "B")
}

func TestExclusiveHeadersReplacePolls(t *testing.T) {
	h := newHarness(t, exclusive)
	h.roster("claude", "A")
	h.poll("A", fiveHour(0, 5*time.Hour), weekly(0, 7*24*time.Hour), sonnetWeekly(0, 7*24*time.Hour))
	for range 3 * 24 {
		h.advance(time.Hour)
		h.observe("claude", "claude-opus-5-6", "A", nil, 200, h.claudeHeaders(0.2, 0.3))
		h.wantDue(0, "windows covered by headers")
	}
	// A failed request consumes nothing.
	h.observe("claude", "claude-sonnet-5", "A", nil, 500, nil)
	h.wantDue(0, "failed request")

	// The Sonnet window is not in the headers, so its use needs a poll.
	h.observe("claude", "claude-sonnet-5", "A", nil, 200, h.claudeHeaders(0.2, 0.3))
	h.wantDue(1, "used window missing from headers")
	h.poll("A", fiveHour(20, 5*time.Hour), weekly(30, 100*time.Hour), sonnetWeekly(5, 100*time.Hour))
	h.advance(time.Minute)
	h.observe("claude", "claude-sonnet-5", "A", nil, 200, h.claudeHeaders(0.2, 0.3))
	restarted := New(h.r.Config(), func() time.Time { return h.now })
	restarted.Import(h.r.Export())
	h.r = restarted
	h.roster("claude")
	h.advance(6*time.Hour - 2*time.Minute)
	h.wantDue(0, "within poll_interval")
	h.advance(time.Minute)
	h.wantDue(1, "after poll_interval")
}

func TestExclusiveStaleCountsFromFirstUnreportedUse(t *testing.T) {
	h := newHarness(t, exclusive)
	h.roster("claude", "A")
	h.poll("A", weekly(10, 30*24*time.Hour), sonnetWeekly(10, 30*24*time.Hour))
	h.advance(5 * 24 * time.Hour)
	state := func() string {
		h.pick("claude", "claude-sonnet-5", nil, "A")
		return h.r.Accounts()[0].QuotaState
	}
	h.observe("claude", "claude-sonnet-5", "A", nil, 200, h.claudeHeaders(0.1, 0.1))
	h.advance(23 * time.Hour)
	h.observe("claude", "claude-sonnet-5", "A", nil, 200, h.claudeHeaders(0.1, 0.1))
	if got := state(); got != "ready" {
		t.Fatalf("within max_age: %s", got)
	}
	h.advance(time.Hour)
	if got := state(); got != "stale" {
		t.Fatalf("after max_age: %s", got)
	}
}

func TestExclusiveUseAfterResetNeedsPoll(t *testing.T) {
	h := newHarness(t, exclusive)
	h.roster("claude", "A")
	h.poll("A", weekly(10, 30*24*time.Hour), sonnetWeekly(80, 10*time.Hour))
	h.advance(time.Hour)
	h.observe("claude", "claude-sonnet-5", "A", nil, 200, h.claudeHeaders(0.1, 0.1))
	h.advance(10 * time.Hour)
	h.wantDue(0, "the reset cleared the unreported use")
	h.observe("claude", "claude-sonnet-5", "A", nil, 200, h.claudeHeaders(0.1, 0.1))
	h.wantDue(1, "used again after the reset")
}

func TestExclusiveUnreportedUseInLaterWeek(t *testing.T) {
	h := newHarness(t, exclusive)
	h.roster("claude", "A")
	h.poll("A", weekly(10, 30*24*time.Hour), sonnetWeekly(80, 24*time.Hour))
	for range 2 { // unreported uses on days 7 and 14; Sonnet resets on days 1, 8, and 15
		h.advance(7 * 24 * time.Hour)
		h.observe("claude", "claude-sonnet-5", "A", nil, 200, h.claudeHeaders(0.1, 0.1))
	}
	h.wantDue(1, "used in the current week")
	h.advance(12 * time.Hour)
	h.wantDue(1, "same week")
	h.advance(24 * time.Hour)
	h.wantDue(0, "unused since the last weekly reset")
}

func TestExclusiveRankingAfterWeeklyReset(t *testing.T) {
	for provider, want := range map[string]string{"claude": "A", "codex": "B"} {
		t.Run(provider, func(t *testing.T) {
			h := newHarness(t, exclusive, func(c *config.Config) { c.Strategy = config.StrategyBalanced })
			h.roster(provider, "A", "B")
			h.poll("A", weekly(80, 3*time.Hour))
			h.advance(3*time.Hour + 48*time.Hour)
			h.poll("B", weekly(50, 6*24*time.Hour))
			// A idles for two days after its reset. Claude resets it again in five
			// days, before B. For Codex the next reset is unknown, so A ranks last.
			d := h.pick(provider, "m", nil, "A", "B")
			expect(t, d, OutcomeNoSession, want)
			if len(d.Ranked) != 2 {
				t.Fatalf("both accounts must be ranked: %+v", d.Ranked)
			}
			h.wantDue(0, "idle")
		})
	}
}

func TestExclusiveHeadersReplaceComputedReset(t *testing.T) {
	h := newHarness(t, exclusive)
	h.roster("claude", "A")
	h.poll("A", weekly(80, time.Hour))
	h.advance(24 * time.Hour)
	h.observe("claude", "m", "A", nil, 200, h.claudeHeaders(0.1, 0.2))
	for _, w := range h.r.Accounts()[0].Windows {
		if w.Kind == string(quota.Weekly) && (w.Source != string(quota.SourcePassive) || w.Used != 20 || !w.ResetsAt.Equal(h.now.Add(7*24*time.Hour))) {
			t.Fatalf("headers must win: %+v", w)
		}
	}
}

func TestExclusiveManualRefreshAndFailures(t *testing.T) {
	h := newHarness(t, exclusive)
	h.roster("claude", "A")
	fail := func(status int) time.Duration {
		h.r.ApplyPoll("A", quota.Snapshot{}, "", &quota.Error{Code: "quota_http_" + strconv.Itoa(status), Status: status})
		if next := h.r.NextPollAt(); !next.IsZero() {
			return next.Sub(h.now)
		}
		return 0
	}
	var delay time.Duration
	for range 12 {
		delay = fail(500)
	}
	if delay != 6*time.Hour {
		t.Fatalf("retries must slow down to poll_interval, got %s", delay)
	}
	h.poll("A", weekly(10, 100*time.Hour))
	h.wantDue(0, "polled")
	if n, _ := h.r.RequestRefresh("A"); n != 1 {
		t.Fatal("manual refresh refused")
	}
	h.wantDue(1, "manual refresh")
	if d := fail(500); d != 0 {
		t.Fatalf("a failed manual refresh must not start retries, got %s", d)
	}
	// A rejected login is verified once the credential file changes.
	h.observe("claude", "m", "A", nil, 401, nil)
	h.wantDue(0, "rejected login")
	h.relogin("A")
	h.wantDue(1, "new login")
	h.poll("A", weekly(10, 100*time.Hour))
	h.wantDue(0, "verified login")
	expect(t, h.pick("claude", "m", nil, "A"), OutcomeNoSession, "A")
}

func TestExclusiveSwitchesBothWays(t *testing.T) {
	h := newHarness(t)
	h.roster("claude", "A")
	h.poll("A", weekly(10, 100*time.Hour))
	h.advance(time.Hour)
	h.wantDue(1, "off")
	cfg := h.r.Config()
	exclusive(&cfg)
	h.r.Configure(cfg)
	h.wantDue(0, "on")
	cfg.ExclusiveAccounts = false
	h.r.Configure(cfg)
	h.wantDue(1, "off again")
}
