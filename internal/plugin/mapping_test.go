package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kpatdev/quota-router/internal/idmap"
	"github.com/kpatdev/quota-router/internal/session"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	upstreamTool = "toolu_01D7FLrfh4GYq7yT1ULFeyMV"
	clientTool   = "toolu_01PjgRJLbXrXEMZwDNYLnBqk"
)

func toolRequest(id string) string {
	return `{"model":"m","messages":[{"role":"assistant","content":[{"type":"tool_use","id":"` + id + `","name":"Read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + id + `","content":"` + id + `"}]}]}`
}

// attempt sends one upstream attempt through the interceptor and returns what the upstream gets.
func (g *rig) attempt(request, account, from, to, body string) (sent string, refused bool) {
	g.t.Helper()
	req := pluginapi.RequestInterceptRequest{RequestID: request, SourceFormat: from, ToFormat: to, Body: []byte(body), Metadata: map[string]any{}}
	if account != "" {
		req.Metadata["selected_auth_id"] = account
	}
	var resp pluginapi.RequestInterceptResponse
	_ = json.Unmarshal(g.call(pluginabi.MethodRequestInterceptAfter, req), &resp)
	if resp.Terminate {
		if resp.StatusCode != http.StatusInternalServerError || !json.Valid(resp.ResponseBody) || strings.Contains(string(resp.ResponseBody), g.dir) {
			g.t.Fatalf("refusal: %d %s", resp.StatusCode, resp.ResponseBody)
		}
		return "", true
	}
	if resp.Body != nil || resp.Headers != nil || resp.ClearHeaders != nil {
		g.t.Fatalf("the interceptor changed more than byte ranges: %+v", resp)
	}
	return edited(body, resp), false
}

func edited(body string, resp pluginapi.RequestInterceptResponse) string {
	out := body
	for i := len(resp.BodyEdits) - 1; i >= 0; i-- {
		e := resp.BodyEdits[i]
		out = out[:e.Start] + e.Replacement + out[e.End:]
	}
	return out
}

func (g *rig) response(request, body string) string {
	g.t.Helper()
	var resp pluginapi.ResponseInterceptResponse
	_ = json.Unmarshal(g.call(pluginabi.MethodResponseInterceptAfter, pluginapi.ResponseInterceptRequest{RequestID: request, SourceFormat: "claude", Body: []byte(body)}), &resp)
	if resp.Headers != nil || resp.ClearHeaders != nil {
		g.t.Fatalf("the interceptor changed headers: %+v", resp)
	}
	if resp.Body == nil {
		return body
	}
	return string(resp.Body)
}

func (g *rig) chunk(request, body string) string {
	g.t.Helper()
	var resp pluginapi.StreamChunkInterceptResponse
	_ = json.Unmarshal(g.call(pluginabi.MethodResponseInterceptStreamChunk, pluginapi.StreamChunkInterceptRequest{RequestID: request, SourceFormat: "claude", Body: []byte(body)}), &resp)
	if resp.Headers != nil || resp.ClearHeaders != nil || resp.DropChunk {
		g.t.Fatalf("the interceptor changed more than the body: %+v", resp)
	}
	if resp.Body == nil {
		return body
	}
	return string(resp.Body)
}

func toolEvent(id string) string {
	return "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"" + id + "\",\"name\":\"Read\",\"input\":{}}}\n\n"
}

func eventTool(t *testing.T, event string) string {
	t.Helper()
	i := strings.Index(event, "toolu_")
	if i < 0 {
		t.Fatalf("no tool ID in %q", event)
	}
	return event[i : i+len(upstreamTool)]
}

func (g *rig) reconfigure(yaml string) {
	g.t.Helper()
	g.call(pluginabi.MethodPluginReconfigure, map[string]any{"config_yaml": []byte(yaml + "\nstate_dir: " + g.dir + "\n")})
}

