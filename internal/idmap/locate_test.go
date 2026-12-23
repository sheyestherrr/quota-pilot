package idmap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	tool1, tool2 = "toolu_01D7FLrfh4GYq7yT1ULFeyMV", "toolu_01PjgRJLbXrXEMZwDNYLnBqk"
	server1      = "srvtoolu_014hJH82Qum7Td6UV8gDXThB"
	mcp1         = "mcptoolu_014Q35RayjACSWkSj4X2yov1"
	msg1, msg2   = "msg_01XFDUDYJgAACzvnptvVoYEL", "msg_013Zva2CMHLNnXjNJJKqJ2EF"
	container1   = "container_011CpZohnwH4vuy7gazohgSP"
	request1     = "req_011CSHoEeqs5C35K2UUqR7Fy"
	session1     = "3f2a9c1e-7b4d-4e21-9a6f-0c5d8e7b1a23"
	device1      = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func apply(body []byte, edits []pluginapi.RequestBodyEdit) string {
	if out := splice(body, edits); out != nil {
		return string(out)
	}
	return string(body)
}

// expect fills a template with mapped IDs; the rest of the document must stay byte-identical.
func expect(m *Mapper, template string, id func(Kind, string, string) string) string {
	return strings.NewReplacer(
		"<T1>", id(Tool, "A", tool1), "<T2>", id(Tool, "A", tool2), "<S1>", id(Tool, "A", server1), "<P1>", id(Tool, "A", mcp1),
		"<M1>", id(Message, "A", msg1), "<M2>", id(Message, "A", msg2), "<C1>", id(Container, "A", container1),
		"<R1>", id(Request, "A", request1), "<U1>", id(Client, "A", session1), "<D1>", id(Client, "A", device1),
	).Replace(template)
}

func plain(template string) string {
	return expect(nil, template, func(_ Kind, _, id string) string { return id })
}

// IDs in text, tool input, and tool definitions are written literally:
// they must not change. White space and escapes are irregular on purpose.
const requestTemplate = `{ "model":"claude-opus-5-6","id":"` + tool1 + `", "metadata":{"user_id":"{\"device_id\":\"<D1>\",\"account_uuid\":\"\",\"session_id\":\"<U1>\",\"kind\":\"` + session1 + `\"}"},
 "system":[{"type":"text","text":"` + tool1 + `","cache_control":{"type":"ephemeral"}}],
 "tools":[{"name":"x","input_schema":{"type":"tool_use","id":"` + tool1 + `"}}],
 "thread" : {"type":"continue","previous_message_id":"<M1>"},"diagnostics":{"previous_message_id": "<M2>"},"previous_message_id":"<M1>",
 "container":{"id":"<C1>","skills":[{"skill_id":"` + container1 + `"}]},
 "messages":[
  {"role":"user","content":"` + tool1 + `"},
  {"role":"assistant","content":[
    {"type":"thinking","thinking":"","signature":"` + tool1 + `"},
    {"type":"text","text":"a \\\" } ] , ` + tool1 + `","id":"` + tool1 + `"},
    {"type":"tool_use","id":"<T1>","name":"Read","input":{"id":"` + tool1 + `","tool_use_id":"` + tool1 + `","type":"tool_use"}},
    {"id" :	"<S1>","input":{},"caller":{"type":"direct"},"name":"code_execution","type":"server_tool_use"},
    {"caller":{"tool_id":"<S1>","type":"code_execution_20250825"},"id":"<T2>","type":"tool_use","name":"q","input":{}},
    {"type":"code_execution_tool_result","tool_use_id":"<S1>","content":{"type":"code_execution_result","content":[{"file_id":"` + tool1 + `"}]}},
    {"type":"mcp_tool_use","id":"<P1>","name":"m","server_name":"s","input":{}},{"type":"mcp_tool_result","tool_use_id":"<P1>","content":[]},
    {"type":"incomplete_tool_use","tool_use_id":"<T2>"}
  ]},
  {"content":[{"type":"tool_result","tool_use_id":"<T1>","content":[{"type":"text","text":"` + tool1 + `"},{"type":"tool_reference","tool_name":"` + tool1 + `"}],"is_error":false},
    {"type":"image","source":{"type":"file","file_id":"` + tool1 + `"}}],"role":"user"},
  {"role":"system","content":null}, 7, {"role":"user"}
 ],"stream":true,"max_tokens":1.5e3 }`

