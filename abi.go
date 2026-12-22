package main

import "C"

import (
	"encoding/json"
	"errors"
	"sync/atomic"
	"unsafe"

	"github.com/kpatdev/quota-router/internal/plugin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	wire "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2/native"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

var (
	host    = &nativeHost{}
	runtime = &plugin.Runtime{Host: host}
)

func main() {}

//export cliproxy_plugin_init_v2
func cliproxy_plugin_init_v2(host, plugin unsafe.Pointer) C.int {
	return C.int(native.Init(host, plugin, serve, runtime.Shutdown))
}

// serve answers one ABI v2 call.
func serve(call *wire.Call) (*wire.Result, error) {
	if m := call.Method(); m == pluginabi.MethodPluginRegister || m == pluginabi.MethodPluginReconfigure {
		client := call.HostClient()
		host.client.Store(&client)
	}
	data, err := runtime.Handle(call.Method(), call)
	if err != nil {
		return nil, err
	}
	return &wire.Result{Data: data}, nil
}

// nativeHost calls back into CPA. The client stays valid after the call that
// delivered it, so background work can use it.
type nativeHost struct {
	client atomic.Pointer[wire.HostClient]
}

func (h *nativeHost) call(method string, request, result any) error {
	client := h.client.Load()
	if client == nil {
		return errors.New("host_unavailable")
	}
	if err := client.Do(method, request, result, false); err != nil {
		// The host's text may name files or accounts.
		return errors.New("host_callback_failed")
	}
	return nil
}

func (h *nativeHost) List() ([]pluginapi.HostAuthFileEntry, error) {
	var result struct {
		Files []pluginapi.HostAuthFileEntry `json:"files"`
	}
	err := h.call(pluginabi.MethodHostAuthList, struct{}{}, &result)
	return result.Files, err
}

func (h *nativeHost) Get(index string) (json.RawMessage, error) {
	var result pluginapi.HostAuthGetResponse
	err := h.call(pluginabi.MethodHostAuthGet, pluginapi.HostAuthGetRequest{AuthIndex: index}, &result)
	if err == nil && result.AuthIndex != index {
		return nil, errors.New("credential_identity_mismatch")
	}
	return result.JSON, err
}
