import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { connect, followCpa, forgetOwnKey, getConnection, request } from "./api";
import { App } from "./App";
import { CPA_STORAGE_KEY, OWN_STORAGE_KEY, ownKey, panelKey, setOwnKey } from "./cpaSession";
import { setLang } from "./i18n";
import { applySettings, requestRetry } from "./settingsApi";

// Written by obfuscateData() of CPA's panel (Cli-Proxy-API-Management-Center v1.29.9) on localhost:3000.
const WRITTEN_BY_CPA = "enc::v2::GE4aWREGClpDVkMRGUQ1BBEQSwAYGxEXBUhKAh8bDBMNDwoPGFVQUVxYTV9WV1JeUVcGAQxDBDkKAVsXQwQMXgNICRAQF9/c44rn10cBUQYKHwQKBxkePwISHx8AARAYCURCRQYRRQ8GFx0LEEIPUlMdCg==";

// Written by obfuscateData() of CPAMP v1.14.14 on localhost:3000. CPAMP 2.x writes the official format.
const WRITTEN_BY_CPAMP_1 = "enc::v2::GE4aWREGClpDVkMRGUQ1BBEQSwAYGxEXBUhKAh8bDBMNDwoPAghPXF9TQ0BKAhIaW1RVXVUNGCJICVBVWg1IEgRERhIcT5DGvNPhwEFZUBdIHhECEAQVNR0FQQsDHQdDVhwdBhFHHxJGVREfAEIeUFVIBA==";

function store(managementKey: string | undefined, { apiBase = window.location.origin, legacy = false } = {}) {
  const value = JSON.stringify({ state: { apiBase, managementKey, rememberPassword: managementKey !== undefined }, version: 0 });
  const mask = new TextEncoder().encode(`cli-proxy-api-webui::secure-storage|${window.location.host}${legacy ? `|${navigator.userAgent}` : ""}`);
  const bytes = new TextEncoder().encode(value).map((b, i) => b ^ mask[i % mask.length]);
  localStorage.setItem(CPA_STORAGE_KEY, `enc::v${legacy ? 1 : 2}::${btoa(String.fromCharCode(...bytes))}`);
}

/** Replays what the browser does when CPA's panel changes the shared storage. */
const announce = () => act(async () => void window.dispatchEvent(new StorageEvent("storage", { key: CPA_STORAGE_KEY })));

let calls: { path: string; key: string | undefined }[] = [];
function serve(status: number, body: unknown = {}) {
  calls = [];
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    const name = path.split("/").pop()!;
    calls.push({ path: name, key: (init.headers as Record<string, string>).Authorization });
    // Page data is not under test: leave those requests loading.
    if (status === 200 && name !== "settings") return new Promise<Response>(() => {});
    return new Response(JSON.stringify(body), { status });
  });
}

followCpa();
beforeEach(() => setLang("zh-CN"));
afterEach(async () => {
  cleanup();
  localStorage.clear();
  await connect(); // Without a remembered key this resets the shared connection state.
  vi.unstubAllGlobals();
});

describe("panelKey", () => {
  it("reads what CPA's panel writes", () => {
    expect(window.location.host).toBe("localhost:3000");
    localStorage.setItem(CPA_STORAGE_KEY, WRITTEN_BY_CPA);
    expect(panelKey()).toEqual({ key: "test-key-密钥" });
    localStorage.setItem(CPA_STORAGE_KEY, WRITTEN_BY_CPAMP_1);
    expect(panelKey()).toEqual({ key: "test-key-密钥" });
  });

  it("reads the format of older panels", () => {
    store("old-key", { legacy: true });
    expect(panelKey().key).toBe("old-key");
  });

  it("ignores a key that belongs to another CPA", () => {
    store("other-key", { apiBase: "http://other.example:8317" });
    expect(panelKey()).toEqual({ key: "", problem: "other_address", address: "http://other.example:8317" });
  });

  it("tells why there is no key", () => {
    expect(panelKey().problem).toBe("signed_out");
    store("ignored", { apiBase: "" });
    expect(panelKey()).toEqual({ key: "", problem: "signed_out" });
    store(undefined);
    expect(panelKey()).toEqual({ key: "", problem: "not_remembered" });
    localStorage.setItem(CPA_STORAGE_KEY, "enc::v2::%%%");
    expect(panelKey().problem).toBe("unreadable");
    localStorage.setItem(CPA_STORAGE_KEY, "enc::v2::AAAA");
    expect(panelKey().problem).toBe("unreadable");
  });
});