// Claude Code names the tool call in the text of its task notifications.
func TestRequestMapsNotificationsInText(t *testing.T) {
	m := testMapper(t)
	note := func(id string) string { return `<task-notification>\n<tool-use-id>` + id + `</tool-use-id>\n` }
	template := `{"messages":[
  {"role":"assistant","content":[{"type":"tool_use","id":"<T1>","name":"Bash","input":{"text":"` + note(tool1) + `"}},
    {"type":"text","text":"` + note(tool1) + `"}]},
  {"role":"user","content":[{"type":"tool_result","tool_use_id":"<T1>","content":"` + note(tool1) + `"},
    {"type":"tool_result","tool_use_id":"<T1>","content":[{"type":"text","text":"` + note(tool1) + `"}]},
    {"text":"\"é ` + note("<T1>") + ` and ` + note("<T2>") + `","type":"text"},
    {"type":"other","text":"` + note(tool1) + `"},{"type":"text","text":null}]},
  {"content":"` + note("<T2>") + `","role":"system"},
  {"content":"` + note(tool2) + `","role":"assistant"},
  {"role":"user","content":"` + tool1 + ` <tool-use-id>` + tool1 + ` </tool-use-id> <tool-use-id></tool-use-id> <tool-use-id>` + tool1 + `</other> <tool-use-id>` + tool1 + `"},
  {"role":"user","content":[{"type":"tool_result","tool_use_id":"<T2>","content":"x"}]}
 ],"system":[{"type":"text","text":"` + note(tool1) + `"}]}`
	body := []byte(plain(template))
	if !json.Valid(body) {
		t.Fatal("the test request is not valid JSON")
	}
	if got, want := apply(body, m.Request(body, "A", nil)), expect(m, template, m.ToUpstream); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if out := m.Response([]byte(`{"type":"message","content":[{"type":"text","text":"`+note(tool1)+`"}]}`), "A", nil); out != nil {
		t.Errorf("text of a response changed: %s", out)
	}
}

func TestRequestChangesOnlyIDs(t *testing.T) {
	m := testMapper(t)
	body := []byte(plain(requestTemplate))
	if !json.Valid(body) {
		t.Fatal("the test request is not valid JSON")
	}
	want := expect(m, requestTemplate, m.ToUpstream)
	if got := apply(body, m.Request(body, "A", nil)); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if strings.Count(want, m.ToUpstream(Tool, "A", tool1)) != 2 {
		t.Fatal("the call and its result must share one ID")
	}
	for _, body := range []string{
		`{"container":"` + container1 + `"}`, `{"container":null,"thread":{"type":"create"},"diagnostics":{"previous_message_id":null},"messages":[]}`,
	} {
		want := strings.ReplaceAll(body, container1, m.ToUpstream(Container, "A", container1))
		if got := apply([]byte(body), m.Request([]byte(body), "A", nil)); got != want {
			t.Errorf("got %s", got)
		}
	}
	escaped := []byte(`{"messages":[{"content":[{"\u0074ype":"tool_\u0075se","id":"toolu\u005f01D7FLrfh4GYq7yT1ULFeyMV"}]}]}`)
	if got := apply(escaped, m.Request(escaped, "A", nil)); !strings.Contains(got, `"id":"`+m.ToUpstream(Tool, "A", tool1)+`"`) {
		t.Errorf("escaped ID: %s", got)
	}
}

const responseTemplate = `{"id":"<M1>","type":"message","role":"assistant","container":{"id":"<C1>","expires_at":"2026-12-24T00:00:00Z"},"content":[
{"type":"text","text":"` + tool1 + `"},{"type":"server_tool_use","id":"<S1>","name":"code_execution","input":{"id":"` + tool1 + `"}},
{"type":"tool_use","id":"<T1>","name":"Read","caller":{"type":"code_execution_20250825","tool_id":"<S1>"},"input":{}}],"stop_reason":"tool_use","usage":{"input_tokens":1}}`

