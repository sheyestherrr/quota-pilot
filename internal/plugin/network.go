package plugin

import (
	"crypto/sha256"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kpatdev/quota-router/internal/router"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	retryReportWait = 250 * time.Millisecond
	retryReportStep = 5 * time.Millisecond
)

// networkErrors are texts of failures without an HTTP response. Every entry must
// also be a transient transport error for CPA (isTransientTransportError in
// sdk/cliproxy/auth): CPA does not start another round for other errors.
var networkErrors = []string{
	"dial tcp", "socks connect tcp", // *net.OpError
	"tls handshake timeout", "i/o timeout", "no such host", "server misbehaving",
	"connection refused", "connection reset", "connection aborted", "broken pipe",
	"network is unreachable", "no route to host", "use of closed network connection",
	"unexpected eof", "wsarecv", "wsasend", "a connection attempt failed",
}

// networkError reports whether a failed attempt got no HTTP response because of
// the network or the account's proxy. The text is only matched, never kept.
func networkError(f pluginapi.UsageFailure) bool {
	if f.StatusCode != 0 {
		return false
	}
	text := strings.ToLower(strings.TrimSpace(f.Body))
	// The connection was closed before a response: Post "https://…": … EOF
	if strings.HasPrefix(text, `post "`) && strings.HasSuffix(text, ": eof") {
		return true
	}
	for _, s := range networkErrors {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// requestKey identifies one client request across its picks, for which CPA
// passes no ID. Headers include the body length, so consecutive requests of a
// session differ. The hash stays in memory for a few seconds.
func requestKey(headers http.Header, model, sessionKey string) string {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	write := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	write(model)
	write(sessionKey)
	for _, name := range names {
		write(name)
		for _, v := range headers[name] {
			write(v)
		}
	}
	return string(h.Sum(nil))
}

func (p *Runtime) sleep(d time.Duration) {
	if p.Sleep != nil {
		p.Sleep(d)
		return
	}
	time.Sleep(d)
}

// retryAccount waits and returns true when the pick should be rejected so that
// CPA offers the account that just failed again.
func (p *Runtime) retryAccount(r *router.Router, req router.PickRequest) bool {
	if req.LastAuthID == "" {
		return false
	}
	delay, v := r.NetworkRetry(req)
	for waited := time.Duration(0); v == router.RetryPending && waited < retryReportWait; waited += retryReportStep {
		p.sleep(retryReportStep)
		delay, v = r.NetworkRetry(req)
	}
	if v != router.RetryYes {
		return false
	}
	p.sleep(delay)
	return true
}
