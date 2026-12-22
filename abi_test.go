package main

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	wire "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// serveFrame sends one request through the ABI v2 encoding, with answer as the host.
func serveFrame(t *testing.T, method string, in, out any, answer func(*wire.Frame) (*wire.Frame, error)) error {
	t.Helper()
	key, ok := wire.Lookup(wire.Plugin, method)
	if !ok {
		t.Fatalf("unknown method %s", method)
	}
	f, err := wire.Encode(key, wire.Request, in)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := wire.Handle(f, func(f *wire.Frame, consume func(*wire.Frame) error) error {
		r, err := answer(f)
		if err != nil {
			return err
		}
		return consume(r)
	}, serve)
	if err != nil {
		t.Fatal(err)
	}
	return wire.Decode(reply, out)
}

func TestServeOverABIv2(t *testing.T) {
	credential := json.RawMessage(`{"type":"claude"}`)
	answer := func(f *wire.Frame) (*wire.Frame, error) {
		switch f.Key.Name() {
		case pluginabi.MethodHostAuthList:
			return wire.Encode(f.Key, wire.Success, map[string]any{"files": []pluginapi.HostAuthFileEntry{{ID: "A", AuthIndex: "1", Provider: "claude", Disabled: true}}})
		case pluginabi.MethodHostAuthGet:
			return wire.Encode(f.Key, wire.Success, pluginapi.HostAuthGetResponse{AuthIndex: "1", JSON: credential})
		}
		return nil, errors.New("unexpected callback " + f.Key.Name())
	}
	if _, err := (&nativeHost{}).List(); err == nil {
		t.Fatal("a callback without a host succeeded")
	}
	var reg struct {
		SchemaVersion uint32          `json:"schema_version"`
		Capabilities  map[string]bool `json:"capabilities"`
	}
	config := map[string]any{"config_yaml": []byte("mode: active\nstate_dir: " + t.TempDir())}
	if err := serveFrame(t, pluginabi.MethodPluginRegister, config, &reg, answer); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Shutdown)
	if reg.SchemaVersion != pluginabi.SchemaVersion || !reg.Capabilities["scheduler"] || !reg.Capabilities["management_api"] {
		t.Fatalf("registration %+v", reg)
	}
	if files, err := host.List(); err != nil || len(files) != 1 || files[0].ID != "A" || !files[0].Disabled {
		t.Fatalf("List: %+v, %v", files, err)
	}
	if got, err := host.Get("1"); err != nil || string(got) != string(credential) {
		t.Fatalf("Get: %s, %v", got, err)
	}
	if _, err := host.Get("2"); err == nil {
		t.Fatal("accepted another account's credential")
	}

	var page pluginapi.ManagementResponse
	req := pluginapi.ManagementRequest{Method: "GET", Path: "/v0/management/plugins/kpatdev-quota-router/status"}
	if err := serveFrame(t, pluginabi.MethodManagementHandle, req, &page, answer); err != nil || page.StatusCode != 200 || !json.Valid(page.Body) {
		t.Fatalf("status page: %d %s, %v", page.StatusCode, page.Body, err)
	}
	var routes struct {
		Routes    []pluginapi.ManagementRoute `json:"routes"`
		Resources []pluginapi.ResourceRoute   `json:"resources"`
	}
	if err := serveFrame(t, pluginabi.MethodManagementRegister, nil, &routes, answer); err != nil || len(routes.Routes) == 0 || len(routes.Resources) == 0 {
		t.Fatalf("routes: %+v, %v", routes, err)
	}

	bad := map[string]any{"config_yaml": []byte("mode: sometimes")}
	var detail *pluginabi.Error
	if err := serveFrame(t, pluginabi.MethodPluginReconfigure, bad, &reg, answer); !errors.As(err, &detail) || detail.Code != "invalid_configuration" {
		t.Fatalf("invalid configuration: %v", err)
	}
	if err := serveFrame(t, "model.route", nil, nil, answer); !errors.As(err, &detail) || detail.Code != "unsupported_method" {
		t.Fatalf("unsupported method: %v", err)
	}
}
