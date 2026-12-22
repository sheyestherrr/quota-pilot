package router

import (
	"time"

	"github.com/kpatdev/quota-router/internal/config"
)

// Same-account retries after a network error.
//
// CPA excludes an account from the current selection round after one failed
// attempt, so the next pick would move the request at once. Rejecting that pick
// ends the round. CPA then starts another round (its request-retry setting) that
// offers every account again, and affinity returns the request to its account.
//
// CPA starts another round only for errors it treats as retryable, and only
// request-retry times. Rejecting in any other case fails the request, so a retry
// needs a confirmed network error, and rejections CPA does not answer lower the
// number of retries.

const (
	retryDelayBase = 500 * time.Millisecond
	retryDelayMax  = 2 * time.Second
	// retryAttemptMax limits retries to attempts that failed quickly: repeating a
	// connection timeout would hold the request for minutes.
	retryAttemptMax = 10 * time.Second
	attemptKeep     = 30 * time.Second
	// retryAnswerWait is how long CPA may take to start the next round.
	retryAnswerWait  = 2 * time.Second
	retryMissLimit   = 2
	retryMissExpires = 30 * time.Minute
)

// attempt is the latest applied pick of one client request.
type attempt struct {
	provider string
	session  string
	authID   string
	at       time.Time
	retries  int       // retries already used on this account
	moved    bool      // the request has left its first account
	failed   bool      // CPA reported a failure of this attempt
	network  bool      // the failure was a network error
	rejected time.Time // when the pick after this attempt was rejected
}

// RetryVerdict is the answer to whether a request should stay on its account.
type RetryVerdict int

const (
	RetryNo RetryVerdict = iota
	// RetryPending means CPA has not reported the failed attempt yet. Usage
	// records arrive asynchronously, usually within a few milliseconds.
	RetryPending
	RetryYes
)

// NetworkRetry decides whether the pick should be rejected so that CPA offers
// the account that just failed again. delay is the time to wait before that.
func (r *Router) NetworkRetry(req PickRequest) (delay time.Duration, v RetryVerdict) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	a := r.attempts[req.RequestKey]
	if a == nil || a.authID != req.LastAuthID || !a.rejected.IsZero() || !r.retryable(a, now) {
		return 0, RetryNo
	}
	for _, c := range req.Candidates {
		if c.ID == a.authID {
			return 0, RetryNo
		}
	}
	if acct := r.accounts[a.authID]; acct != nil && (acct.Disabled || now.Before(acct.Health.CircuitUntil)) {
		return 0, RetryNo
	}
	if !a.failed {
		return 0, RetryPending
	}
	if !a.network {
		return 0, RetryNo
	}
	delay = min(retryDelayBase<<a.retries, retryDelayMax)
	a.retries++
	a.rejected = now.Add(delay)
	r.counters.NetworkRetries++
	return delay, RetryYes
}

func (r *Router) retryable(a *attempt, now time.Time) bool {
	return r.cfg.Mode == config.ModeActive && !a.moved && a.retries < r.retryLimit(now) && now.Sub(a.at) <= retryAttemptMax
}

// retryLimit is network_retries, lowered to what CPA has been seen to answer.
func (r *Router) retryLimit(now time.Time) int {
	if now.Sub(r.retryMissAt) > retryMissExpires {
		clear(r.retryMiss)
	}
	for n := 1; n <= r.cfg.NetworkRetries; n++ {
		if r.retryMiss[n] >= retryMissLimit {
			return n - 1
		}
	}
	return r.cfg.NetworkRetries
}

// NetworkRetryLimit returns the number of retries currently in effect.
func (r *Router) NetworkRetryLimit() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.pruneAttempts(now)
	return r.retryLimit(now)
}

// trackAttempt records a pick as the latest attempt of its request and marks the
// decision when it is a retry on the same account.
func (r *Router) trackAttempt(d *Decision) {
	req := d.request
	d.request = nil
	if req == nil || req.RequestKey == "" {
		return
	}
	r.pruneAttempts(d.At)
	prev := r.attempts[req.RequestKey]
	if prev != nil && !prev.rejected.IsZero() {
		delete(r.retryMiss, prev.retries) // CPA started the next round
	}
	if !d.Applied || r.cfg.NetworkRetries == 0 {
		delete(r.attempts, req.RequestKey)
		return
	}
	next := &attempt{provider: d.Provider, session: d.sessionFull, authID: d.AuthID, at: d.At}
	switch {
	case prev == nil:
		// A later pick of a request that is not tracked (any more).
		next.moved = req.LastAuthID != ""
	case req.LastAuthID == "" && prev.rejected.IsZero() && !prev.moved && !prev.failed:
		// Another request with identical headers. CPA passes no last account on
		// the first pick of a round either, but only after a failure.
	case prev.moved || prev.authID != d.AuthID:
		next.moved = true
	default:
		next.retries = prev.retries
		if prev.rejected.IsZero() {
			next.retries++ // CPA started this round by itself
		}
		d.Retry = next.retries
	}
	r.attempts[req.RequestKey] = next
}

// observeAttempt matches a usage record to its attempt. It reports whether the
// failure will be retried on the same account; such a failure does not count
// towards pausing the account, so one request counts once.
func (r *Router) observeAttempt(o Outcome, provider string, now time.Time) bool {
	started := o.StartedAt
	if started.IsZero() {
		started = now
	}
	var key string
	var best *attempt
	for k, a := range r.attempts {
		if a.provider != provider || a.authID != o.AuthID || a.failed || started.Before(a.at) {
			continue
		}
		if a.session != "" && a.session != o.Session.Key {
			continue
		}
		if best == nil || (a.session != "") != (best.session != "") && a.session != "" ||
			(a.session != "") == (best.session != "") && a.at.After(best.at) {
			key, best = k, a
		}
	}
	if best == nil {
		return false
	}
	if !o.Failed {
		delete(r.attempts, key)
		return false
	}
	best.failed, best.network = true, o.Network
	return o.Network && r.retryable(best, now)
}

func (r *Router) pruneAttempts(now time.Time) {
	for k, a := range r.attempts {
		switch {
		case !a.rejected.IsZero():
			if now.Sub(a.rejected) > retryAnswerWait {
				r.retryMiss[a.retries]++
				r.retryMissAt = now
				delete(r.attempts, k)
			}
		case now.Sub(a.at) > attemptKeep:
			delete(r.attempts, k)
		}
	}
}
