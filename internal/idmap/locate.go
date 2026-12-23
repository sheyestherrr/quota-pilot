package idmap

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// Request returns the edits that map the IDs of an Anthropic Messages request
// for the upstream. Tool input, tool output, and all other bytes stay as they
// are; in text, only the tool IDs of notifications and the IDs in Claude Code's
// billing line change.
func (m *Mapper) Request(body []byte, account string) []pluginapi.RequestBodyEdit {
	c := collector{scanner: scanner{b: body}, replace: func(k Kind, id string) string { return m.ToUpstream(k, account, id) }}
	c.object(func(key string) {
		switch key {
		case "messages":
			c.array(c.turn)
		case "thread", "diagnostics":
			c.field("previous_message_id", Message)
		case "previous_message_id":
			c.add(Message, c.text())
		case "container":
			c.container()
		case "metadata":
			c.metadata()
		case "system":
			c.system()
		default:
			c.skip()
		}
	})
	return c.result()
}

// Response maps the IDs of a non-streaming response for the client. It returns
// nil when there is nothing to change.
func (m *Mapper) Response(body []byte, account string) []byte {
	c := m.toClient(body, account)
	c.message()
	return splice(body, c.result())
}

// Event maps the IDs of one server-sent event for the client. It returns nil
// when there is nothing to change. CPA delivers whole events.
func (m *Mapper) Event(chunk []byte, account string) []byte {
	if !bytes.Contains(chunk, []byte(`"message_start"`)) && !bytes.Contains(chunk, []byte(`"content_block_start"`)) && !bytes.Contains(chunk, []byte(`"message_delta"`)) && !bytes.Contains(chunk, []byte(`"request_id"`)) {
		return nil
	}
	var edits []pluginapi.RequestBodyEdit
	for start := 0; start < len(chunk); {
		end := len(chunk)
		if i := bytes.IndexByte(chunk[start:], '\n'); i >= 0 {
			end = start + i
		}
		if data, ok := bytes.CutPrefix(chunk[start:end], []byte("data:")); ok {
			c := m.toClient(data, account)
			c.event()
			for _, e := range c.result() {
				e.Start += end - len(data)
				e.End += end - len(data)
				edits = append(edits, e)
			}
		}
		start = end + 1
	}
	return splice(chunk, edits)
}

func (m *Mapper) toClient(body []byte, account string) *collector {
	return &collector{scanner: scanner{b: body}, replace: func(k Kind, id string) string { return m.ToClient(k, account, id) }}
}

func splice(body []byte, edits []pluginapi.RequestBodyEdit) []byte {
	if len(edits) == 0 {
		return nil
	}
	out := make([]byte, 0, len(body)+16)
	at := 0
	for _, e := range edits {
		out = append(append(out, body[at:e.Start]...), e.Replacement...)
		at = e.End
	}
	return append(out, body[at:]...)
}

// collector walks the known structure of a message and records an edit for each ID.
type collector struct {
	scanner
	replace func(Kind, string) string
	edits   []pluginapi.RequestBodyEdit
	notes   []pluginapi.RequestBodyEdit // in the text of the current request message
}

func (c *collector) result() []pluginapi.RequestBodyEdit {
	if c.bad {
		return nil
	}
	return c.edits
}

// text is a string value in the document, without its quotes.
type text struct {
	start, end int
	value      string
}

func (c *collector) add(k Kind, t text) {
	if t.value == "" {
		return
	}
	if id := c.replace(k, t.value); id != t.value {
		c.edits = append(c.edits, pluginapi.RequestBodyEdit{Start: t.start, End: t.end, Replacement: id})
	}
}

// field maps one string member of an object.
func (c *collector) field(name string, k Kind) {
	c.object(func(key string) {
		if key == name {
			c.add(k, c.text())
		} else {
			c.skip()
		}
	})
}

// container is an ID or an object with one.
func (c *collector) container() {
	if c.peek() == '"' {
		c.add(Container, c.text())
	} else {
		c.field("id", Container)
	}
}

// metadata maps metadata.user_id. Claude Code writes a JSON object with the
// device, account, and session into it; other clients use one opaque ID.
func (c *collector) metadata() {
	c.object(func(key string) {
		if key != "user_id" {
			c.skip()
			return
		}
		t := c.text()
		if to := c.user(t.value); to != t.value {
			var quoted bytes.Buffer
			e := json.NewEncoder(&quoted)
			e.SetEscapeHTML(false)
			_ = e.Encode(to) // adds a line feed
			c.edits = append(c.edits, pluginapi.RequestBodyEdit{Start: t.start, End: t.end, Replacement: strings.Trim(quoted.String(), "\n")[1 : quoted.Len()-2]})
		}
	})
}