func TestMappingRestoresIDsAcrossTurns(t *testing.T) {
	g := newRig(t, t.TempDir())
	g.register("id_mapping: true")

	sent, _ := g.attempt("r1", "A", "claude", "claude", toolRequest(clientTool))
	if strings.Count(sent, clientTool) != 1 { // only the text of the tool result
		t.Fatalf("sent %s", sent)
	}
	seen := eventTool(t, g.chunk("r1", toolEvent(upstreamTool)))
	if seen == upstreamTool {
		t.Fatal("the client got the upstream's ID")
	}
	body := `{"type":"message","id":"msg_01XFDUDYJgAACzvnptvVoYEL","content":[{"type":"tool_use","id":"` + upstreamTool + `"}]}`
	if got := g.response("r1", body); eventTool(t, got) != seen || strings.Contains(got, "msg_01XFDUDYJgAACzvnptvVoYEL") {
		t.Fatalf("response %s", got)
	}

	// Next turn, with a restart in between: the upstream gets its own ID back.
	g.p.Shutdown()
	g2 := newRig(t, g.dir)
	g2.register("id_mapping: true")
	sent, _ = g2.attempt("r2", "A", "claude", "claude", toolRequest(seen))
	if eventTool(t, sent) != upstreamTool || strings.Count(sent, upstreamTool) != 2 {
		t.Fatalf("restored request %s", sent)
	}

	// The same request retried on another account, then back on the first one.
	other, _ := g2.attempt("r2", "B", "claude", "claude", toolRequest(seen))
	if id := eventTool(t, other); id == upstreamTool || id == seen {
		t.Fatalf("account B got %s", id)
	}
	if got := eventTool(t, g2.chunk("r2", toolEvent(eventTool(t, other)))); got != seen {
		t.Fatalf("the response was not mapped for account B: %s", got)
	}
	if again, _ := g2.attempt("r2", "A", "claude", "claude", toolRequest(seen)); again != sent {
		t.Fatalf("retry differs: %s", again)
	}

	g2.reconfigure("id_mapping: true\nid_mapping_per_account: false")
	a, _ := g2.attempt("r3", "A", "claude", "claude", toolRequest(seen))
	b, _ := g2.attempt("r3", "", "claude", "claude", toolRequest(seen))
	if a != b || eventTool(t, a) == seen {
		t.Fatalf("shared IDs differ:\n%s\n%s", a, b)
	}
}

const clientSession = "3f2a9c1e-7b4d-4e21-9a6f-0c5d8e7b1a23"

func (g *rig) identity(request, account string) (http.Header, string) {
	g.t.Helper()
	const body = `{"metadata":{"user_id":"{\"device_id\":\"\",\"session_id\":\"` + clientSession + `\"}"}}`
	req := pluginapi.RequestInterceptRequest{RequestID: request, SourceFormat: "claude", ToFormat: "claude", Body: []byte(body), Metadata: map[string]any{"selected_auth_id": account},
		Headers: http.Header{
			"X-Claude-Code-Session-Id": {clientSession}, "X-Claude-Code-Agent-Id": {"a1b2c3d4e5f607182"}, "X-Claude-Code-Parent-Agent-Id": {"main"},
			"X-Claude-Code-Prompt-Id": {"9d1f7c52-0b3e-4c88-8f10-2a6b4e9d7c31"}, "X-Claude-Remote-Session-Id": {"cse_01PjgRJLbXrXEMZwDNYLnBqk"},
			"X-Client-Request-Id": {"5b0a7e34-6c1d-4f92-b3a8-7d9e1c2f4a65"}, "X-Claude-Code-Request-Class": {"main"}, "User-Agent": {"claude-cli/2.1.351"}, "Request-Id": {clientSession},
		}}
	var resp pluginapi.RequestInterceptResponse
	_ = json.Unmarshal(g.call(pluginabi.MethodRequestInterceptAfter, req), &resp)
	if resp.Terminate || resp.ClearHeaders != nil {
		g.t.Fatalf("%+v", resp)
	}
	return resp.Headers, edited(body, resp)
}

