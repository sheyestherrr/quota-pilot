package idmap

import (
	"bytes"
	"crypto/aes"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func testMapper(t testing.TB) *Mapper {
	m, err := New(bytes.Repeat([]byte{7}, keySize))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Samples from the FF1 examples NIST publishes for SP 800-38G.
func TestFF1MatchesNISTSamples(t *testing.T) {
	const digits36 = "0123456789abcdefghijklmnopqrstuvwxyz"
	k128 := "2B7E151628AED2A6ABF7158809CF4F3C"
	k192 := k128 + "EF4359D8D580AA4F"
	k256 := k192 + "7F036D6F04FC6A94"
	for i, c := range []struct {
		key, tweak string
		radix      int
		in, out    string
	}{
		{k128, "", 10, "0123456789", "2433477484"},
		{k128, "39383736353433323130", 10, "0123456789", "6124200773"},
		{k128, "3737373770717273373737", 36, "0123456789abcdefghi", "a9tv40mll9kdu509eum"},
		{k192, "", 10, "0123456789", "2830668132"},
		{k192, "39383736353433323130", 10, "0123456789", "2496655549"},
		{k192, "3737373770717273373737", 36, "0123456789abcdefghi", "xbj3kv35jrawxv32ysr"},
		{k256, "", 10, "0123456789", "6657667009"},
		{k256, "39383736353433323130", 10, "0123456789", "1001623463"},
		{k256, "3737373770717273373737", 36, "0123456789abcdefghi", "xs8a0azh2avyalyzuwd"},
	} {
		key, _ := hex.DecodeString(c.key)
		tweak, _ := hex.DecodeString(c.tweak)
		block, err := aes.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		numerals := func(s string) []byte {
			out := make([]byte, len(s))
			for i := range s {
				out[i] = byte(strings.IndexByte(digits36, s[i]))
			}
			return out
		}
		if got := ff1(block, numerals(c.in), c.radix, tweak, false); !bytes.Equal(got, numerals(c.out)) {
			t.Errorf("sample %d: encryption differs", i+1)
		}
		if got := ff1(block, numerals(c.out), c.radix, tweak, true); !bytes.Equal(got, numerals(c.in)) {
			t.Errorf("sample %d: decryption differs", i+1)
		}
	}
}

func TestIDsReturnToTheOriginal(t *testing.T) {
	m := testMapper(t)
	const upstream = "toolu_01D7FLrfh4GYq7yT1ULFeyMV"
	client := m.ToClient(Tool, "A", upstream)
	if client == upstream || !strings.HasPrefix(client, "toolu_01") || len(client) != len(upstream) {
		t.Fatalf("client ID %q", client)
	}
	// A process started later with the same key has no cache.
	for _, m := range []*Mapper{m, testMapper(t)} {
		if got := m.ToUpstream(Tool, "A", client); got != upstream {
			t.Fatalf("restored %q", got)
		}
	}
	for name, other := range map[string]string{
		"another account": m.ToUpstream(Tool, "B", client),
		"another kind":    m.ToUpstream(Message, "A", client),
	} {
		if other == upstream || len(other) != len(upstream) {
			t.Errorf("%s: %q", name, other)
		}
	}
	m2, _ := New(bytes.Repeat([]byte{8}, keySize))
	if m2.ToClient(Tool, "A", upstream) == client {
		t.Error("another key gives the same ID")
	}
}

func randomBody(r *rand.Rand, alphabet string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.IntN(len(alphabet))]
	}
	return string(b)
}

// Every shape of ID keeps its prefix, length, and alphabet, and both directions
// are inverse. Bodies that start with the version digits, or gain them, are the
// risky case: they change where the prefix ends.
func TestMappingIsAnInvertiblePermutation(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	prefixes := []string{"toolu_01", "srvtoolu_01", "toolu_bdrk_01", "msg_", "container_011C", "call_", "", "0", "a_b_"}
	var wg sync.WaitGroup
	for _, alphabet := range []string{hexDigits, base58, base62, base63} {
		ids := []string{}
		for range 600 {
			ids = append(ids, prefixes[r.IntN(len(prefixes))]+randomBody(r, alphabet, 1+r.IntN(40)))
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := testMapper(t)
			for _, id := range ids {
				up, client := m.compute(cacheKey{Tool, "A", id, false}), m.compute(cacheKey{Tool, "A", id, true})
				prefix, body := split(id)
				if formOf(body).alphabet == "" || len(body) < minBody {
					if up != id || client != id {
						t.Errorf("%q must stay unchanged", id)
					}
					continue
				}
				for _, got := range []string{up, client} {
					p, b := split(got)
					if len(got) != len(id) || p != prefix || formOf(b) != formOf(body) {
						t.Errorf("%q became %q", id, got)
					}
				}
				if back := m.compute(cacheKey{Tool, "A", up, true}); back != id {
					t.Errorf("%q → %q → %q", id, up, back)
				}
				if back := m.compute(cacheKey{Tool, "A", client, false}); back != id {
					t.Errorf("%q ← %q ← %q", id, client, back)
				}
			}
		}()
	}
	wg.Wait()
}

