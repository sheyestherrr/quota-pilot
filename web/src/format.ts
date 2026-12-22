// Formatting helpers for the current language; tested in format.test.ts.
import { getLang, locale, t } from "./i18n";
import type { QuotaWindow } from "./types";

export function clampPct(v: number | undefined | null): number {
  if (v === undefined || v === null || Number.isNaN(v)) return 0;
  return Math.max(0, Math.min(100, v));
}

export function pct(v: number | undefined | null): string {
  if (v === undefined || v === null || Number.isNaN(v)) return "—";
  const c = clampPct(v);
  return `${c < 10 && c > 0 && c % 1 !== 0 ? c.toFixed(1) : Math.round(c)}%`;
}

/** Status band for remaining capacity. */
export function band(remaining: number): "good" | "warning" | "critical" {
  if (remaining <= 10) return "critical";
  if (remaining <= 35) return "warning";
  return "good";
}

const zhUnits: Record<string, string> = { d: "天", h: "小时", m: "分钟", s: "秒" };

/** Localizes the units of a duration such as "3h 20m"; minutes after hours take the short form. */
function units(text: string): string {
  if (getLang() === "en") return text;
  return text.replace(/(\d+)([dhms]) ?/g, (_, n, u) => `${n} ${zhUnits[u]} `).trim().replace(/(小时 \d+) 分钟/, "$1 分");
}

export function duration(ms: number): string {
  const neg = ms < 0;
  let s = Math.round(Math.abs(ms) / 1000);
  const d = Math.floor(s / 86400);
  s -= d * 86400;
  const h = Math.floor(s / 3600);
  s -= h * 3600;
  const m = Math.floor(s / 60);
  s -= m * 60;
  let out: string;
  if (d > 0) out = `${d}d ${h}h`;
  else if (h > 0) out = `${h}h ${m}m`;
  else if (m > 0) out = `${m}m`;
  else out = `${s}s`;
  return units(neg ? `-${out}` : out);
}

/** "in 3h 20m" / "4m ago". */
export function relative(iso: string | undefined | null, now: number, near = t("now")): string {
  if (!iso) return "—";
  const at = Date.parse(iso);
  if (Number.isNaN(at)) return "—";
  const diff = at - now;
  if (Math.abs(diff) < 5000) return near;
  return diff > 0 ? t("in {duration}", { duration: duration(diff) }) : t("{duration} ago", { duration: duration(-diff) });
}

/**
 * relative() for upcoming events. Fresh data can be stamped slightly ahead of the
 * shared clock, so the sign of a small difference does not tell past from future.
 */
export function until(iso: string | undefined | null, now: number): string {
  return relative(iso, now, t("now @future"));
}

const formats = new Map<string, Intl.DateTimeFormat>();
function dateTime(at: number, options: Intl.DateTimeFormatOptions): string {
  const key = locale() + JSON.stringify(options);
  let f = formats.get(key);
  if (!f) formats.set(key, (f = new Intl.DateTimeFormat(locale(), options)));
  return f.format(at);
}

