package idmap

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"time"
)

// What happened to an ID.
const (
	Mapped  = "mapped"
	Removed = "removed" // a response header that the client does not get
	Kept    = "kept"    // too short or with unusual characters
	InText  = "text"    // also in the conversation, which is not mapped
	Unknown = "unknown" // the field looks like an ID, but the mapping does not know it
)

const (
	logSessions = 100 // sessions per account; the ones idle longest are dropped
	logIDs      = 200 // IDs per type
)

// Seen is an ID of a session and what happened to it.
type Seen struct {
	Type     string    `json:"type"`
	State    string    `json:"state"`
	Client   string    `json:"client,omitempty"`
	Upstream string    `json:"upstream,omitempty"`
	Places   []string  `json:"places"`
	Count    int       `json:"count,omitempty"` // occurrences in the text of the last request
	At       time.Time `json:"at"`

	order uint64
}

// SessionLog lists the IDs that one account saw of a session.
type SessionLog struct {
	AuthID string    `json:"auth_id"`
	At     time.Time `json:"at"`
	IDs    []Seen    `json:"ids"` // the most recent first
}

// Log keeps the IDs of recent sessions so that the dashboard can show them. The
// mapping does not need it: it is in memory only and may be incomplete.
type Log struct {
	mu       sync.Mutex
	order    uint64
	sessions map[logKey]*sessionLog
}

type logKey struct{ session, authID string }

type seenKey struct{ kind, state, id, place string }

type sessionLog struct {
	at  time.Time
	ids map[seenKey]*Seen
}

// Request records the IDs of a request. body is what the client sent.
func (l *Log) Request(session, authID string, body []byte, headers, found []Found, now time.Time) {
	left := inText(body, headers, found)
	l.record(session, authID, now, func(s *sessionLog) {
		for k := range s.ids {
			if k.state == InText {
				delete(s.ids, k) // describes the previous request
			}
		}
		l.add(s, "request header ", headers, true, now)
		l.add(s, "request ", found, true, now)
		for _, t := range left {
			l.see(s, Seen{Type: t.Type, State: InText, Client: t.Client, Upstream: t.Client, Count: t.Count}, "request text", now)
		}
	})
}

// Response records the IDs of a response and the headers that were removed.
func (l *Log) Response(session, authID string, removed, found []Found, now time.Time) {
	if len(removed)+len(found) == 0 {
		return
	}
	l.record(session, authID, now, func(s *sessionLog) {
		for _, f := range removed {
			l.see(s, Seen{Type: typeOf(f), State: Removed, Upstream: f.From}, "response header "+f.Field, now)
		}
		l.add(s, "response ", found, false, now)
	})
}

func (l *Log) record(session, authID string, now time.Time, fill func(*sessionLog)) {
	if session == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	k := logKey{session, authID}
	s := l.sessions[k]
	if s == nil {
		if l.sessions == nil {
			l.sessions = map[logKey]*sessionLog{}
		}
		if len(l.sessions) >= logSessions {
			var oldest logKey
			for k, s := range l.sessions {
				if o := l.sessions[oldest]; o == nil || s.at.Before(o.at) {
					oldest = k
				}
			}
			delete(l.sessions, oldest)
		}
		s = &sessionLog{ids: map[seenKey]*Seen{}}
		l.sessions[k] = s
	}
	s.at = now
	fill(s)
	s.trim()
}

func (l *Log) add(s *sessionLog, place string, found []Found, toUpstream bool, now time.Time) {
	for _, f := range found {
		id := Seen{Type: typeOf(f), State: Mapped, Client: f.From, Upstream: f.To}
		if !toUpstream {
			id.Client, id.Upstream = f.To, f.From
		}
		if f.Kind == "" {
			id.State = Unknown
		} else if f.From == f.To {
			id.State = Kept
		}
		l.see(s, id, place+f.Field, now)
	}
}