func TestResponseChangesOnlyIDs(t *testing.T) {
	m := testMapper(t)
	if got, want := string(m.Response([]byte(plain(responseTemplate)), "A", nil)), expect(m, responseTemplate, m.ToClient); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	for _, body := range []string{`{"input_tokens":12}`, `{"id":"` + msg1 + `","type":"error"}`, `{"type":"message","content":[]}`, `{"type":"message","request_id":"` + request1 + `"}`, `[]`, `null`, ``} {
		if got := m.Response([]byte(body), "A", nil); got != nil {
			t.Errorf("%s became %s", body, got)
		}
	}
}

func TestErrorResponse(t *testing.T) {
	m := testMapper(t)
	const body = `{"type":"error","error":{"type":"overloaded_error","message":"` + request1 + `"},"request_id":"<R1>"}`
	if got, want := string(m.Response([]byte(plain(body)), "A", nil)), expect(m, body, m.ToClient); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// user_id is a JSON object, the joined form of older Claude Code versions, or any opaque ID.
func TestRequestMapsUserID(t *testing.T) {
	m := testMapper(t)
	up := func(id string) string { return m.ToUpstream(Client, "A", id) }
	parent := "9d1f7c52-0b3e-4c88-8f10-2a6b4e9d7c31"
	for in, want := range map[string]string{
		`{"device_id":"` + device1 + `","account_uuid":"` + parent + `","session_id":"` + session1 + `","parent_session_id":"` + parent + `","cc_entrypoint":"cli"}`://
		`{"device_id":"` + up(device1) + `","account_uuid":"` + up(parent) + `","session_id":"` + up(session1) + `","parent_session_id":"` + up(parent) + `","cc_entrypoint":"cli"}`,
		`{"sessionId":"` + session1 + `","n":1,"note":"<a & \"b\">"}`:     `{"sessionId":"` + up(session1) + `","n":1,"note":"<a & \"b\">"}`,
		"user_" + device1 + "_account_" + parent + "_session_" + session1: "user_" + up(device1) + "_account_" + up(parent) + "_session_" + up(session1),
		"user_" + device1 + "_account__session_" + session1:               "user_" + up(device1) + "_account__session_" + up(session1),
		session1: up(session1),
		"":       "", "someone@example.invalid": "someone@example.invalid", `{"session_id":`: `{"session_id":`,
	} {
		quote := func(s string) string {
			return `{"metadata":{"user_id":"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"}}`
		}
		if got := apply([]byte(quote(in)), m.Request([]byte(quote(in)), "A", nil)); got != quote(want) {
			t.Errorf("%s\ngot  %s\nwant %s", in, got, quote(want))
		}
	}
}

func TestRequestMapsBillingTags(t *testing.T) {
	m := testMapper(t)
	const line = "x-anthropic-billing-header: cc_version=2.1.351.a1b; cc_entrypoint=cli; cch=0a1b2; cc_prompt_id=<U1>; cc_prev_req=<R1>;"
	for _, body := range []string{
		`{"system":[{"type":"text","text":"` + line + `"},{"type":"text","text":"cc_prompt_id=` + session1 + `;"}]}`,
		`{"system":[{"cache_control":null,"text":"` + strings.TrimSuffix(line, ";") + `"}]}`,
		`{"system":"` + line + `\nYou are cc_prompt_id=` + session1 + `;"}`,
		`{"system":[{"type":"text","text":"You are x-anthropic-billing-header: cc_prompt_id=` + session1 + `"}]}`,
		`{"system":"x-anthropic-billing-header:"}`, `{"system":[null,"x"]}`, `{"system":null}`, `{"system":[{"text":7}]}`,
	} {
		in := []byte(plain(body))
		if got, want := apply(in, m.Request(in, "A", nil)), expect(m, body, m.ToUpstream); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestEventsChangeOnlyIDs(t *testing.T) {
	m := testMapper(t)
	for _, event := range []string{
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"" + tool1 + "\"},\"request_id\":\"<R1>\"}\n\n",
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"<M1>\",\"type\":\"message\",\"content\":[],\"container\":null}}\n\n",
		"event: message_start\r\ndata:{\"message\":{\"container\":{\"id\":\"<C1>\"},\"type\":\"message\",\"id\":\"<M1>\"},\"type\":\"message_start\"}\r\n\r\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"<T1>\",\"name\":\"Read\",\"caller\":{\"type\":\"x\",\"tool_id\":\"<S1>\"},\"input\":{}}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"web_search_tool_result\",\"tool_use_id\":\"<S1>\",\"content\":[]}}\n\n",
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\",\"container\":{\"id\":\"<C1>\",\"expires_at\":\"x\"}},\"usage\":{}}\n\n",
		// Two events in one chunk.
		"data: {\"type\":\"message_start\",\"message\":{\"id\":\"<M1>\",\"type\":\"message\"}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"tool_use\",\"id\":\"<T1>\"}}\n\n",
	} {
		if got, want := string(m.Event([]byte(plain(event)), "A", nil)), expect(m, event, m.ToClient); got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}
	for _, event := range []string{
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"\\\"message_start\\\" " + tool1 + "\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"" + request1 + "\"}}\n\n",
		"event: ping\ndata: {\"type\": \"ping\"}\n\n", "\n", "",
	} {
		if got := m.Event([]byte(event), "A", nil); got != nil {
			t.Errorf("%q became %q", event, got)
		}
	}
}

// reference maps a decoded request the obvious way.
func reference(m *Mapper, doc any) {
	str := func(o any, key string, k Kind) {
		if o, ok := o.(map[string]any); ok {
			if s, ok := o[key].(string); ok {
				o[key] = m.ToUpstream(k, "A", s)
			}
		}
	}
	root, _ := doc.(map[string]any)
	str(root["thread"], "previous_message_id", Message)
	str(root["diagnostics"], "previous_message_id", Message)
	str(root, "previous_message_id", Message)
	str(root["container"], "id", Container)
	str(root, "container", Container)
	messages, _ := root["messages"].([]any)
	for _, msg := range messages {
		msg, _ := msg.(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, b := range blocks {
			b, _ := b.(map[string]any)
			if kind, _ := b["type"].(string); strings.HasSuffix(kind, "tool_use") {
				str(b, "id", Tool)
			}
			str(b, "tool_use_id", Tool)
			str(b["caller"], "tool_id", Tool)
		}
	}
}

func randomJSON(r *rand.Rand, depth int) any {
	words := []any{"type", "tool_use", "server_tool_use", "tool_result", tool1, tool2, msg1, container1, "id", "a\"b\\", "\\", "é\n{[,", "", 1.5, -3, true, nil}
	keys := []string{"messages", "content", "type", "id", "tool_use_id", "caller", "tool_id", "thread", "container", "previous_message_id", "input", "k\"\\"}
	switch n := r.IntN(6); {
	case depth > 6 || n < 2:
		return words[r.IntN(len(words))]
	case n < 4:
		out := make([]any, r.IntN(4))
		for i := range out {
			out[i] = randomJSON(r, depth+1)
		}
		return out
	default:
		out := map[string]any{}
		for range r.IntN(6) {
			k := keys[r.IntN(len(keys))]
			switch { // steer towards the real structure
			case k == "messages" || k == "content":
				list := []any{}
				for range r.IntN(4) {
					list = append(list, randomJSON(r, depth+1))
				}
				out[k] = list
			case k == "type" && r.IntN(2) == 0:
				out[k] = "tool_use"
			case strings.HasSuffix(k, "id") && r.IntN(3) > 0:
				out[k] = tool1
			default:
				out[k] = randomJSON(r, depth+1)
			}
		}
		return out
	}
}

func TestRequestAgreesWithADecodedReference(t *testing.T) {
	m := testMapper(t)
	r := rand.New(rand.NewPCG(5, 6))
	changed := 0
	for range 6000 {
		msgs := []any{}
		for range r.IntN(4) {
			msgs = append(msgs, map[string]any{"content": []any{randomJSON(r, 2), randomJSON(r, 2), randomJSON(r, 2)}})
		}
		doc := map[string]any{"messages": msgs, "thread": randomJSON(r, 4), "container": randomJSON(r, 4), "x": randomJSON(r, 1)}
		raw, _ := json.Marshal(doc)
		if r.IntN(2) == 0 {
			var b bytes.Buffer
			_ = json.Indent(&b, raw, " ", "\t")
			raw = b.Bytes()
		}
		var want, got any
		_ = json.Unmarshal(raw, &want)
		reference(m, want)
		edits := m.Request(raw, "A", nil)
		if len(edits) > 0 {
			changed++
		}
		if err := json.Unmarshal([]byte(apply(raw, edits)), &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%v\nin   %s\ngot  %v\nwant %v", err, raw, got, want)
		}
	}
	if changed < 1500 { // otherwise the test proves little
		t.Fatalf("only %d documents contained IDs", changed)
	}
}

func FuzzMalformedInput(f *testing.F) {
	m := testMapper(f)
	for _, s := range []string{plain(requestTemplate), plain(responseTemplate), `{"messages":[{"content":[{"id":"`, `{"a":"\`, `{"a":1]`, `}`, `{,}`, `{"container":"\u12"}`, "data: {\"type\":\"message_start\""} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		at := 0
		for _, e := range m.Request(b, "A", nil) {
			if e.Start < at || e.End < e.Start || e.End > len(b) {
				t.Fatalf("edit %+v after %d in %d bytes", e, at, len(b))
			}
			at = e.End
		}
		m.Response(b, "A", nil)
		m.Event(b, "A", nil)
	})
}

func TestTruncatedInputIsLeftAlone(t *testing.T) {
	m := testMapper(t)
	body := []byte(plain(requestTemplate))
	for i := range len(body) - 1 {
		if edits := m.Request(body[:i], "A", nil); edits != nil {
			t.Fatalf("%d bytes gave %d edits", i, len(edits))
		}
	}
}

// bigRequest is a conversation of about size bytes with calls tool calls.
func bigRequest(size, calls int) []byte {
	r := rand.New(rand.NewPCG(9, 9))
	filler := strings.Repeat("some \\\"quoted\\\" output with { braces } and [ brackets ],\\n", size/calls/58)
	var b bytes.Buffer
	b.WriteString(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}`)
	for range calls {
		id := "toolu_01" + randomBody(r, base58[:30], 22)
		fmt.Fprintf(&b, `,{"role":"assistant","content":[{"type":"tool_use","id":"%s","name":"Read","input":{"p":1}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"%s","content":"%s"}]}`, id, id, filler)
	}
	b.WriteString(`]}`)
	return b.Bytes()
}

func TestLargeRequestIsFast(t *testing.T) {
	body := bigRequest(20<<20, 1000)
	if !json.Valid(body) || len(body) < 19<<20 {
		t.Fatalf("test request: %d bytes", len(body))
	}
	m := testMapper(t)
	start := time.Now()
	edits := m.Request(body, "A", nil)
	first := time.Since(start)
	start = time.Now()
	m.Request(body, "A", nil)
	t.Logf("%d MB, %d edits: %v, then %v", len(body)>>20, len(edits), first, time.Since(start))
	if len(edits) != 2000 || first > 5*time.Second {
		t.Fatalf("%d edits in %v", len(edits), first)
	}
}

func BenchmarkRequest(b *testing.B) {
	for _, c := range []struct{ size, calls int }{{100 << 10, 30}, {2 << 20, 300}, {20 << 20, 1000}} {
		body := bigRequest(c.size, c.calls)
		m := testMapper(b)
		b.Run(fmt.Sprintf("%dKB/%d", len(body)>>10, c.calls), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				m.Request(body, "A", nil)
			}
		})
	}
}