func TestMappingHidesTheClientsIdentity(t *testing.T) {
	g := newRig(t, t.TempDir())
	g.register("id_mapping: true")
	a, body := g.identity("r", "A")
	if names := slices.Sorted(maps.Keys(a)); !slices.Equal(names, []string{"X-Claude-Code-Agent-Id", "X-Claude-Code-Prompt-Id", "X-Claude-Code-Session-Id", "X-Claude-Remote-Session-Id", "X-Client-Request-Id"}) {
		t.Fatalf("changed %v", names)
	}
	// CPA checks that the header and the metadata name the same session.
	session := a.Get("X-Claude-Code-Session-Id")
	if session == clientSession || !strings.Contains(body, `\"session_id\":\"`+session+`\"`) || strings.Contains(body, clientSession) {
		t.Fatalf("header %s, body %s", session, body)
	}
	if again, _ := g.identity("r2", "A"); !reflect.DeepEqual(again, a) {
		t.Fatalf("the next turn differs: %v", again)
	}
	if b, _ := g.identity("r", "B"); b.Get("X-Claude-Code-Session-Id") == session || b.Get("X-Claude-Code-Agent-Id") == a.Get("X-Claude-Code-Agent-Id") {
		t.Fatal("accounts see the same session")
	}
	g.reconfigure("id_mapping: true\nid_mapping_per_account: false")
	x, _ := g.identity("r", "A")
	if y, _ := g.identity("r", "B"); !reflect.DeepEqual(x, y) {
		t.Fatal("shared IDs differ")
	}
}

// CPA's usage records name the session as the upstream got it.
func TestMappingKeepsSessionsBound(t *testing.T) {
	for _, perAccount := range []bool{true, false} {
		g := newRig(t, t.TempDir())
		g.register(fmt.Sprintf("mode: active\nid_mapping: true\nid_mapping_per_account: %t", perAccount))
		g.refreshQuota()
		sent, _ := g.identity("r", "A")
		id := "claude:" + sent.Get("X-Claude-Code-Session-Id")
		agent := id + ":agent:" + sent.Get("X-Claude-Code-Agent-Id")
		if got := g.p.mapping.clientSession(agent); got != "claude:"+clientSession+":agent:a1b2c3d4e5f607182" {
			t.Fatalf("subagent %s", got)
		}
		if got := g.p.mapping.clientSession(id); got != "claude:"+clientSession {
			t.Fatalf("parent %s", got)
		}
		if got := g.p.mapping.clientSession("codex:other"); got != "codex:other" {
			t.Fatalf("other session %s", got)
		}
		g.advance(sessionIdle + time.Second)
		g.p.mapping.prune(g.clock())
		if len(g.p.mapping.sessions) != 0 {
			t.Fatalf("still tracked: %v", g.p.mapping.sessions)
		}
	}
}

func TestMappingRemovesIdentifyingResponseHeaders(t *testing.T) {
	g := newRig(t, t.TempDir())
	g.register("id_mapping: true")
	h := http.Header{"Request-Id": {"req_1"}, "Anthropic-Organization-Id": {"o"}, "Cf-Ray": {"c"}, "Retry-After": {"1"}, "Anthropic-Ratelimit-Unified-Status": {"allowed"}}
	want := []string{"Request-Id", "Cf-Ray", "Anthropic-Organization-Id"}
	for _, mapped := range []bool{true, false} {
		if mapped {
			g.attempt("r", "A", "claude", "claude", toolRequest(clientTool))
		} else {
			want = nil
			g.attempt("r", "A", "codex", "codex", "{}")
		}
		var resp pluginapi.ResponseInterceptResponse
		_ = json.Unmarshal(g.call(pluginabi.MethodResponseInterceptAfter, pluginapi.ResponseInterceptRequest{RequestID: "r", SourceFormat: "claude", ResponseHeaders: h, Body: []byte("{}")}), &resp)
		var stream pluginapi.StreamChunkInterceptResponse
		_ = json.Unmarshal(g.call(pluginabi.MethodResponseInterceptStreamChunk, pluginapi.StreamChunkInterceptRequest{RequestID: "r", SourceFormat: "claude", ResponseHeaders: h, ChunkIndex: pluginapi.StreamChunkHeaderInitIndex}), &stream)
		if !slices.Equal(resp.ClearHeaders, want) || !slices.Equal(stream.ClearHeaders, want) || resp.Headers != nil || stream.Headers != nil {
			t.Errorf("mapped %t: %+v %+v", mapped, resp, stream)
		}
	}
}