func (l *Log) see(s *sessionLog, id Seen, place string, now time.Time) {
	k := seenKey{id.Type, id.State, id.Client + "\x00" + id.Upstream, ""}
	if id.State == Unknown {
		k.place = place
	}
	seen := s.ids[k]
	if seen == nil {
		seen = &id
		s.ids[k] = seen
	}
	if !slices.Contains(seen.Places, place) {
		seen.Places = append(seen.Places, place)
	}
	l.order++
	seen.At, seen.order = now, l.order
}

// trim drops the IDs of each type that have not been seen for longest.
func (s *sessionLog) trim() {
	if len(s.ids) <= logIDs {
		return
	}
	types := map[seenKey][]seenKey{}
	for k := range s.ids {
		t := seenKey{kind: k.kind, state: k.state}
		types[t] = append(types[t], k)
	}
	for _, keys := range types {
		if len(keys) <= logIDs {
			continue
		}
		slices.SortFunc(keys, func(a, b seenKey) int { return newer(s.ids[a], s.ids[b]) })
		for _, k := range keys[logIDs:] {
			delete(s.ids, k)
		}
	}
}

func newer(a, b *Seen) int {
	if a.order > b.order {
		return -1
	}
	return 1
}

// Session returns what the accounts saw of a session, the most recent account
// first.
func (l *Log) Session(session string) []SessionLog {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []SessionLog{}
	for k, s := range l.sessions {
		if k.session != session {
			continue
		}
		ids := make([]*Seen, 0, len(s.ids))
		for _, id := range s.ids {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, newer)
		entry := SessionLog{AuthID: k.authID, At: s.at, IDs: make([]Seen, len(ids))}
		for i, id := range ids {
			entry.IDs[i] = *id
			entry.IDs[i].Places = slices.Clone(id.Places)
		}
		out = append(out, entry)
	}
	slices.SortFunc(out, func(a, b SessionLog) int {
		if c := b.At.Compare(a.At); c != 0 {
			return c
		}
		return strings.Compare(a.AuthID, b.AuthID)
	})
	return out
}

// Prune drops sessions without a request since the given time.
func (l *Log) Prune(since time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, s := range l.sessions {
		if s.at.Before(since) {
			delete(l.sessions, k)
		}
	}
}

// Clear drops everything.
func (l *Log) Clear() {
	l.mu.Lock()
	l.sessions = nil
	l.mu.Unlock()
}

// inText finds the client's own IDs that also occur outside the fields that are
// mapped: in message text, tool input, and tool output.
func inText(body []byte, headers, found []Found) []Seen {
	var out []Seen
	fields := map[string]int{}
	for _, f := range found {
		fields[f.From]++
	}
	done := map[string]bool{}
	for _, f := range slices.Concat(headers, found) {
		if f.Kind != Client || len(f.From) < agentDigits || done[f.From] {
			continue
		}
		done[f.From] = true
		if n := bytes.Count(body, []byte(f.From)) - fields[f.From]; n > 0 {
			out = append(out, Seen{Type: typeOf(f), Client: f.From, Count: n})
		}
	}
	return out
}

// typeOf names what an ID stands for. The client's IDs share a kind, so the
// field decides.
func typeOf(f Found) string {
	if f.Kind != Client && f.Kind != "" {
		return string(f.Kind)
	}
	field := strings.ToLower(f.Field)
	for _, t := range []struct{ part, name string }{
		{"remote", "remote"}, {"agent", "agent"}, {"session", "session"}, {"device", "device"}, {"account", "account"},
		{"prompt", "prompt"}, {"client-request", "client_request"}, {"organization", "organization"}, {"workspace", "workspace"},
		{"profile", "profile"}, {"request", "request"}, {"cf-ray", "request"}, {"metadata.user_id", "user"},
	} {
		if strings.Contains(field, t.part) {
			return t.name
		}
	}
	return "other"
}
