import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { connect, followCpa, getConnection, request } from "./api";
import { App } from "./App";
import { CPA_STORAGE_KEY, cpaKey } from "./cpaSession";
import { setLang } from "./i18n";

// Written by obfuscateData() of CPA's panel (Cli-Proxy-API-Management-Center v1.29.9) on localhost:3000.
const WRITTEN_BY_CPA = "enc::v2::GE4aWREGClpDVkMRGUQ1BBEQSwAYGxEXBUhKAh8bDBMNDwoPGFVQUVxYTV9WV1JeUVcGAQxDBDkKAVsXQwQMXgNICRAQF9/c44rn10cBUQYKHwQKBxkePwISHx8AARAYCURCRQYRRQ8GFx0LEEIPUlMdCg==";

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

describe("cpaKey", () => {
  it("reads what CPA's panel writes", () => {
    expect(window.location.host).toBe("localhost:3000");
    localStorage.setItem(CPA_STORAGE_KEY, WRITTEN_BY_CPA);
    expect(cpaKey()).toBe("test-key-密钥");
  });

  it("reads the format of older panels", () => {
    store("old-key", { legacy: true });
    expect(cpaKey()).toBe("old-key");
  });

  it("ignores a key that belongs to another CPA", () => {
    store("other-key", { apiBase: "http://other.example:8317" });
    expect(cpaKey()).toBe("");
  });

  it("returns nothing when the key is not remembered or the entry is damaged", () => {
    expect(cpaKey()).toBe("");
    store(undefined);
    expect(cpaKey()).toBe("");
    localStorage.setItem(CPA_STORAGE_KEY, "enc::v2::%%%");
    expect(cpaKey()).toBe("");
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

  it("sends nothing without a remembered key and points to CPA", async () => {
    serve(200);
    render(<App />);
    await act(connect);
    expect(calls).toEqual([]);
    expect(screen.getByRole("heading", { name: "请先登录 CPA" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "打开 CPA 管理页面" }).getAttribute("href")).toBe("/management.html");
    expect(document.querySelector("input")).toBeNull();
  });

  it("tries a rejected key once, because CPA blocks an address after five failures", async () => {
    store("stale");
    serve(401, { error: "invalid management key" });
    render(<App />);
    await act(connect);
    await announce();
    expect(calls).toHaveLength(1);
    expect(screen.getByRole("alert").textContent).toContain("CPA 拒绝了已保存的管理密钥");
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
    expect(screen.getByRole("heading", { name: "请先登录 CPA" })).toBeTruthy();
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
