//go:build linux

// Command native loads the release library through CPA's own ABI v2 client,
// with a local HTTPS fixture in place of both quota endpoints.
// Run it only through `make native-test`: it listens on 127.0.0.1:443.
package main

/*
#cgo LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdlib.h>
*/
import "C"

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"maps"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	wire "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2/native"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const base = "/v0/management/plugins/kpatdev-quota-router"

var (
	claudeIDs = []string{"a-seven-days", "b-two-days", "c-one-day", "z-five-hours"}
	codexIDs  = []string{"codex-later", "codex-sooner"}
	ids       = slices.Concat(claudeIDs, codexIDs)
)

func must[T any](v T, err error) T {
	check(err == nil, "%v", err)
	return v
}

func check(ok bool, format string, args ...any) {
	if !ok {
		log.Output(2, fmt.Sprintf("FAIL: "+format, args...))
		os.Exit(1)
	}
}

// fixture serves both quota endpoints and records what the library asks for.
type fixture struct {
	mu        sync.Mutex
	hours     map[string]int
	exhausted map[string]bool
	served    int
	methods   map[string]bool
}

func (f *fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	token := strings.TrimPrefix(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer test-token-"), "Bearer codex-token-")
	hours, ok := f.hours[token]
	check(ok, "unexpected token %q", token)
	f.served++
	deadline := func(h int) string { return time.Now().UTC().Add(time.Duration(h) * time.Hour).Format(time.RFC3339) }
	var body any
	switch r.URL.Path {
	case "/api/oauth/usage":
		check(r.Header.Get("anthropic-beta") == "oauth-2025-04-20", "beta header %q", r.Header.Get("anthropic-beta"))
		five := map[string]any{"utilization": 0, "resets_at": nil}
		if f.exhausted[token] {
			five = map[string]any{"utilization": 100, "resets_at": deadline(2)}
		} else if token == claudeIDs[0] {
			five["resets_at"] = deadline(1)
		}
		body = map[string]any{"seven_day": map[string]any{"utilization": 20, "resets_at": deadline(hours)}, "five_hour": five}
	case "/backend-api/wham/usage":
		short := 14400
		if token == "codex-later" {
			short = 3600
		}
		body = map[string]any{"plan_type": "plus", "rate_limit": map[string]any{
			"primary_window":   map[string]any{"used_percent": 20, "limit_window_seconds": 18000, "reset_after_seconds": short},
			"secondary_window": map[string]any{"used_percent": 20, "limit_window_seconds": 604800, "reset_after_seconds": hours * 3600},
		}}
	default:
		check(false, "unexpected path %s", r.URL.Path)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

// host answers the library's callbacks. Anything but the two credential reads fails the test.
func (f *fixture) host(in *wire.Frame) (*wire.Frame, error) {
	f.mu.Lock()
	f.methods[in.Key.Name()] = true
	f.mu.Unlock()
	provider := func(id string) string {
		if slices.Contains(claudeIDs, id) {
			return "claude"
		}
		return "codex"
	}
	switch in.Key.Name() {
	case pluginabi.MethodHostAuthList:
		var out struct {
			Files []pluginapi.HostAuthFileEntry `json:"files"`
		}
		for _, id := range ids {
			out.Files = append(out.Files, pluginapi.HostAuthFileEntry{ID: id, Name: id + ".json", AuthIndex: id, Provider: provider(id)})
		}
		return wire.Encode(in.Key, wire.Success, out)
	case pluginabi.MethodHostAuthGet:
		var req pluginapi.HostAuthGetRequest
		check(wire.Decode(in, &req) == nil && slices.Contains(ids, req.AuthIndex), "host.auth.get %q", req.AuthIndex)
		cred := map[string]string{"type": provider(req.AuthIndex)}
		if cred["type"] == "claude" {
			cred["access_token"], cred["account_uuid"] = "test-token-"+req.AuthIndex, req.AuthIndex
		} else {
			cred["access_token"], cred["account_id"] = "codex-token-"+req.AuthIndex, req.AuthIndex
		}
		return wire.Encode(in.Key, wire.Success, pluginapi.HostAuthGetResponse{AuthIndex: req.AuthIndex, JSON: must(json.Marshal(cred))})
	}
	check(false, "unexpected host callback %s", in.Key.Name())
	return nil, nil
}

func (f *fixture) listen(dir string) {
	key := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "api.anthropic.com"}, DNSNames: []string{"api.anthropic.com", "chatgpt.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: must(x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key))})
	private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: must(x509.MarshalPKCS8PrivateKey(key))})
	certFile, keyFile := os.Getenv("SSL_CERT_FILE"), filepath.Join(dir, "key.pem")
	check(os.WriteFile(certFile, cert, 0o600) == nil && os.WriteFile(keyFile, private, 0o600) == nil, "cannot write the certificate")
	go func() { log.Fatal(http.ListenAndServeTLS("127.0.0.1:443", certFile, keyFile, f)) }()
}

type library struct{ client *native.Client }

func open(path string, f *fixture) library {
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	handle := C.dlopen(name, C.RTLD_NOW|C.RTLD_LOCAL)
	check(handle != nil, "dlopen: %s", C.GoString(C.dlerror()))
	symbol := func(name string) unsafe.Pointer {
		s := C.CString(name)
		defer C.free(unsafe.Pointer(s))
		return C.dlsym(handle, s)
	}
	check(symbol("cliproxy_plugin_init") == nil, "the library still exports the ABI 1 entry point")
	return library{must(native.Open(symbol("cliproxy_plugin_init_v2"), f.host))}
}

func (l library) call(method string, in, out any) {
	key, ok := wire.Lookup(wire.Plugin, method)
	check(ok, "unknown method %s", method)
	frame := must(wire.Encode(key, wire.Request, in))
	err := l.client.Call(frame, func(reply *wire.Frame) error { return wire.Decode(reply, out) })
	check(err == nil, "%s: %v", method, err)
}

func (l library) mgmt(method, path string, body, out any) int {
	req := pluginapi.ManagementRequest{Method: method, Path: base + path}
	if body != nil {
		req.Headers, req.Body = http.Header{"Content-Type": {"application/json"}}, must(json.Marshal(body))
	}
	var resp pluginapi.ManagementResponse
	l.call(pluginabi.MethodManagementHandle, req, &resp)
	check(json.Unmarshal(resp.Body, out) == nil, "%s returned %s", path, resp.Body)
	return resp.StatusCode
}

func (l library) pick(provider, model string, accounts ...string) pluginapi.SchedulerPickResponse {
	req := pluginapi.SchedulerPickRequest{Provider: provider, Providers: []string{provider}, Model: model}
	for _, id := range accounts {
		req.Candidates = append(req.Candidates, pluginapi.SchedulerAuthCandidate{ID: id, Provider: provider, Status: "active", Metadata: map[string]any{"account_uuid": id}})
	}
	var resp pluginapi.SchedulerPickResponse
	l.call(pluginabi.MethodSchedulerPick, req, &resp)
	return resp
}

func (l library) picks(want, provider, model string, accounts ...string) {
	got := l.pick(provider, model, accounts...)
	check(got.Handled && got.AuthID == want, "picked %+v, want %s", got, want)
}

func (l library) refreshed() map[string]string {
	var body struct {
		Accounts []struct {
			ID string `json:"id"`
			At string `json:"last_refresh_at"`
		} `json:"accounts"`
	}
	l.mgmt("GET", "/accounts", nil, &body)
	out := map[string]string{}
	for _, a := range body.Accounts {
		out[a.ID] = a.At
	}
	return out
}

func (l library) waitRefresh(before map[string]string, accounts ...string) {
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		now := l.refreshed()
		if !slices.ContainsFunc(accounts, func(id string) bool { return now[id] == "" || now[id] == before[id] }) {
			return
		}
	}
	check(false, "quota refresh did not complete: %v", l.refreshed())
}

