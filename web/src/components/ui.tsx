import { useEffect, useId, useRef, type ReactNode } from "react";
import { band, clampPct, pct, reason, relative, absolute, until, windowName } from "../format";
import { rich, t, tn } from "../i18n";
import type { Account, BurnEstimate, Provider, QuotaWindow } from "../types";
import { IconAlert, IconChevron, IconClose, IconInfo } from "./icons";

export function ProviderMark({ provider }: { provider: Provider }) {
  return (
    <span className={`pmark ${provider}`} aria-hidden="true">
      {provider === "claude" ? "C" : "X"}
    </span>
  );
}

export const providerName = (p: Provider) => (p === "claude" ? "Claude" : "Codex");

export function Pill({ tone, children, title }: { tone?: "good" | "warning" | "critical" | "info"; children: ReactNode; title?: string }) {
  return (
    <span className={`pill ${tone ?? ""}`} title={title}>
      {children}
    </span>
  );
}

/** Routing state of an account, always as text plus a colored dot. */
export function RoutingPill({ a }: { a: Account }) {
  if (!a.present) return <Pill title={t("Credential no longer listed by CPA")}>{t("Removed")}</Pill>;
  if (a.quota_state === "exhausted") return <Pill tone="critical" title={reason(a.routing_reason)}><span className="dot critical" />{t("Exhausted")}</Pill>;
  if (a.routing === "blocked") return <Pill tone="critical" title={reason(a.routing_reason)}><span className="dot critical" />{t("Blocked")}</Pill>;
  if (a.routing === "limited") return <Pill tone="warning" title={reason(a.routing_reason)}><span className="dot warning" />{limitedText(a)}</Pill>;
  return <Pill tone="good"><span className="dot good" />{t("Eligible")}</Pill>;
}

function limitedText(a: Account) {
  switch (a.quota_state) {
    case "stale":
      return t("Stale");
    case "unknown":
      return t("Unknown");
    case "reset_pending":
      return t("Reset pending");
  }
  if (a.routing_reason === "rate_limited") return t("Rate limited");
  if (a.routing_reason === "circuit_open") return t("Paused");
  return t("Limited");
}

/**
 * Horizontal meter of REMAINING capacity. Input windows always carry both
 * used and remaining percentages; this component only ever reads `remaining`.
 */
export function QuotaMeter({ w, label, now, compact }: { w: QuotaWindow | undefined; label: string; now: number; compact?: boolean }) {
  if (!w) {
    return (
      <div className="meter missing">
        <span className="meter-label">{label}</span>
        <span className="meter-value">—</span>
        <div className="meter-track" />
        {!compact && <span className="meter-sub">{t("Not reported")}</span>}
      </div>
    );
  }
  const remaining = clampPct(w.remaining_percent);
  const stale = w.stale || w.reset_passed;
  const tone = w.rejected ? "critical" : band(remaining);
  const sub = w.reset_passed
    ? t("Reset passed · awaiting data")
    : w.resets_at
      ? t("Resets {time}", { time: until(w.resets_at, now) })
      : remaining >= 100
        ? t("No usage this window")
        : t("Reset time not reported");
  const observed = { time: relative(w.observed_at, now) };
  const title = [
    t("{label}: {remaining} remaining ({used} used)", { label, remaining: pct(remaining), used: pct(w.used_percent) }),
    w.resets_at && t("resets {time}", { time: absolute(w.resets_at) }),
    w.source === "passive" ? t("from live traffic {time}", observed) : w.source === "reset" ? t("computed from the reset time {time}", observed) : t("from quota poll {time}", observed),
    w.stale && t("stale"),
  ].filter(Boolean).join(" · ");
  return (
    <div className={`meter ${tone} ${stale ? "stale" : ""}`} title={title}>
      <span className="meter-label">{label}</span>
      <span className="meter-value">{pct(remaining)}</span>
      <div
        className="meter-track"
        role="meter"
        aria-label={t("{label} remaining", { label })}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(remaining)}
        aria-valuetext={stale ? t("{value} remaining, data stale", { value: pct(remaining) }) : t("{value} remaining", { value: pct(remaining) })}
      >
        <div className="meter-fill" style={{ width: `${remaining}%` }} />
      </div>
      {!compact && <span className="meter-sub">{sub}</span>}
    </div>
  );
}

export function findWindow(a: Account, kind: QuotaWindow["kind"]): QuotaWindow | undefined {
  return (a.windows ?? []).find((w) => w.kind === kind);
}

export function longWindow(a: Account): QuotaWindow | undefined {
  return findWindow(a, "weekly") ?? findWindow(a, "monthly");
}

export function modelWindows(a: Account): QuotaWindow[] {
  return (a.windows ?? []).filter((w) => w.kind === "model_weekly");
}

