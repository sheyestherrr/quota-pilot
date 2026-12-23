package plugin

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kpatdev/quota-router/internal/config"
	"github.com/kpatdev/quota-router/internal/idmap"
	"github.com/kpatdev/quota-router/internal/session"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	claudeFormat = "claude"
	// Requests whose completion CPA never reports are forgotten after this idle time.
	mappedIdle = time.Hour
	// A usage record arrives when its request ends, which can take long.
	sessionIdle = 24 * time.Hour
)

// Response headers that identify a request at the provider or the account that
// served it. They are removed, not mapped: CPA forwards upstream headers only with
// passthrough-headers, but always those that a plugin changed.
var identifyingHeaders = []string{
	"Request-Id", "X-Request-Id", "X-Amzn-Requestid", "Cf-Ray",
	"Anthropic-Organization-Id", "Anthropic-Workspace-Id", "Anthropic-User-Profile-Id",
}

// mapping connects ID mapping to CPA's interceptors. CPA calls them only while
// id_mapping is on.
type mapping struct {
	mu         sync.Mutex
	on         bool
	perAccount bool
	dir        string
	mapper     *idmap.Mapper // kept while the mapping is off: running responses may still use it
	err        string
	requests   map[string]mapped   // by CPA request ID
	sessions   map[string]unmapped // by the session identity the upstream gets
	log        idmap.Log           // for the dashboard
}

// unmapped is the client's identity of a session. CPA's usage records name the
// session as the upstream got it, but bindings use the client's identity.
type unmapped struct {
	id   string
	used time.Time
}

// mapped is how the last attempt of a running request was mapped. Its response
// must use the same settings even if they change meanwhile.
type mapped struct {
	mapper  *idmap.Mapper
	account string // empty when accounts share their IDs
	used    time.Time

	session, authID string // for the log
}

// configure applies the settings. A key error does not fail the registration:
// that would leave requests running with unmapped IDs. They are refused instead.
func (m *mapping) configure(cfg config.Config, dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.on, m.perAccount, m.dir = cfg.IDMapping, cfg.IDMappingPerAccount, dir
	m.open()
	if !m.on {
		m.log.Clear()
	}
}

// open loads the key if it is needed. It runs again on every use until it
// succeeds, so a repaired key file takes effect at once.
func (m *mapping) open() {
	m.err = ""
	if !m.on || m.mapper != nil {
		return
	}
	mapper, err := idmap.Open(m.dir)
	if err != nil {
		m.err = err.Error()
		return
	}
	m.mapper = mapper
}

// problem describes why requests are refused, if they are.
func (m *mapping) problem() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.open()
	return m.err
}

// begin records how an attempt is mapped. ok is false when the IDs cannot be mapped.
func (m *mapping) begin(requestID, authID, session string, now time.Time) (r mapped, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.open()
	account := authID
	if !m.perAccount {
		account = ""
	}
	if !m.on || m.mapper == nil || requestID == "" || m.perAccount && account == "" {
		return mapped{}, false
	}
	if m.requests == nil {
		m.requests = map[string]mapped{}
	}
	r = mapped{m.mapper, account, now, session, authID}
	m.requests[requestID] = r
	return r, true
}

// of returns how a running request was mapped; ok is false when it was not.
func (m *mapping) of(requestID string, now time.Time) (r mapped, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok = m.requests[requestID]; ok {
		r.used = now
		m.requests[requestID] = r
	}
	return r, ok
}

// headers returns the request headers whose IDs change. CPA takes headers that
// are missing from the client's request, so they are replaced, never removed.
func (m *mapping) headers(r mapped, h http.Header, meta map[string]any, found *[]idmap.Found) http.Header {
	out := http.Header{}
	for name, values := range h {
		n := strings.ToLower(name)
		if n != "x-client-request-id" && !(strings.HasPrefix(n, "x-claude-") && strings.HasSuffix(n, "-id")) {
			// CPA forwards these as well.
			if strings.HasPrefix(n, "anthropic-") || strings.HasPrefix(n, "x-stainless-") || strings.HasPrefix(n, "x-claude-") {
				unknownHeader(name, values, found)
			}
			continue
		}
		changed := false
		to := make([]string, len(values))
		for i, v := range values {
			id := strings.TrimSpace(v)
			to[i] = r.mapper.ToUpstream(idmap.Client, r.account, id)
			changed = changed || to[i] != v
			if id != "" {
				*found = append(*found, idmap.Found{Kind: idmap.Client, Field: name, From: id, To: to[i]})
			}
		}
		if changed {
			out[name] = to
		}
	}
	if len(out) == 0 {
		return nil
	}
	sent := maps.Clone(h)
	maps.Copy(sent, out)
	client, _ := session.FromRequest(h, meta)
	upstream, _ := session.FromRequest(sent, meta)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions == nil {
		m.sessions = map[string]unmapped{}
	}
	for to, from := range map[string]string{upstream.ID: client.ID, upstream.ParentID: client.ParentID} {
		if to != from {
			m.sessions[to] = unmapped{from, r.used}
		}
	}
	return out
}

// clientSession returns the client's identity of a session in a usage record.
func (m *mapping) clientSession(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[strings.TrimSpace(id)]; ok {
		return s.id
	}
	return id
}