func (l library) refresh(id string, accounts ...string) {
	before := l.refreshed()
	var body any
	code := l.mgmt("POST", "/refresh", map[string]string{"auth_id": id}, &body)
	check(code == http.StatusAccepted, "refresh returned %d %v", code, body)
	l.waitRefresh(before, accounts...)
}

func (l library) configure(method, mode, dir string) {
	var reg struct {
		SchemaVersion uint32          `json:"schema_version"`
		Capabilities  map[string]bool `json:"capabilities"`
	}
	l.call(method, map[string]any{"config_yaml": []byte("mode: " + mode + "\nstate_dir: " + dir), "schema_version": pluginabi.SchemaVersion}, &reg)
	want := map[string]bool{"scheduler": true, "scheduler_across_priorities": true, "usage_plugin": true, "management_api": true}
	check(reg.SchemaVersion == pluginabi.SchemaVersion && maps.Equal(reg.Capabilities, want), "registration %+v", reg)
}

func (l library) status() map[string]any {
	var st map[string]any
	l.mgmt("GET", "/status", nil, &st)
	return st
}

func main() {
	log.SetFlags(log.Lshortfile)
	check(len(os.Args) == 2 && os.Getenv("PLUGIN_ISOLATED_TEST") == "1", "run only inside the network-isolated test container")
	dir := must(os.MkdirTemp("", "quota-router-native-"))
	defer os.RemoveAll(dir)
	f := &fixture{hours: map[string]int{"codex-later": 48, "codex-sooner": 5}, exhausted: map[string]bool{}, methods: map[string]bool{}}
	for i, h := range []int{168, 48, 24, 5} {
		f.hours[claudeIDs[i]] = h
	}
	f.listen(dir)
	l := open(must(filepath.Abs(os.Args[1])), f)
	state, sonnet := filepath.Join(dir, "state"), "claude-sonnet-4-6"

	l.configure(pluginabi.MethodPluginRegister, "shadow", state)
	l.waitRefresh(nil, ids...)
	version := regexp.MustCompile(`const Version = "([^"]+)"`).FindSubmatch(must(os.ReadFile("internal/plugin/runtime.go")))
	st := l.status()
	check(st["version"] == string(version[1]) && st["selection_policy"] == "weekly_reset_first", "status %v", st)
	check(!l.pick("claude", sonnet, claudeIDs...).Handled, "shadow mode routed a request")
	last := l.status()["last_decision"].(map[string]any)
	check(last["auth_id"] == "z-five-hours" && last["outcome"] == "no_session" && last["applied"] == false, "last decision %v", last)

	l.configure(pluginabi.MethodPluginReconfigure, "active", state)
	for n := len(claudeIDs); n > 0; n-- {
		l.picks(claudeIDs[n-1], "claude", sonnet, claudeIDs[:n]...)
	}
	f.mu.Lock()
	f.exhausted["z-five-hours"] = true
	f.mu.Unlock()
	l.refresh("z-five-hours", "z-five-hours")
	l.picks("c-one-day", "claude", sonnet, claudeIDs...)
	f.mu.Lock()
	f.exhausted["z-five-hours"], f.hours["z-five-hours"] = false, 169
	f.mu.Unlock()
	l.refresh("", ids...)
	for range 500 {
		l.picks("c-one-day", "claude", sonnet, claudeIDs...)
	}
	l.picks("codex-sooner", "codex", "gpt-5-codex", codexIDs...)
	l.picks("codex-later", "codex", "gpt-5-codex", "codex-later")
	raw := string(must(json.Marshal(l.status())))
	check(!strings.Contains(raw, "test-token-") && !strings.Contains(raw, "codex-token-"), "the status contains a token")

	quiesce := func() { l.call(pluginabi.MethodPluginQuiesce, nil, &struct{}{}) }
	quiesce()
	check(!l.pick("claude", sonnet, claudeIDs...).Handled, "a quiesced plugin routed a request")
	l.configure(pluginabi.MethodPluginReconfigure, "active", state)
	l.picks("c-one-day", "claude", sonnet, claudeIDs...)
	quiesce()
	l.client.Close()
	key, _ := wire.Lookup(wire.Plugin, pluginabi.MethodSchedulerPick)
	check(l.client.Call(must(wire.Encode(key, wire.Request, struct{}{})), nil) != nil, "a closed plugin still answers")

	f.mu.Lock()
	defer f.mu.Unlock()
	check(maps.Equal(f.methods, map[string]bool{"host.auth.list": true, "host.auth.get": true}), "host callbacks %v", f.methods)
	check(f.served >= 2*len(ids)+1, "only %d quota reads", f.served)
	fmt.Println("PASS: release library over ABI v2, TLS quota reads, shadow/active routing, reset rollover, exhaustion, manual refresh, 500 picks, quiesce and resume, close; no host writes")
}
