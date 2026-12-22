import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { setLang } from "./i18n";
import { ActivityPage } from "./pages/Activity";
import { retryNotice } from "./pages/Settings";

beforeEach(() => setLang("zh-CN"));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("retry notice in settings", () => {
  const settings = (limit: number) => ({ config: { network_retries: 2 }, network_retry_limit: limit });

  it("warns when CPA allows fewer retries than configured", () => {
    expect(retryNotice(2, settings(2), 0)).toContain("CPA 的 request-retry 为 0，小于此值");
    expect(retryNotice(4, settings(2), 3)).toContain("请在 CPA 配置中将 request-retry 设为 4 或更大的值");
  });

  it("reports a limit learned from CPA", () => {
    expect(retryNotice(2, settings(1), 3)).toContain("当前最多重试 1 次");
  });

  it("stays silent when retries work, are off, or CPA's value is unknown", () => {
    expect(retryNotice(2, settings(2), 3)).toBeUndefined();
    expect(retryNotice(0, settings(2), 0)).toBeUndefined();
    expect(retryNotice(2, settings(2))).toBeUndefined();
  });
});

describe("retries in the activity list", () => {
  it("numbers retries and names network errors instead of HTTP 0", async () => {
    const at = new Date().toISOString();
    const decision = (id: number, retry: number | undefined, result: object) => ({
      id, at, provider: "claude", model: "m", stream: true, mode: "active", policy: "reset_first", session: "abcdefgh", outcome: "affinity",
      auth_id: "a", applied: true, affinity_overrode_ranking: false, retry, ranked: [], skipped: [], result: { at, auth_id: "a", ...result },
    });
    vi.stubGlobal("fetch", async () => new Response(JSON.stringify({
      now: at,
      labels: { a: "Work" },
      decisions: [
        decision(3, 1, { status: 200, failed: false }),
        decision(2, undefined, { status: 0, failed: true, network: true }),
        decision(1, undefined, { status: 503, failed: true }),
      ],
    })));
    render(<ActivityPage provider="all" search="" now={Date.now()} {...({} as object)} reloadOverview={async () => undefined} overview={undefined as never} />);
    const rows = (await screen.findAllByRole("row")).slice(1).map((r) => r.textContent ?? "");
    expect(rows[0]).toContain("第 1 次重试");
    expect(rows[1]).toContain("网络错误");
    expect(rows[1]).not.toContain("HTTP 0");
    expect(rows[2]).toContain("HTTP 503");
    expect(rows[1] + rows[2]).not.toContain("次重试");
  });
});