export function BurnLine({ e, w, now }: { e: BurnEstimate | undefined; w: QuotaWindow; now: number }) {
  if (!e || e.status === "insufficient_data") {
    return (
      <div className="estimate faint">
        {e
          ? tn(e.samples, "Burn rate: not enough history yet ({n} sample, {minutes}m)", "Burn rate: not enough history yet ({n} samples, {minutes}m)", { minutes: e.span_minutes })
          : t("Burn rate: not enough history yet")}
      </div>
    );
  }
  if (e.status === "idle") {
    return (
      <div className="estimate">
        {e.unused_at_reset_percent !== undefined
          ? rich("Idle in the last hours · {percent} would go unused at reset", { percent: <b>{pct(e.unused_at_reset_percent)}</b> })
          : t("Idle in the last hours")}
        <span className="est-tag">{t("estimate")}</span>
      </div>
    );
  }
  const rate = <b>{t("{percent}/h", { percent: `${e.rate_percent_per_hour?.toFixed(1)}%` })}</b>;
  return (
    <div className="estimate">
      {e.depletes_before_reset
        ? rich("Burning {rate} · runs out {time}, before the {window} reset", { rate, time: <b>{until(e.depletes_at, now)}</b>, window: windowName(w.key) })
        : rich("Burning {rate} · lasts to reset with {percent} left", { rate, percent: <b>{pct(e.unused_at_reset_percent)}</b> })}
      <span className="est-tag">{t("estimate")}</span>
    </div>
  );
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="empty">
      <strong>{title}</strong>
      {children && <span>{children}</span>}
    </div>
  );
}

export function Banner({ tone, children }: { tone: "warning" | "critical" | "info"; children: ReactNode }) {
  return (
    <div className={`banner ${tone}`} role={tone === "critical" ? "alert" : "status"}>
      {tone === "info" ? <IconInfo /> : <IconAlert />}
      <div>{children}</div>
    </div>
  );
}

export function Switch({ checked, onChange, label }: { checked: boolean; onChange: (v: boolean) => void; label: string }) {
  return (
    <label className="switch">
      <input type="checkbox" role="switch" checked={checked} aria-label={label} onChange={(e) => onChange(e.target.checked)} />
      <span />
    </label>
  );
}

export function Seg<T extends string>({ value, options, onChange, label }: { value: T; options: { value: T; label: ReactNode }[]; onChange: (v: T) => void; label: string }) {
  return (
    <div className="seg" role="group" aria-label={label}>
      {options.map((o) => (
        <button key={o.value} type="button" aria-pressed={value === o.value} onClick={() => onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

export type SortDir = "asc" | "desc";
export function SortHeader({ label, k, sort, setSort, className }: { label: string; k: string; sort: { key: string; dir: SortDir }; setSort: (s: { key: string; dir: SortDir }) => void; className?: string }) {
  const active = sort.key === k;
  return (
    <th className={className} aria-sort={active ? (sort.dir === "asc" ? "ascending" : "descending") : "none"} scope="col">
      <button type="button" onClick={() => setSort({ key: k, dir: active && sort.dir === "asc" ? "desc" : "asc" })}>
        {label}
        {active && <IconChevron dir={sort.dir === "asc" ? "up" : "down"} />}
      </button>
    </th>
  );
}

/** Focus-trapping modal surface used by Drawer and Dialog. */
function useModal(onClose: () => void) {
  const ref = useRef<HTMLDivElement>(null);
  // Callers pass a new function on each render, which must not move the focus.
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  });
  useEffect(() => {
    const prev = document.activeElement as HTMLElement | null;
    const el = ref.current;
    const focusables = () => Array.from(el?.querySelectorAll<HTMLElement>('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])') ?? []).filter((x) => !x.hasAttribute("disabled"));
    (el?.querySelector<HTMLElement>("[data-autofocus]") ?? focusables()[0])?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        close.current();
      }
      if (e.key === "Tab") {
        const f = focusables();
        if (f.length === 0) return;
        const first = f[0], last = f[f.length - 1];
        if (e.shiftKey && document.activeElement === first) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault();
          first.focus();
        }
      }
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      prev?.focus?.();
    };
  }, []);
  return ref;
}

export function Drawer({ title, subtitle, wide, onClose, children }: { title: ReactNode; subtitle?: ReactNode; wide?: boolean; onClose: () => void; children: ReactNode }) {
  const ref = useModal(onClose);
  const id = useId();
  return (
    <>
      <div className="overlay" onClick={onClose} />
      <div className={`drawer ${wide ? "wide" : ""}`} role="dialog" aria-modal="true" aria-labelledby={id} ref={ref}>
        <div className="drawer-head">
          <div style={{ flex: 1, minWidth: 0 }}>
            <h2 id={id}>{title}</h2>
            {subtitle && <div className="muted" style={{ marginTop: 4, fontSize: 12 }}>{subtitle}</div>}
          </div>
          <button className="btn icon ghost" onClick={onClose} aria-label={t("Close")}>
            <IconClose />
          </button>
        </div>
        <div className="drawer-body">{children}</div>
      </div>
    </>
  );
}

export function Dialog({ title, onClose, children, actions }: { title: string; onClose: () => void; children: ReactNode; actions: ReactNode }) {
  const ref = useModal(onClose);
  const id = useId();
  return (
    <>
      <div className="overlay" onClick={onClose} />
      <div className="dialog" role="alertdialog" aria-modal="true" aria-labelledby={id} ref={ref}>
        <h2 id={id}>{title}</h2>
        {children}
        <div className="dialog-actions">{actions}</div>
      </div>
    </>
  );
}

export function Skeleton({ rows = 4 }: { rows?: number }) {
  return (
    <div className="panel-body" aria-busy="true" aria-label={t("Loading")}>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="skeleton" style={{ width: `${90 - i * 12}%`, margin: "10px 0" }} />
      ))}
    </div>
  );
}
