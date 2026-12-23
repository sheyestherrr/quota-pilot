package idmap

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var logTime = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// pass sends a message through the mapper and records it.
func pass(l *Log, m *Mapper, session, account, request, response string, headers ...Found) {
	var in, out []Found
	m.Request([]byte(request), account, &in)
	l.Request(session, account, []byte(request), headers, in, logTime)
	m.Response([]byte(response), account, &out)
	l.Response(session, account, []Found{{Field: "Request-Id", From: request1}, {Field: "Cf-Ray", From: "8f1-FRA"}, {Field: "Anthropic-Organization-Id", From: "org"}}, out, logTime)
}

func lines(s SessionLog) (out []string) {
	for _, id := range s.IDs {
		line := fmt.Sprintf("%s %s %s>%s %s", id.State, id.Type, id.Client, id.Upstream, strings.Join(id.Places, "|"))
		if id.Count > 0 {
			line += fmt.Sprintf(" x%d", id.Count)
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return out
}

func TestLogTellsWhatHappenedToEachID(t *testing.T) {
	var l Log
	m := testMapper(t)
	session, tool := m.ToUpstream(Client, "A", session1), m.ToClient(Tool, "A", tool1)
	request := `{"batch_id":"batch-1","metadata":{"user_id":"{\"device_id\":\"` + device1 + `\",\"account_uuid\":\"\",\"session_id\":\"` + session1 + `\"}","tenant_id":"t"},
 "system":"x-anthropic-billing-header: cc_version=2; cc_prompt_id=` + session1 + `;",
 "messages":[{"role":"user","content":"~/.claude/projects/x/` + session1 + `.jsonl"},{"role":"assistant","content":[{"id":"` + tool + `","new_id":"n","type":"tool_use","input":{"p":"` + session1 + `"}}]},
 {"role":"user","content":[{"tool_use_id":"` + tool + `","type":"tool_result","content":"` + device1 + `"},{"type":"image","source":{"type":"file","file_id":"file_1"}},{"type":"x","id":"x1"}]}]}`
	response := `{"type":"message","id":"` + msg1 + `","content":[{"type":"tool_use","id":"` + tool1 + `","input":{"some_id":"no"}}]}`
	pass(&l, m, "s", "A", request, response, Found{Client, "X-Claude-Code-Session-Id", session1, session}, Found{Client, "X-Claude-Code-Parent-Agent-Id", "main", "main"})
	want := []string{
		"kept agent main>main request header X-Claude-Code-Parent-Agent-Id",
		"mapped device " + device1 + ">" + m.ToUpstream(Client, "A", device1) + " request metadata.user_id.device_id",
		"mapped message " + m.ToClient(Message, "A", msg1) + ">" + msg1 + " response id",
		"mapped prompt " + session1 + ">" + session + " request system cc_prompt_id",
		"mapped session " + session1 + ">" + session + " request header X-Claude-Code-Session-Id|request metadata.user_id.session_id",
		"mapped tool " + tool + ">" + tool1 + " request content[].id|request content[].tool_use_id|response content[].id",
		"removed organization >org response header Anthropic-Organization-Id",
		"removed request >8f1-FRA response header Cf-Ray",
		"removed request >" + request1 + " response header Request-Id",
		"text device " + device1 + ">" + device1 + " request text x1",
		"text session " + session1 + ">" + session1 + " request text x2",
		"unknown other batch-1>batch-1 request batch_id",
		"unknown other file_1>file_1 request content[].source.file_id",
		"unknown other n>n request content[].new_id",
		"unknown other t>t request metadata.tenant_id",
		"unknown other x1>x1 request content[].id",
	}
	slices.Sort(want)
	got := l.Session("s")
	if len(got) != 1 || got[0].AuthID != "A" || !got[0].At.Equal(logTime) || !slices.Equal(lines(got[0]), want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(lines(got[0]), "\n"), strings.Join(want, "\n"))
	}

	// What the text contains is known only for the last request.
	pass(&l, m, "s", "A", `{"messages":[]}`, response)
	if got := strings.Join(lines(l.Session("s")[0]), "\n"); strings.Contains(got, InText+" ") || !strings.Contains(got, "mapped session") {
		t.Fatal(got)
	}
	pass(&l, m, "s", "B", request, response)
	if got := l.Session("s"); len(got) != 2 || slices.Equal(lines(got[0]), lines(got[1])) {
		t.Fatalf("accounts are not separate: %v", got)
	}
	if got := l.Session("other"); got == nil || len(got) != 0 {
		t.Fatalf("other session: %v", got)
	}
	l.Prune(logTime.Add(time.Second))
	if got := l.Session("s"); len(got) != 0 {
		t.Fatalf("still there: %v", got)
	}
}

func TestLogIsBounded(t *testing.T) {
	var l Log
	at := logTime
	for i := range logSessions + 5 {
		at = at.Add(time.Second)
		l.Request(fmt.Sprint(i), "A", nil, nil, nil, at)
	}
	if len(l.sessions) != logSessions || len(l.Session("4")) != 0 || len(l.Session("5")) != 1 {
		t.Fatalf("%d sessions", len(l.sessions))
	}
	var found []Found
	for i := range 3 * logIDs {
		found = append(found, Found{Tool, "f", fmt.Sprint("t", i), fmt.Sprint("u", i)})
	}
	l.Request("s", "A", nil, []Found{{Client, "session", "a", "b"}}, found, at)
	ids := l.Session("s")[0].IDs
	if len(ids) != logIDs+1 || ids[0].Client != fmt.Sprint("t", 3*logIDs-1) || ids[logIDs-1].Client != fmt.Sprint("t", 2*logIDs) || ids[logIDs].Type != "session" {
		t.Fatalf("%d IDs, first %v, last %v", len(ids), ids[0], ids[len(ids)-1])
	}
	l.Request("", "A", nil, nil, found, at)
	if len(l.Session("")) != 0 {
		t.Fatal("recorded a request without a session")
	}
}

// A field that is only reported must not disturb the order of the edits.
func TestReportedIDsKeepTheOrder(t *testing.T) {
	m := testMapper(t)
	template := `{"messages":[{"role":"user","content":[{"id":"<T1>","new_id":"n","tool_use_id":"<T2>","other_uuid":"u","type":"tool_use"}]}]}`
	body := []byte(plain(template))
	var found []Found
	if got, want := apply(body, m.Request(body, "A", &found)), expect(m, template, m.ToUpstream); got != want || len(found) != 4 {
		t.Fatalf("got %s, %v", got, found)
	}
	found = nil
	if m.Request(body[:len(body)-3], "A", &found); found != nil {
		t.Fatalf("IDs of a damaged body: %v", found)
	}
}

func BenchmarkLog(b *testing.B) {
	for _, c := range []struct{ size, calls int }{{100 << 10, 30}, {2 << 20, 300}, {20 << 20, 1000}} {
		body := bigRequest(c.size, c.calls)
		m := testMapper(b)
		var l Log
		headers := []Found{{Client, "X-Claude-Code-Session-Id", session1, session1 + "x"}, {Client, "X-Client-Request-Id", device1, "x"}}
		b.Run(fmt.Sprintf("%dKB/%d", len(body)>>10, c.calls), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var found []Found
				m.Request(body, "A", &found)
				l.Request("s", "A", body, headers, found, logTime)
			}
		})
	}
}