describe("connection", () => {
  it("signs in with the remembered key and asks for nothing", async () => {
    store("good");
    serve(200);
    render(<App />);
    await act(connect);
    expect(calls[0]).toEqual({ path: "settings", key: "Bearer good" });
    expect(getConnection().status).toBe("connected");
    expect(screen.getByRole("navigation", { name: "主导航" })).toBeTruthy();
    expect(document.querySelector("input[type=password]")).toBeNull();
  });

  it("sends nothing without a remembered key and asks for it", async () => {
    serve(200);
    render(<App />);
    await act(connect);
    expect(calls).toEqual([]);
    expect(screen.getByRole("heading", { name: "需要管理密钥" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "打开管理页面" }).getAttribute("href")).toBe("/management.html");
    expect(screen.getByLabelText("管理密钥").getAttribute("type")).toBe("password");
  });

  it.each([
    ["登录管理页面时未勾选“记住密码”（CPAMP 中为“记住凭证”），本面板无法读取其密钥。", undefined, undefined],
    ["管理页面连接的是其他地址（http://other.example:8317），其密钥不用于当前地址。", "key", "http://other.example:8317"],
  ])("explains: %s", async (text, key, apiBase) => {
    store(key, { apiBase });
    serve(200);
    render(<App />);
    await act(connect);
    expect(calls).toEqual([]);
    expect(screen.getByRole("alert").textContent).toBe(text);
  });

  const enter = async (key: string) => {
    fireEvent.change(screen.getByLabelText("管理密钥"), { target: { value: key } });
    await act(async () => void fireEvent.click(screen.getByRole("button", { name: "保存并打开" })));
  };

  it("remembers an entered key once CPA accepts it", async () => {
    serve(200);
    render(<App />);
    await act(connect);
    await enter(" my-key ");
    await waitFor(() => expect(getConnection().status).toBe("connected"));
    expect(calls[0]).toEqual({ path: "settings", key: "Bearer my-key" });
    expect(localStorage.getItem(OWN_STORAGE_KEY)).not.toContain("my-key");
    expect(ownKey()).toBe("my-key");

    // Reopening the page asks for nothing, even after a sign-out in CPA's panel.
    await act(connect);
    await announce();
    expect(getConnection().status).toBe("connected");
    expect(calls.filter((c) => c.path === "settings")).toHaveLength(2);

    await act(async () => forgetOwnKey());
    expect(localStorage.getItem(OWN_STORAGE_KEY)).toBeNull();
    expect(getConnection().status).toBe("failed");
  });

  it("does not remember a rejected key", async () => {
    serve(401, { error: "invalid management key" });
    render(<App />);
    await act(connect);
    await enter("typo");
    await waitFor(() => expect(screen.getByRole("alert").textContent).toBe("CPA 拒绝了管理密钥，密钥可能有误或已更换。"));
    expect(calls).toHaveLength(1);
    expect(ownKey()).toBe("");
  });

  it("falls back to the entered key when CPA rejects the panel's", async () => {
    store("stale");
    setOwnKey("good");
    calls = [];
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      const key = (init.headers as Record<string, string>).Authorization;
      calls.push({ path, key });
      return new Response("{}", { status: key === "Bearer good" ? 200 : 401 });
    });
    await connect();
    expect(getConnection().status).toBe("connected");
    await announce();
    expect(calls.map((c) => c.key)).toEqual(["Bearer stale", "Bearer good"]);
  });

  it("forgets an entered key that CPA no longer accepts", async () => {
    setOwnKey("old");
    serve(401, { error: "invalid management key" });
    await connect();
    expect(calls).toHaveLength(1);
    expect(ownKey()).toBe("");
  });

  it("tries a rejected key once, because CPA blocks an address after five failures", async () => {
    store("stale");
    serve(401, { error: "invalid management key" });
    render(<App />);
    await act(connect);
    await announce();
    expect(calls).toHaveLength(1);
    expect(screen.getByRole("alert").textContent).toContain("CPA 拒绝了管理密钥");
  });

  it("explains a blocked address", async () => {
    store("good");
    serve(403, { error: "IP banned due to too many failed attempts. Try again in 29m12s" });
    render(<App />);
    await act(connect);
    expect(screen.getByRole("alert").textContent).toBe("失败次数过多，CPA 已暂时禁止当前地址访问。请在 29 分钟 12 秒后重试。");
  });

  it("opens and closes with the sign-in in CPA's panel", async () => {
    serve(200);
    render(<App />);
    await act(connect);
    expect(getConnection().status).toBe("failed");

    store("good");
    await announce();
    await waitFor(() => expect(getConnection().status).toBe("connected"));

    localStorage.removeItem(CPA_STORAGE_KEY);
    await announce();
    expect(screen.getByRole("heading", { name: "需要管理密钥" })).toBeTruthy();
  });

  it("stops the pages when the key is rejected later", async () => {
    store("good");
    serve(200);
    await connect();
    serve(401, { error: "invalid management key" });
    await expect(request("/overview")).rejects.toThrow();
    expect(getConnection().status).toBe("failed");
  });
});