func TestRealIDsStayValidUUIDs(t *testing.T) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	decode := func(s string) *big.Int {
		n := new(big.Int)
		for i := range s {
			n.Add(n.Mul(n, big.NewInt(58)), big.NewInt(int64(strings.IndexByte(base58, s[i]))))
		}
		return n
	}
	if decode(maxUUID).Cmp(new(big.Int).Sub(limit, big.NewInt(1))) != 0 {
		t.Fatal("maxUUID is not 2^128-1")
	}
	m := testMapper(t)
	for i := range 300 {
		id := m.ToClient(Message, fmt.Sprint(i), "msg_01XFDUDYJgAACzvnptvVoYEL")
		if _, body := split(id); decode(body).Cmp(limit) >= 0 {
			t.Fatalf("%q exceeds 128 bits", id)
		}
	}
}

func TestClientIDsKeepTheirForm(t *testing.T) {
	m := testMapper(t)
	for pattern, id := range map[string]string{
		`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-9[0-9a-f]{3}-[0-9a-f]{12}$`:         "3f2a9c1e-7b4d-4e21-9a6f-0c5d8e7b1a23",
		`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-b[0-9a-f]{3}-[0-9a-f]{12}$`:         "019b4c8e-1d2f-7a3b-b456-789abcdef012", // starts like the version digits
		`^[0-9A-F]{8}-[0-9A-F]{4}-4[0-9A-F]{3}-A[0-9A-F]{3}-[0-9A-F]{12}$`:         "3F2A9C1E-7B4D-4E21-AA6F-0C5D8E7B1A23",
		`^session_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-9[0-9a-f]{3}-[0-9a-f]{12}$`: "session_3f2a9c1e-7b4d-4e21-9a6f-0c5d8e7b1a23",
		`^a[0-9a-f]{16}$`: "a1b2c3d4e5f607182",
		`^[0-9a-f]{64}$`:  strings.Repeat("0123456789abcdef", 4),
	} {
		valid := regexp.MustCompile(pattern)
		for i := range 200 {
			account := fmt.Sprint(i)
			got := m.ToUpstream(Client, account, id)
			if got == id || !valid.MatchString(got) {
				t.Fatalf("%q became %q", id, got)
			}
			if back := testMapper(t).ToClient(Client, account, got); back != id {
				t.Fatalf("%q came back as %q", id, back)
			}
		}
	}
}

func TestUnmappableIDsStayUnchanged(t *testing.T) {
	m := testMapper(t)
	for _, id := range []string{"", "toolu_01", "toolu_abc123", "toolu_01ab.cd/efgh", "msg_01XFDUDYJgAACzvnptvVoYE é", "toolu_01" + strings.Repeat("a", maxID)} {
		if m.ToUpstream(Tool, "A", id) != id || m.ToClient(Tool, "A", id) != id {
			t.Errorf("%q changed", id)
		}
	}
}

func TestCacheIsBoundedAndConcurrent(t *testing.T) {
	m := testMapper(t)
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 3000 {
				id := fmt.Sprintf("toolu_01worker%dnumber%06d", w%4, i)
				if got := m.ToClient(Tool, "A", m.ToUpstream(Tool, "A", id)); got != id {
					t.Errorf("%q came back as %q", id, got)
					return
				}
			}
		}()
	}
	wg.Wait()
	if len(m.recent) > cacheSize || len(m.older) > cacheSize {
		t.Fatalf("cache holds %d and %d entries", len(m.recent), len(m.older))
	}
}

func TestKeyFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	const id = "toolu_01D7FLrfh4GYq7yT1ULFeyMV"
	var wg sync.WaitGroup
	got := make([]string, 6)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := Open(dir)
			if err != nil {
				t.Error(err)
				return
			}
			got[i] = m.ToClient(Tool, "A", id)
		}()
	}
	wg.Wait()
	for _, g := range got {
		if g != got[0] {
			t.Fatalf("different keys: %v", got)
		}
	}
	path := filepath.Join(dir, KeyFile)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("key file: %v, %v", info, err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Fatalf("temporary files were left behind: %v", files)
	}
	direct := filepath.Join(dir, "direct") // for file systems without hard links
	if err := createDirectly(direct, []byte("a")); err != nil {
		t.Fatal(err)
	}
	if err := createDirectly(direct, []byte("b")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("an existing file was replaced: %v", err)
	}
	if err := os.WriteFile(path, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), KeyFile) || strings.Contains(err.Error(), "not a key") {
		t.Fatalf("invalid key file: %v", err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "not a key" {
		t.Fatal("an invalid key file was replaced")
	}
	if _, err := Open(path); err == nil {
		t.Fatal("a file was accepted as the state directory")
	}
}

func BenchmarkMap(b *testing.B) {
	for _, n := range []int{15, 300, 1000, 5000} {
		ids := make([]string, n)
		r := rand.New(rand.NewPCG(3, 4))
		for i := range ids {
			ids[i] = "toolu_01" + randomBody(r, base58, 22)
		}
		b.Run(fmt.Sprintf("%d/first", n), func(b *testing.B) {
			for b.Loop() {
				m := testMapper(b)
				for _, id := range ids {
					m.ToUpstream(Tool, "A", id)
				}
			}
		})
		b.Run(fmt.Sprintf("%d/again", n), func(b *testing.B) {
			m := testMapper(b)
			for b.Loop() {
				for _, id := range ids {
					m.ToUpstream(Tool, "A", id)
				}
			}
		})
	}
}