func (m *mapping) forget(requestID string) {
	m.mu.Lock()
	delete(m.requests, requestID)
	m.mu.Unlock()
}

func (m *mapping) prune(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.requests {
		if now.Sub(r.used) > mappedIdle {
			delete(m.requests, id)
		}
	}
	for id, s := range m.sessions {
		if now.Sub(s.used) > sessionIdle {
			delete(m.sessions, id)
		}
	}
	m.log.Prune(now.Add(-sessionIdle))
}

// mapRequest runs after CPA chose the account and before it sends the request.
// Every attempt starts from the client's request, so IDs are never mapped twice.
func (p *Runtime) mapRequest(in Request) pluginapi.RequestInterceptResponse {
	var req pluginapi.RequestInterceptRequest
	if in.Borrow(&req) != nil {
		return refuse()
	}
	if req.SourceFormat != claudeFormat || req.ToFormat != claudeFormat {
		p.mapping.forget(req.RequestID) // an earlier attempt may have used another format
		return pluginapi.RequestInterceptResponse{}
	}
	account, _ := req.Metadata["selected_auth_id"].(string)
	ref, _ := session.FromRequest(req.Headers, req.Metadata)
	now := p.now()
	r, ok := p.mapping.begin(req.RequestID, strings.TrimSpace(account), session.Short(ref.Key), now)
	if !ok {
		return refuse()
	}
	var headers, body []idmap.Found
	out := pluginapi.RequestInterceptResponse{
		Headers:   p.mapping.headers(r, req.Headers, req.Metadata, &headers),
		BodyEdits: r.mapper.Request(req.Body, r.account, &body),
	}
	p.mapping.log.Request(r.session, r.authID, req.Body, headers, body, now)
	return out
}

// refuse ends a request whose IDs cannot be mapped. CPA ignores interceptor
// errors and would send the request with the client's IDs.
func refuse() pluginapi.RequestInterceptResponse {
	body, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{
		"type":    "api_error",
		"message": "quota-pilot could not map the IDs of this request. See the quota-pilot dashboard, or set id_mapping to false.",
	}})
	return pluginapi.RequestInterceptResponse{
		Terminate: true, StatusCode: http.StatusInternalServerError,
		ResponseHeaders: http.Header{"Content-Type": {"application/json"}}, ResponseBody: body,
	}
}

func (p *Runtime) mapResponse(in Request) (pluginapi.ResponseInterceptResponse, error) {
	var req pluginapi.ResponseInterceptRequest
	if err := in.Borrow(&req); err != nil {
		return pluginapi.ResponseInterceptResponse{}, err
	}
	now := p.now()
	if r, ok := p.mapping.of(req.RequestID, now); ok && req.SourceFormat == claudeFormat {
		names, removed, found := identifying(req.ResponseHeaders)
		body := r.mapper.Response(req.Body, r.account, &found)
		p.mapping.log.Response(r.session, r.authID, removed, found, now)
		return pluginapi.ResponseInterceptResponse{Body: body, ClearHeaders: names}, nil
	}
	return pluginapi.ResponseInterceptResponse{}, nil
}

func (p *Runtime) mapChunk(in Request) (pluginapi.StreamChunkInterceptResponse, error) {
	var req pluginapi.StreamChunkInterceptRequest
	if err := in.Borrow(&req); err != nil {
		return pluginapi.StreamChunkInterceptResponse{}, err
	}
	now := p.now()
	if r, ok := p.mapping.of(req.RequestID, now); ok && req.SourceFormat == claudeFormat {
		if req.ChunkIndex == pluginapi.StreamChunkHeaderInitIndex {
			names, removed, found := identifying(req.ResponseHeaders)
			p.mapping.log.Response(r.session, r.authID, removed, found, now)
			return pluginapi.StreamChunkInterceptResponse{ClearHeaders: names}, nil
		}
		var found []idmap.Found
		body := r.mapper.Event(req.Body, r.account, &found)
		p.mapping.log.Response(r.session, r.authID, nil, found, now)
		return pluginapi.StreamChunkInterceptResponse{Body: body}, nil
	}
	return pluginapi.StreamChunkInterceptResponse{}, nil
}

// identifying returns the headers to remove, their IDs, and the IDs in headers
// that the plugin does not know.
func identifying(h http.Header) (names []string, removed, unknown []idmap.Found) {
	for _, name := range identifyingHeaders {
		if values := h.Values(name); len(values) > 0 {
			names = append(names, name)
			for _, v := range values {
				removed = append(removed, idmap.Found{Field: name, From: v})
			}
		}
	}
	for name, values := range h {
		if !slices.Contains(names, http.CanonicalHeaderKey(name)) {
			unknownHeader(name, values, &unknown)
		}
	}
	return names, removed, unknown
}

// unknownHeader reports a header that is not mapped if its name says that it is an ID.
func unknownHeader(name string, values []string, found *[]idmap.Found) {
	n := strings.ToLower(name)
	if !strings.HasSuffix(n, "-id") && !strings.HasSuffix(n, "-uuid") {
		return
	}
	for _, v := range values {
		if v != "" {
			*found = append(*found, idmap.Found{Field: name, From: v, To: v})
		}
	}
}