export function absolute(iso: string | undefined | null): string {
  if (!iso) return "—";
  const at = Date.parse(iso);
  return Number.isNaN(at) ? "—" : dateTime(at, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

export function clock(iso: string | undefined | null): string {
  if (!iso) return "—";
  const at = Date.parse(iso);
  return Number.isNaN(at) ? "—" : dateTime(at, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

export function compact(n: number | undefined | null): string {
  if (n === undefined || n === null) return "—";
  const a = Math.abs(n);
  if (a >= 1e9) return `${(n / 1e9).toFixed(1)}B`;
  if (a >= 1e6) return `${(n / 1e6).toFixed(1)}M`;
  if (a >= 1e4) return `${Math.round(n / 1e3)}k`;
  if (a >= 1e3) return `${(n / 1e3).toFixed(1)}k`;
  return String(n);
}

export const reasons: Record<string, string> = {
  quota_unknown: "No quota data yet",
  disabled: "Disabled in CPA",
  cooldown_stale: "Fresh quota is available, but the CPA cooldown remains. Clear the cooldown in CPA",
  rate_limited: "Rate limited (temporary)",
  circuit_open: "Repeated errors; paused briefly",
  awaiting_reset_verification: "Reset passed; waiting for fresh data",
  quota_auth_suspect: "Quota endpoint rejected the token",
  not_offered: "Not offered by CPA (cooldown or already tried)",
  removed: "Credential removed",
  no_trustworthy_quota: "No fresh quota; CPA chose",
  provider_not_supported: "Provider not handled",
  mixed_provider_candidates: "Mixed providers; CPA chose",
  affinity_disabled: "Affinity disabled",
};

/** Human text for router reason codes such as "exhausted:weekly_exhausted". */
export function reason(code: string | undefined | null): string {
  if (!code) return "";
  if (reasons[code]) return t(reasons[code]);
  const [head, tail] = splitOnce(code, ":");
  switch (head) {
    case "exhausted":
      return t("Exhausted ({window})", { window: windowName(tail.replace(/_exhausted$/, "")) });
    case "auth_failed_401":
    case "auth_failed_403":
      return t("Login rejected ({status})", { status: head.slice(-3) });
    case "model_unavailable":
      return tail ? t("{model} unavailable on this account", { model: cap(tail) }) : t("Model unavailable on this account");
    case "low_headroom":
      return t("Only {percent}% left; below the new-session minimum", { percent: tail });
    case "learned":
      return t("{reason} (from observed traffic)", { reason: reason(tail) });
    case "bound_unusable_no_alternative":
      return t("Bound account unusable and no alternative: {reason}", { reason: reason(tail) });
  }
  if (head.startsWith("auth_failed")) return t("Login rejected");
  if (head.startsWith("quota_")) {
    const state = t(`Quota ${head.slice(6).replace("_", " ")}`);
    return tail ? t("{state} ({detail})", { state, detail: windowName(tail.replace(/_(stale|reset_passed)$/, "")) }) : state;
  }
  const window = code.match(/^(.+)_(exhausted|stale|reset_passed|awaiting_reset_evidence)$/);
  if (window) return t(`{window} ${window[2].replace(/_/g, " ")}`, { window: windowName(window[1]) });
  return t(code.replace(/_/g, " "));
}

/** Localizes ranking text built by rank() in internal/router/pick.go. */
export function rankReason(text: string): string {
  if (getLang() === "en") return text;
  let m = text.match(/^priority (-?\d+); (.+)$/);
  if (m) return t("priority {n}; {rest}", { n: m[1], rest: rankReason(m[2]) });
  m = text.match(/^5h at (\d+)% \(over (\d+)% soft limit\); (.+)$/);
  if (m) return t("5h at {used}% (over {limit}% soft limit); {rest}", { used: m[1], limit: m[2], rest: rankReason(m[3]) });
  m = text.match(/^pressure ([\d.]+) \((\d+)% left, (.+)\)$/);
  if (m) return t("pressure {score} ({percent}% left, {reset})", { score: m[1], percent: m[2], reset: rankReason(m[3]) });
  m = text.match(/^(.+), (\d+)% left$/);
  if (m) return t("{reset}, {percent}% left", { reset: rankReason(m[1]), percent: m[2] });
  m = text.match(/^(?:(\w+) )?(weekly|monthly) resets in ([\ddhm ]+)$/);
  if (m) return t("{window} resets in {duration}", { window: windowName(m[1] ? `model_weekly:${m[1]}` : m[2]), duration: units(m[3]) });
  return t(text);
}

function splitOnce(s: string, sep: string): [string, string] {
  const i = s.indexOf(sep);
  return i < 0 ? [s, ""] : [s.slice(0, i), s.slice(i + 1)];
}

function cap(s: string) {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

export function windowName(key: string): string {
  if (key === "five_hour") return t("5-hour");
  if (key === "weekly") return t("weekly");
  if (key === "monthly") return t("monthly");
  if (key.startsWith("model_weekly:")) return t("weekly {family}", { family: cap(key.slice(13)) });
  return t(key.replace(/_/g, " "));
}

/** Display label of a quota window; the API sends it in English. */
export function windowLabel(w: QuotaWindow): string {
  return w.family ? t("Weekly {family}", { family: cap(w.family) }) : t(w.label);
}

export const outcomeLabel: Record<string, string> = {
  affinity: "Affinity",
  inherited: "Inherited",
  new_session: "New session",
  no_session: "No session",
  failover: "Failover",
  rebind: "Rebound",
  host_pinned: "Host pinned",
  delegated: "Delegated",
};

export const policyLabel: Record<string, string> = {
  reset_first: "Reset-first",
  quota_pressure: "Quota pressure",
  balanced: "Balanced",
  manual_priority: "Manual priority",
};

export const outcomeName = (outcome: string) => t(outcomeLabel[outcome] ?? outcome);
export const policyName = (policy: string) => t(policyLabel[policy] ?? policy);

export function label(a: { alias?: string; display: string }): string {
  return a.alias || a.display;
}

/** "3h0m0s" (Go duration) → "3h". */
export function goDuration(d: string | undefined): string {
  if (!d) return "—";
  return units(d.replace(/(\d)h0m0s$/, "$1h").replace(/(\d)m0s$/, "$1m").replace(/^0s$/, "0s"));
}
