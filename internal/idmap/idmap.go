// Package idmap replaces protocol IDs with IDs of the same prefix, length, and
// alphabet. The mapping is keyed encryption: requests are encrypted on their way
// upstream and responses decrypted on their way to the client, so an ID that
// comes back in a later turn turns into the original again without a lookup table.
package idmap

import (
	"crypto/aes"
	"crypto/cipher"
	"strings"
	"sync"
)

// Kind separates ID spaces: equal strings of different kinds map differently.
type Kind string

const (
	Tool      Kind = "tool"
	Message   Kind = "message"
	Container Kind = "container"
	Request   Kind = "request"
	// Client is for IDs that the client issues: sessions, subagents, devices,
	// prompts. They share one space because they name each other, and the upstream
	// never sends them back.
	Client Kind = "client"
)

const (
	hexDigits      = "0123456789abcdef"
	upperHexDigits = "0123456789ABCDEF"

	base58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	// The rest of the characters the API accepts in IDs, except "_", which ends the prefix.
	base63 = base62 + "-"

	// Shorter bodies have too few values for FF1 to hide them.
	minBody = 8
	maxID   = 256

	// Real IDs are a prefix, the version "01", and a UUID as 22 base58 digits.
	version    = "01"
	uuidDigits = 22
	maxUUID    = "YcVfxkQb6JRzqk5kF2tNLv" // 2^128-1; base58 digits sort in ASCII order

	// The version and variant digits (v) of a UUID stay, so it remains valid.
	uuidLayout  = "xxxxxxxx-xxxx-vxxx-vxxx-xxxxxxxxxxxx"
	agentDigits = 16 // Claude Code agent IDs are "a" and 16 hexadecimal digits

	cacheSize = 16384 // entries per generation; two are kept, about 8 MB in total
)

// Mapper maps IDs with one key. It is safe for concurrent use.
type Mapper struct {
	block cipher.Block

	// IDs recur in every turn of a conversation. When recent is full it becomes
	// older, which drops the entries unused since the last swap.
	mu            sync.Mutex
	recent, older map[cacheKey]string
}

type cacheKey struct {
	kind         Kind
	account, id  string
	fromUpstream bool
}

// New returns a mapper for a 32-byte key.
func New(key []byte) (*Mapper, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return &Mapper{block: block, recent: map[cacheKey]string{}}, nil
}

// ToUpstream maps an ID the client sent. IDs that came from ToClient with the
// same kind and account are restored to the originals.
func (m *Mapper) ToUpstream(kind Kind, account, id string) string {
	return m.lookup(cacheKey{kind, account, id, false})
}

// ToClient maps an ID the upstream sent.
func (m *Mapper) ToClient(kind Kind, account, id string) string {
	return m.lookup(cacheKey{kind, account, id, true})
}

func (m *Mapper) lookup(k cacheKey) string {
	m.mu.Lock()
	out, ok := m.recent[k]
	if !ok {
		if out, ok = m.older[k]; ok {
			m.store(k, out)
		}
	}
	m.mu.Unlock()
	if ok {
		return out
	}
	out = m.compute(k)
	m.mu.Lock()
	m.store(k, out)
	// The client sends an ID back in the next turn, so keep the inverse too.
	m.store(cacheKey{k.kind, k.account, out, !k.fromUpstream}, k.id)
	m.mu.Unlock()
	return out
}

func (m *Mapper) store(k cacheKey, v string) {
	if len(m.recent) >= cacheSize {
		m.recent, m.older = make(map[cacheKey]string, cacheSize), m.recent
	}
	m.recent[k] = v
}

func (m *Mapper) compute(k cacheKey) string {
	if len(k.id) > maxID {
		return k.id
	}
	prefix, body := split(k.id)
	form := formOf(body)
	if form.alphabet == "" || len(body) < minBody {
		return k.id
	}
	x := make([]byte, 0, len(body))
	at := make([]int, 0, len(body)) // where the digits of x are
	for i := range body {
		if !form.dashed || uuidLayout[i] == 'x' {
			x, at = append(x, byte(strings.IndexByte(form.alphabet, body[i]))), append(at, i)
		}
	}
	tweak := []byte(string(k.kind) + "\x00" + k.account + "\x00" + prefix)
	out := []byte(body)
	// Repeat until the result splits and classifies like the input; the inverse
	// would otherwise use another prefix or alphabet. The input itself qualifies
	// and encryption is a permutation, so this ends.
	for {
		x = ff1(m.block, x, len(form.alphabet), tweak, k.fromUpstream)
		for i, d := range x {
			out[at[i]] = form.alphabet[d]
		}
		id := prefix + string(out)
		if p, b := split(id); p == prefix && formOf(b) == form {
			return id
		}
	}
}

// split separates the part of an ID that is kept: everything up to the last
// underscore, plus the version digits or the letter of a Claude Code agent ID.
func split(id string) (prefix, body string) {
	i := strings.LastIndexByte(id, '_') + 1
	switch {
	case uuidAlphabet(id[i:]) != "":
	case len(id) == agentDigits+1 && id[0] == 'a' && strings.Trim(id[1:], hexDigits) == "":
		i = 1
	case strings.HasPrefix(id[i:], version):
		i += len(version)
	}
	return id[:i], id[i:]
}

type form struct {
	alphabet string // empty when the body has other characters
	uuid     bool   // 22 base58 digits that decode to at most 128 bits
	dashed   bool   // a UUID in its usual notation
}

// uuidAlphabet returns the digits of a UUID in its usual notation, or "".
func uuidAlphabet(s string) string {
	if len(s) != len(uuidLayout) {
		return ""
	}
	for i := range s {
		if (s[i] == '-') != (uuidLayout[i] == '-') {
			return ""
		}
	}
	for _, a := range []string{hexDigits, upperHexDigits} {
		if strings.Trim(s, a+"-") == "" {
			return a
		}
	}
	return ""
}

// formOf finds the smallest alphabet that holds a body.
func formOf(body string) form {
	if a := uuidAlphabet(body); a != "" {
		return form{alphabet: a, dashed: true}
	}
	for _, a := range []string{hexDigits, base58, base62, base63} {
		if strings.Trim(body, a) == "" {
			return form{alphabet: a, uuid: a == base58 && len(body) == uuidDigits && body <= maxUUID}
		}
	}
	return form{}
}
