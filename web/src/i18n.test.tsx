import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { connect } from "./api";
import { App } from "./App";
import { duration, goDuration, reason, relative, until } from "./format";
import { getLang, list, rich, setLang, t, tn } from "./i18n";
import { fieldError } from "./settingsApi";

const NOW = Date.parse("2026-10-13T12:00:00Z");

beforeEach(() => setLang("zh-CN"));
afterEach(() => {
  cleanup();
  localStorage.clear();
});

describe("language", () => {
  it("starts in Simplified Chinese whatever the browser language, unless one was chosen", async () => {
    localStorage.clear();
    vi.resetModules();
    expect((await import("./i18n")).getLang()).toBe("zh-CN");
    localStorage.setItem("qr-lang", "en");
    vi.resetModules();
    expect((await import("./i18n")).getLang()).toBe("en");
    localStorage.setItem("qr-lang", "fr");
    vi.resetModules();
    expect((await import("./i18n")).getLang()).toBe("zh-CN");
  });

  it("switches the page and remembers the choice", async () => {
    render(<App />);
    await act(connect);
    expect(screen.getByRole("heading", { name: "需要管理密钥" })).toBeTruthy();
    expect(document.documentElement.lang).toBe("zh-CN");

    fireEvent.click(screen.getByRole("button", { name: "English" }));
    expect(screen.getByRole("heading", { name: "Management key required" })).toBeTruthy();
    expect(document.documentElement.lang).toBe("en");
    expect(localStorage.getItem("qr-lang")).toBe("en");

    fireEvent.click(screen.getByRole("button", { name: "中文" }));
    expect(getLang()).toBe("zh-CN");
    expect(screen.getByRole("heading", { name: "需要管理密钥" })).toBeTruthy();
  });
});

describe("t", () => {
  it("fills placeholders and falls back to English", () => {
    expect(t("{n} shown", { n: 3 })).toBe("显示 3 项");
    expect(t("Not translated {n}", { n: 3 })).toBe("Not translated 3");
  });

  it("separates equal English words by context", () => {
    expect(t("Rebound")).toBe("重新绑定");
    expect(t("Rebound @status")).toBe("已重新绑定");
    setLang("en");
    expect(t("Rebound @status")).toBe("Rebound");
  });

  it("uses the plural only in English", () => {
    expect(tn(1, "{n} account", "{n} accounts")).toBe("1 个账号");
    setLang("en");
    expect(tn(1, "{n} account", "{n} accounts")).toBe("1 account");
    expect(tn(2, "{n} account", "{n} accounts")).toBe("2 accounts");
  });

  it("places elements inside a sentence", () => {
    const { container } = render(<p>{rich("Type {phrase} to confirm", { phrase: <b>x</b> })}</p>);
    expect(container.innerHTML).toBe("<p>输入“<b>x</b>”以确认</p>");
  });
});

describe("Chinese formatting", () => {
  it("localizes durations and relative times", () => {
    expect(duration((2 * 86400 + 5 * 3600) * 1000)).toBe("2 天 5 小时");
    expect(relative("2026-10-13T15:20:00Z", NOW)).toBe("3 小时 20 分后");
    expect(relative("2026-10-13T11:56:00Z", NOW)).toBe("4 分钟前");
    expect(relative("2026-10-13T11:59:58Z", NOW)).toBe("刚刚");
    // Fresh data can be stamped slightly ahead of the interface clock.
    expect(relative("2026-10-13T12:00:02Z", NOW)).toBe("刚刚");
    expect(until("2026-10-13T12:00:02Z", NOW)).toBe("即将");
    expect(until("2026-10-13T15:20:00Z", NOW)).toBe("3 小时 20 分后");
    expect(goDuration("3h0m0s")).toBe("3 小时");
    expect(goDuration("1h30m0s")).toBe("1 小时 30 分");
  });

  it("localizes reason codes", () => {
    expect(reason("exhausted:model_weekly:opus_exhausted")).toBe("额度耗尽（Weekly Opus）");
    expect(reason("exhausted:five_hour_exhausted")).toBe("额度耗尽（5-hour）");
    expect(reason("auth_failed_401")).toBe("凭据被拒绝（401）");
    expect(reason("quota_unknown:no_long_window")).toBe("额度未知（缺少 Weekly 或 Monthly 窗口）");
    expect(reason("quota_reset_pending:weekly_reset_passed")).toBe("等待额度重置确认（Weekly）");
    expect(reason("weekly_awaiting_reset_evidence")).toBe("Weekly 额度等待重置确认");
    expect(reason("learned:removed")).toBe("凭据已移除（根据实际请求判定）");
  });

  it("localizes validation messages", () => {
    expect(fieldError("must be between poll_interval and 168h")).toBe("必须在 poll_interval 到 168h 之间");
    expect(fieldError("must be one of shadow, active")).toBe("必须为以下值之一：shadow, active");
    expect(fieldError("priority for an account must be between -1000 and 1000")).toBe("账号优先级必须在 -1000 到 1000 之间");
  });

  it("joins lists with the Chinese separator", () => {
    expect(list(["opus", "sonnet"])).toBe("opus、sonnet");
  });
});