func TestMappingLeavesOtherTrafficAlone(t *testing.T) {
	g := newRig(t, t.TempDir())
	g.register("id_mapping: true")
	for _, f := range [][2]string{{"claude", "codex"}, {"openai", "claude"}, {"codex", "codex"}} {
		if _, refused := g.attempt("x", "A", "claude", "claude", toolRequest(clientTool)); refused {
			t.Fatal("refused")
		}
		// A retry in another format must also stop mapping the response.
		if sent, refused := g.attempt("x", "A", f[0], f[1], toolRequest(clientTool)); refused || sent != toolRequest(clientTool) {
			t.Errorf("%v: %s", f, sent)
		}
		if got := g.chunk("x", toolEvent(upstreamTool)); got != toolEvent(upstreamTool) {
			t.Errorf("%v: response %s", f, got)
		}
	}
	if out := g.call(pluginabi.MethodRequestInterceptBefore, pluginapi.RequestInterceptRequest{}); string(out) != "null" {
		t.Errorf("before-auth phase answered %s", out)
	}
}

func TestMappingSettingsChangeDuringARequest(t *testing.T) {
	g := newRig(t, t.TempDir())
	g.register("")
	if got := g.chunk("before", toolEvent(upstreamTool)); got != toolEvent(upstreamTool) {
		t.Fatal("mapped a request that started before the mapping was on")
	}
	g.reconfigure("id_mapping: true")
	g.attempt("r", "A", "claude", "claude", toolRequest(clientTool))
	want := g.chunk("r", toolEvent(upstreamTool))
	for _, yaml := range []string{"id_mapping: true\nid_mapping_per_account: false", "id_mapping: false", "id_mapping: true"} {
		g.reconfigure(yaml)
		if got := g.chunk("r", toolEvent(upstreamTool)); got != want {
			t.Errorf("%q changed a running response", yaml)
		}
	}

	g.call(pluginabi.MethodRequestComplete, pluginapi.RequestCompletion{RequestID: "r"})
	if len(g.p.mapping.requests) != 0 {
		t.Fatalf("still tracked: %v", g.p.mapping.requests)
	}
	g.attempt("lost", "A", "claude", "claude", toolRequest(clientTool))
	g.advance(mappedIdle / 2)
	g.attempt("active", "A", "claude", "claude", toolRequest(clientTool))
	g.advance(mappedIdle/2 + time.Second)
	g.p.mapping.prune(g.clock())
	if _, ok := g.p.mapping.requests["active"]; !ok || len(g.p.mapping.requests) != 1 {
		t.Fatalf("pruned to %v", g.p.mapping.requests)
	}
}

func TestInterceptorsAreDeclaredOnlyWhenMapping(t *testing.T) {
	g := newRig(t, t.TempDir())
	g.register("")
	for _, on := range []bool{false, true, false} {
		raw := g.call(pluginabi.MethodPluginReconfigure, map[string]any{"config_yaml": fmt.Appendf(nil, "id_mapping: %t\nstate_dir: %s", on, g.dir)})
		var reg struct {
			Capabilities map[string]bool `json:"capabilities"`
		}
		_ = json.Unmarshal(raw, &reg)
		for _, c := range []string{"request_interceptor", "response_interceptor", "response_stream_interceptor", "request_lifecycle_plugin"} {
			if reg.Capabilities[c] != on {
				t.Errorf("id_mapping %t: %s = %t", on, c, reg.Capabilities[c])
			}
		}
		if !reg.Capabilities["scheduler"] {
			t.Error("scheduler missing")
		}
	}
	if _, err := os.Stat(filepath.Join(g.dir, idmap.KeyFile)); err != nil {
		t.Errorf("no key after the mapping was on: %v", err)
	}
}

type brokenRequest struct{ panics bool }

func (r brokenRequest) Decode(any) error { return errors.New("broken") }
func (r brokenRequest) Borrow(any) error {
	if r.panics {
		panic("broken")
	}
	return errors.New("broken")
}

