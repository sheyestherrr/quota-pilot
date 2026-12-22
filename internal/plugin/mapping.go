package plugin

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kpatdev/quota-router/internal/config"
	"github.com/kpatdev/quota-router/internal/idmap"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	claudeFormat = "claude"
	// Requests whose completion CPA never reports are forgotten after this idle time.
	mappedIdle = time.Hour
)

// mapping connects ID mapping to CPA's interceptors. CPA calls them only while
// id_mapping is on.
type mapping struct {
	mu         sync.Mutex
	on         bool
	perAccount bool
	dir        string
	mapper     *idmap.Mapper // kept while the mapping is off: running responses may still use it
	err        string
	requests   map[string]mapped // by CPA request ID
}

// mapped is how the last attempt of a running request was mapped. Its response
// must use the same settings even if they change meanwhile.
type mapped struct {
	mapper  *idmap.Mapper
	account string // empty when accounts share their IDs
	used    time.Time
}

// configure applies the settings. A key error does not fail the registration:
// that would leave requests running with unmapped IDs. They are refused instead.
func (m *mapping) configure(cfg config.Config, dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.on, m.perAccount, m.dir = cfg.IDMapping, cfg.IDMappingPerAccount, dir
	m.open()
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
func (m *mapping) begin(requestID, account string, now time.Time) (r mapped, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.open()
	if !m.perAccount {
		account = ""
	}
	if !m.on || m.mapper == nil || requestID == "" || m.perAccount && account == "" {
		return mapped{}, false
	}
	if m.requests == nil {
		m.requests = map[string]mapped{}
	}
	r = mapped{m.mapper, account, now}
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
	r, ok := p.mapping.begin(req.RequestID, strings.TrimSpace(account), p.now())
	if !ok {
		return refuse()
	}
	return pluginapi.RequestInterceptResponse{BodyEdits: r.mapper.Request(req.Body, r.account)}
}

// refuse ends a request whose IDs cannot be mapped. CPA ignores interceptor
// errors and would send the request with the client's IDs.
func refuse() pluginapi.RequestInterceptResponse {
	body, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{
		"type":    "api_error",
		"message": "quota-router could not map the IDs of this request. See the quota-router dashboard, or set id_mapping to false.",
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
	if r, ok := p.mapping.of(req.RequestID, p.now()); ok && req.SourceFormat == claudeFormat {
		return pluginapi.ResponseInterceptResponse{Body: r.mapper.Response(req.Body, r.account)}, nil
	}
	return pluginapi.ResponseInterceptResponse{}, nil
}

func (p *Runtime) mapChunk(in Request) (pluginapi.StreamChunkInterceptResponse, error) {
	var req pluginapi.StreamChunkInterceptRequest
	if err := in.Borrow(&req); err != nil {
		return pluginapi.StreamChunkInterceptResponse{}, err
	}
	if r, ok := p.mapping.of(req.RequestID, p.now()); ok && req.SourceFormat == claudeFormat {
		return pluginapi.StreamChunkInterceptResponse{Body: r.mapper.Event(req.Body, r.account)}, nil
	}
	return pluginapi.StreamChunkInterceptResponse{}, nil
}