var (
	idMember = regexp.MustCompile(`(?:^|_)(?:id|uuid)$|(?:Id|ID|Uuid|UUID)$`)
	// Older Claude Code versions join the IDs. The account is empty for API keys.
	joinedUser = regexp.MustCompile(`^(user_)([0-9a-f]{64})(_account_)([0-9a-f-]*)(_session_)([0-9a-f-]{36})$`)
)

func (c *collector) user(value string) string {
	if strings.HasPrefix(value, "{") {
		in := collector{scanner: scanner{b: []byte(value)}, replace: c.replace}
		in.object(func(key string) {
			if idMember.MatchString(key) {
				in.add(Client, in.text())
			} else {
				in.skip()
			}
		})
		if out := splice(in.b, in.result()); out != nil {
			return string(out)
		}
		return value
	}
	if m := joinedUser.FindStringSubmatch(value); m != nil {
		for _, i := range []int{2, 4, 6} {
			m[i] = c.replace(Client, m[i])
		}
		return strings.Join(m[1:], "")
	}
	return c.replace(Client, value)
}

// system maps the IDs in the billing line, which is the first text of Claude
// Code's system prompt.
func (c *collector) system() {
	if c.peek() == '"' {
		c.billing()
		return
	}
	first := true
	c.array(func() {
		if !first {
			c.skip()
			return
		}
		first = false
		c.object(func(key string) {
			if key == "text" && c.peek() == '"' {
				c.billing()
			} else {
				c.skip()
			}
		})
	})
}

// billing maps the tags of a line like
// "x-anthropic-billing-header: cc_version=…; cc_prompt_id=…; cc_prev_req=…;".
func (c *collector) billing() {
	at := c.i + 1
	c.skipString()
	if c.bad {
		return
	}
	line, ok := bytes.CutPrefix(c.b[at:c.i-1], []byte("x-anthropic-billing-header:"))
	if !ok {
		return
	}
	at = c.i - 1 - len(line)
	if n := bytes.IndexByte(line, '\\'); n >= 0 {
		line = line[:n] // an escape: the next line
	}
	for _, tag := range bytes.SplitAfter(line, []byte(";")) {
		key, value, _ := strings.Cut(strings.TrimRight(string(tag), "; "), "=")
		start := at + strings.IndexByte(string(tag), '=') + 1
		t := text{start: start, end: start + len(value), value: value}
		if key = strings.TrimSpace(key); key == "cc_prev_req" {
			c.add(Request, t)
		} else if strings.HasSuffix(key, "_id") {
			c.add(Client, t)
		}
		at += len(tag)
	}
}

// turn maps one message of a request. Text the model wrote is left alone: it
// has the upstream's IDs, if any.
func (c *collector) turn() {
	var role string
	at := len(c.edits)
	c.notes = c.notes[:0]
	c.object(func(key string) {
		switch key {
		case "role":
			role = c.text().value
		case "content":
			if c.peek() == '"' {
				c.notifications()
			} else {
				c.blocks()
			}
		default:
			c.skip()
		}
	})
	if len(c.notes) > 0 && (role == "user" || role == "system") {
		c.edits = append(c.edits, c.notes...)
		slices.SortFunc(c.edits[at:], func(a, b pluginapi.RequestBodyEdit) int { return a.Start - b.Start })
	}
}

// notifications finds the tool IDs that Claude Code writes into message text when
// a background task ends: <tool-use-id>toolu_…</tool-use-id>. They name a call of
// the same conversation, so the upstream must see its own ID there as well.
func (c *collector) notifications() {
	const open, end = "<tool-use-id>", "</tool-use-id>"
	start := c.i + 1
	c.skipString()
	if c.bad {
		return
	}
	for at := start; ; {
		n := bytes.Index(c.b[at:c.i-1], []byte(open))
		if n < 0 {
			return
		}
		at += n + len(open)
		n = bytes.IndexByte(c.b[at:c.i-1], '<')
		if n < 0 {
			return
		}
		if id := string(c.b[at : at+n]); id != "" && bytes.HasPrefix(c.b[at+n:c.i-1], []byte(end)) {
			if to := c.replace(Tool, id); to != id {
				c.notes = append(c.notes, pluginapi.RequestBodyEdit{Start: at, End: at + n, Replacement: to})
			}
		}
		at += n
	}
}

func (c *collector) blocks() { c.array(c.block) }

// block maps the IDs of one content block. Only tool calls have an id of their
// own to map, and the type may follow it.
func (c *collector) block() {
	var kind string
	var id text
	at, notes := len(c.edits), len(c.notes)
	c.object(func(key string) {
		switch key {
		case "type":
			kind = c.text().value
		case "id":
			id = c.text()
		case "text":
			if c.peek() == '"' {
				c.notifications()
			} else {
				c.skip()
			}
		case "tool_use_id":
			c.add(Tool, c.text())
		case "caller":
			c.field("tool_id", Tool)
		default:
			c.skip()
		}
	})
	if strings.HasSuffix(kind, "tool_use") {
		c.add(Tool, id)
		c.order(at)
	}
	if kind != "text" {
		c.notes = c.notes[:notes]
	}
}

