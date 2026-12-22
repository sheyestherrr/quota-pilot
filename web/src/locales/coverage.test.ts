import { beforeAll, describe, expect, it } from "vitest";
import settings from "../../../internal/config/zh-CN.json";
import { outcomeLabel, policyLabel, rankReason, reason, reasons } from "../format";
import { setLang } from "../i18n";
import { fieldError } from "../settingsApi";
import { zh } from "./zh-CN";

const code = import.meta.glob(["../**/*.{ts,tsx}", "!../**/*.test.*", "!../i18n.ts", "!./zh-CN.ts"], { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const go = import.meta.glob("../../../internal/{mgmt/mgmt,config/config,router/pick,router/views}.go", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const goFile = (name: string) => Object.entries(go).find(([p]) => p.endsWith(name))![1];

const STR = String.raw`"((?:[^"\\]|\\.)*)"`;
const all = (text: string, pattern: string) => [...text.matchAll(new RegExp(pattern, "g"))].map((m) => JSON.parse(`"${m[1]}"`) as string);
const chinese = /[\u4e00-\u9fff]/;

// Texts in the dashboard code.
const literals = Object.values(code).flatMap((text) => [...all(text, String.raw`\b(?:t|rich|msg)\(\s*${STR}`), ...all(text, String.raw`\btn\([^"]*"(?:[^"\\]|\\.)*",\s*${STR}`)]);
const tables = [reasons, outcomeLabel, policyLabel].flatMap((x) => Object.values(x));
// Texts composed from, or sent as, short codes by the management API.
const codes = [
  "ready", "exhausted", "reset pending", "stale", "unknown", "eligible", "limited", "blocked", "removed",
  "active", "pending", "refreshing", "error", "disabled", "main", "subagent", "fork",
  "Quota ready", "Quota stale", "Quota unknown", "Quota reset pending",
  "{window} exhausted", "{window} stale", "{window} reset passed", "{window} awaiting reset evidence",
  "fresh", "no quota data", "no long window", "credential no longer listed by CPA", "no reset reported",
];
// Sentences sent by the management API.
const mgmt = goFile("mgmt.go");
const views = goFile("views.go");
const sentences = [
  ...all(mgmt, String.raw`problem\(http\.\w+, "\w+", ${STR}\)`),
  'Clearing more than one session requires confirm: "clear sessions".',
  ...all(mgmt, String.raw`eff = ${STR}`),
  ...all(mgmt.slice(mgmt.indexOf("func shareBasis")), String.raw`return "(ca[^"]*)"`),
  ...all(views, String.raw`n\.Reason = ${STR}`),
  ...all(views.slice(views.indexOf("func windowLabel")), String.raw`return "([^"]+)"`).filter((s) => s !== "Weekly "),
];
const config = goFile("config.go");
const validation = [...all(config, String.raw`add\([^"\n]*(?:"\w+", )?${STR}`), ...all(config, String.raw`Message: ${STR}`)].filter((s) => s.includes(" "));

beforeAll(() => setLang("zh-CN"));

describe("Simplified Chinese dictionary", () => {
  it("covers every text in the dashboard", () => {
    expect(literals.length).toBeGreaterThan(250);
    expect([...literals, ...tables, ...codes].filter((s) => !(s in zh))).toEqual([]);
  });

  it("covers every message of the management API", () => {
    expect(sentences.length).toBeGreaterThan(18);
    expect(sentences.filter((s) => !(s in zh))).toEqual([]);
    expect(validation.length).toBeGreaterThan(15);
    expect(validation.filter((s) => !chinese.test(fieldError(s)))).toEqual([]);
  });

  it("has no unused entries", () => {
    const used = new Set([...literals, ...tables, ...codes, ...sentences, ...validation, ...Object.keys(settings)]);
    expect(Object.keys(zh).filter((s) => !used.has(s))).toEqual([]);
  });

  it("keeps the placeholders of the English text", () => {
    const names = (s: string) => (s.match(/\{\w+\}/g) ?? []).sort().join();
    expect(Object.entries(zh).filter(([en, text]) => names(en) !== names(text) || !text)).toEqual([]);
  });
});

describe("ranking reasons", () => {
  it("matches the formats the router builds", () => {
    const pick = goFile("pick.go");
    const rank = pick.slice(pick.indexOf(") rank("), pick.indexOf("func windowName"));
    // When this fails, update rankReason() in format.ts together with the list.
    expect([...new Set([...all(rank, String.raw`Sprintf\(${STR}`), ...all(rank, String.raw`resetText := ${STR}`)])].sort()).toEqual([
      "%s resets in %s",
      "%s, %.0f%% left",
      "5h at %.0f%% (over %.0f%% soft limit); %s",
      "no reset reported",
      "pressure %.2f (%.0f%% left, %s)",
      "priority %d; %s",
    ]);
  });

  it("translates each format", () => {
    expect(rankReason("weekly resets in 2d 3h, 40% left")).toBe("Weekly 额度 2 天 3 小时后重置，剩余 40%");
    expect(rankReason("opus weekly resets in 5m, 40% left")).toBe("Weekly Opus 额度 5 分钟后重置，剩余 40%");
    expect(rankReason("no reset reported, 100% left")).toBe("未返回重置时间，剩余 100%");
    expect(rankReason("pressure 1.25 (40% left, monthly resets in 3h 4m)")).toBe("额度压力 1.25（剩余 40%，Monthly 额度 3 小时 4 分后重置）");
    expect(rankReason("priority -3; 5h at 90% (over 85% soft limit); weekly resets in 2d 3h")).toBe("优先级 -3；5-hour 额度已用 90%（超过软上限 85%）；Weekly 额度 2 天 3 小时后重置");
  });

  it("shows text it does not know unchanged", () => {
    expect(rankReason("some future reason")).toBe("some future reason");
    expect(reason("some_future_code")).toBe("some future code");
  });
});