// CPA sends a request unchanged when an interceptor fails, so every failure must refuse it.
func TestMappingRefusesWhatItCannotMap(t *testing.T) {
	g := newRig(t, t.TempDir())
	key := filepath.Join(g.dir, idmap.KeyFile)
	if err := os.WriteFile(key, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	g.register("id_mapping: true")
	if _, refused := g.attempt("r", "A", "claude", "claude", toolRequest(clientTool)); !refused {
		t.Fatal("sent a request without a key")
	}
	if _, refused := g.attempt("r", "A", "codex", "codex", `{}`); refused {
		t.Fatal("a missing key stopped Codex")
	}
	if e := g.p.info().IDMappingError; !strings.Contains(e, idmap.KeyFile) {
		t.Fatalf("status shows %q", e)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, refused := g.attempt("r", "A", "claude", "claude", toolRequest(clientTool)); refused || g.p.info().IDMappingError != "" {
		t.Fatalf("still refused after the key was fixed: %q", g.p.info().IDMappingError)
	}

	if _, refused := g.attempt("r", "", "claude", "claude", toolRequest(clientTool)); !refused {
		t.Fatal("sent a request without an account")
	}
	for _, in := range []Request{brokenRequest{}, brokenRequest{panics: true}} {
		out, err := g.p.Handle(pluginabi.MethodRequestInterceptAfter, in)
		if resp, ok := out.(pluginapi.RequestInterceptResponse); err != nil || !ok || !resp.Terminate {
			t.Errorf("%+v: %+v, %v", in, out, err)
		}
	}
}

func TestDashboardShowsTheIDsOfASession(t *testing.T) {
	g := newRig(t, t.TempDir())
	g.host.set("claude", "A", "B")
	g.fetcher.set("A", 20, 10*time.Hour)
	g.fetcher.set("B", 20, 80*time.Hour)
	g.register("mode: active\nid_mapping: true")
	g.refreshQuota()
	const base = "/v0/management/plugins/quota-pilot"
	g.pick("claude", "claude-opus-4-6", http.Header{"X-Claude-Code-Session-Id": {clientSession}}, "A", "B")
	var list struct{ Sessions []struct{ Session string } }
	_, body := g.mgmt("GET", base+"/sessions", nil, "")
	if _ = json.Unmarshal([]byte(body), &list); len(list.Sessions) != 1 {
		t.Fatal(body)
	}
	ids := func() (out struct {
		Enabled  bool
		Accounts []idmap.SessionLog
	}) {
		t.Helper()
		status, body := g.mgmt("GET", base+"/sessions/ids", url.Values{"session": {list.Sessions[0].Session}}, "")
		if status != 200 || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatal(status, body)
		}
		return out
	}
	send := func(account string) string {
		req := pluginapi.RequestInterceptRequest{RequestID: "r", SourceFormat: "claude", ToFormat: "claude", Body: []byte(toolRequest(clientTool)), Metadata: map[string]any{"selected_auth_id": account, "caller_scope": session.CallerScope(clientKey)},
			Headers: http.Header{"X-Claude-Code-Session-Id": {clientSession}, "Anthropic-New-Id": {"new"}, "X-Other-Id": {"not forwarded"}}}
		g.call(pluginabi.MethodRequestInterceptAfter, req)
		g.call(pluginabi.MethodResponseInterceptStreamChunk, pluginapi.StreamChunkInterceptRequest{RequestID: "r", SourceFormat: "claude", ChunkIndex: pluginapi.StreamChunkHeaderInitIndex, ResponseHeaders: http.Header{"Request-Id": {"req_secret"}, "X-New-Id": {"new"}}})
		g.chunk("r", `data: {"type":"message_start","message":{"type":"message","id":"msg_01XFDUDYJgAACzvnptvVoYEL","content":[]}}`)
		var states []string
		for _, id := range ids().Accounts[0].IDs {
			states = append(states, id.State+" "+id.Type)
		}
		slices.Sort(states)
		return strings.Join(states, ", ")
	}
	const want = "mapped message, mapped session, mapped tool, removed request, unknown other, unknown other"
	if got := send("A"); got != want {
		t.Fatalf("got %s", got)
	}
	g.advance(time.Second)
	send("B")
	if got := ids(); !got.Enabled || len(got.Accounts) != 2 || got.Accounts[0].AuthID != "B" {
		t.Fatalf("%+v", got)
	}
	for _, path := range []string{"/export", "/sessions", "/activity", "/overview"} {
		if _, body := g.mgmt("GET", base+path, nil, ""); strings.Contains(body, clientSession) || strings.Contains(body, "req_secret") {
			t.Errorf("%s contains IDs", path)
		}
	}
	if status, _ := g.mgmt("GET", base+"/sessions/ids", nil, ""); status != 400 {
		t.Errorf("without a session: %d", status)
	}
	g.reconfigure("mode: active\nid_mapping: false")
	if got := ids(); got.Enabled || len(got.Accounts) != 0 {
		t.Fatalf("still listed: %+v", got)
	}
}