describe("CPA's configuration interface", () => {
  const section = { enabled: true, account_alias: { a: "Alice", b: "Bob" }, strategy: "balanced" };
  let sent: string[] = [];
  let written: unknown;
  function cpa(v0: number, v8: number) {
    sent = [];
    written = undefined;
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
      if (path.endsWith("/settings/validate")) return json({ valid: true, generation: "g2" });
      if (path.endsWith("/settings")) return json({ generation: "g2" });
      sent.push(`${init.method} ${path}`);
      const status = path.startsWith("/v0/") ? v0 : v8;
      if (status !== 200) return json({}, status);
      if (init.body) written = JSON.parse(init.body as string);
      return json(path.endsWith("request-retry") ? (path.startsWith("/v0/") ? { "request-retry": 3 } : 4) : section);
    });
  }

  it("uses the old endpoints while CPA has them", async () => {
    cpa(200, 200);
    expect(await requestRetry()).toBe(3);
    await applySettings({ account_alias: { a: "Alice" } });
    expect(sent).toEqual(["GET /v0/management/request-retry", "PATCH /v0/management/plugins/quota-pilot/config"]);
  });

  it("writes the whole section through v8 once they are retired, so that removed aliases go away", async () => {
    cpa(404, 200);
    expect(await requestRetry()).toBe(4);
    await applySettings({ account_alias: { a: "Alice" } });
    expect(sent.slice(-2)).toEqual(["GET /v8/management/config/plugins/configs/quota-pilot", "PUT /v8/management/config/plugins/configs/quota-pilot"]);
    expect(written).toEqual({ enabled: true, account_alias: { a: "Alice" }, strategy: "balanced" });
  });

  it("does not retry a refused change, and explains a missing interface", async () => {
    cpa(400, 200);
    await expect(applySettings({ strategy: "balanced" })).rejects.toThrow("请求失败");
    expect(sent).toHaveLength(1);
    cpa(404, 404);
    await expect(applySettings({ strategy: "balanced" })).rejects.toThrow("config.yaml");
  });
});
