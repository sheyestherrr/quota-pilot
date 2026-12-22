package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kpatdev/quota-router/internal/idmap"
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
	out := body
	for i := len(resp.BodyEdits) - 1; i >= 0; i-- {
		e := resp.BodyEdits[i]
		out = out[:e.Start] + e.Replacement + out[e.End:]
	}
	return out, false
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