// order moves the edit added last to its place among those since at.
func (c *collector) order(at int) {
	for i := len(c.edits) - 1; i > at && c.edits[i].Start < c.edits[i-1].Start; i-- {
		c.edits[i], c.edits[i-1] = c.edits[i-1], c.edits[i]
	}
}

func (c *collector) message() {
	var kind string
	var id, request text
	at := len(c.edits)
	c.object(func(key string) {
		switch key {
		case "type":
			kind = c.text().value
		case "id":
			id = c.text()
		case "content":
			c.blocks()
		case "container":
			c.container()
		case "request_id":
			request = c.text()
		default:
			c.skip()
		}
	})
	if kind == "message" {
		c.add(Message, id)
		c.order(at)
		return
	}
	c.edits = c.edits[:at]
	if kind == "error" {
		c.add(Request, request)
	}
}

// event maps message_start, content_block_start, message_delta, and error
// events. The member names are unique to them.
func (c *collector) event() {
	c.object(func(key string) {
		switch key {
		case "message":
			c.message()
		case "content_block":
			c.block()
		case "request_id":
			c.add(Request, c.text())
		case "delta":
			c.object(func(key string) {
				if key == "container" {
					c.container()
				} else {
					c.skip()
				}
			})
		default:
			c.skip()
		}
	})
}

// scanner reads JSON without copying or validating what it skips: bodies reach
// 20 MB, and CPA and the upstream parse them anyway. After an error it is at the
// end and bad.
type scanner struct {
	b   []byte
	i   int
	bad bool
}

func (s *scanner) fail() { s.bad, s.i = true, len(s.b) }

// peek returns the next byte that is not white space, or 0 at the end.
func (s *scanner) peek() byte {
	for ; s.i < len(s.b); s.i++ {
		switch s.b[s.i] {
		case ' ', '\t', '\r', '\n':
		default:
			return s.b[s.i]
		}
	}
	return 0
}

// list reads a comma-separated list; item reads one element.
func (s *scanner) list(open, end byte, item func()) {
	if s.peek() != open {
		s.skip()
		return
	}
	s.i++
	if s.peek() == end {
		s.i++
		return
	}
	for !s.bad {
		item()
		switch s.peek() {
		case ',':
			s.i++
		case end:
			s.i++
			return
		default:
			s.fail()
		}
	}
}

// object calls member for each key; member must read or skip the value. Values
// that are not objects are skipped.
func (s *scanner) object(member func(key string)) {
	s.list('{', '}', func() {
		if s.peek() != '"' {
			s.fail()
			return
		}
		key := s.text().value
		if s.peek() != ':' {
			s.fail()
			return
		}
		s.i++
		member(key)
	})
}

func (s *scanner) array(item func()) { s.list('[', ']', item) }

// text reads a string. Other values are skipped and give an empty one.
func (s *scanner) text() text {
	if s.peek() != '"' {
		s.skip()
		return text{}
	}
	start := s.i + 1
	s.skipString()
	if s.bad {
		return text{}
	}
	t := text{start: start, end: s.i - 1}
	raw := s.b[t.start:t.end]
	if bytes.IndexByte(raw, '\\') < 0 {
		t.value = string(raw)
	} else if json.Unmarshal(s.b[start-1:s.i], &t.value) != nil {
		s.fail()
	}
	return t
}

func (s *scanner) skipString() {
	for i := s.i + 1; ; {
		n := bytes.IndexByte(s.b[i:], '"')
		if n < 0 {
			s.fail()
			return
		}
		i += n
		slashes := 0
		for s.b[i-1-slashes] == '\\' {
			slashes++
		}
		i++
		if slashes%2 == 0 {
			s.i = i
			return
		}
	}
}

// skip moves past one value of any kind.
func (s *scanner) skip() {
	for depth := 0; ; {
		switch s.peek() {
		case 0:
			s.fail()
			return
		case '"':
			s.skipString()
		case '{', '[':
			depth++
			s.i++
			continue
		case '}', ']':
			depth--
			s.i++
		case ',', ':':
			if depth == 0 {
				s.fail()
				return
			}
			s.i++
			continue
		default: // number, true, false, null
			for s.i < len(s.b) && bytes.IndexByte([]byte(" \t\r\n,:{}[]\""), s.b[s.i]) < 0 {
				s.i++
			}
		}
		if s.bad || depth <= 0 {
			if depth < 0 {
				s.fail()
			}
			return
		}
	}
}
