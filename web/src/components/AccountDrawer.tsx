import { useState } from "react";
import { ApiError, request } from "../api";
import { absolute, label, pct, reason, relative, until, windowLabel } from "../format";
import { toast } from "../hooks";
import { errorText, getLang, list, msg, t } from "../i18n";
import { applySettings, fieldError } from "../settingsApi";
import type { Account, Settings } from "../types";
import { IconRefresh } from "./icons";
import { BurnLine, Drawer, ProviderMark, providerName, QuotaMeter, RoutingPill } from "./ui";

export function AccountDrawer({ a, now, onClose, onChanged }: { a: Account; now: number; onClose: () => void; onChanged: () => void }) {
  const [alias, setAlias] = useState(a.alias ?? "");
  const [priority, setPriority] = useState(String(a.plugin_priority));
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState("");
  const h = a.health;
  const windows = a.windows ?? [];

  async function save() {
    setSaving(true);
    setErr("");
    try {
      const s = await request<Settings>("/settings");
      const aliases = { ...((s.config.account_alias as Record<string, string>) ?? {}) };
      const prios = { ...((s.config.account_priority as Record<string, number>) ?? {}) };
      const trimmed = alias.trim();
      if (trimmed) aliases[a.id] = trimmed;
      else delete aliases[a.id];
      const p = Number(priority);
      if (!Number.isInteger(p)) throw new ApiError(0, "invalid", msg("Priority must be a whole number."));
      if (p !== 0) prios[a.id] = p;
      else delete prios[a.id];
      const v = await applySettings({ account_alias: aliases, account_priority: prios });
      if (!v.valid) {
        setErr((v.errors ?? []).map((e) => fieldError(e.message)).join("; "));
        return;
      }
      toast(t("Account settings saved to config.yaml"));
      onChanged();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  }

  async function refresh() {
    try {
      await request("/refresh", { method: "POST", body: { auth_id: a.id } });
      toast(t("Quota refresh scheduled"));
      setTimeout(onChanged, 1500);
    } catch (e) {
      toast(errorText(e), "critical");
    }
  }

  return (
    <Drawer
      onClose={onClose}
      title={
        <span style={{ display: "inline-flex", alignItems: "center", gap: 8 }}>
          <ProviderMark provider={a.provider} />
          {label(a)}
        </span>
      }
      subtitle={
        <>
          {providerName(a.provider)}
          {a.plan ? ` · ${a.plan}` : ""} · <RoutingPill a={a} />
        </>
      }
    >
      <section>
        <h3 className="section-title">{t("Quota windows")}</h3>
        {windows.length === 0 ? (
          <div className="muted">{a.poll_error ? t("No quota data yet. Last poll failed: {error}.", { error: a.poll_error }) : t("No quota data yet. The first poll runs shortly after CPA lists the account.")}</div>
        ) : (
          <div className="windows">
            {windows.map((w) => (
              <div className="window-card" key={w.key}>
                <QuotaMeter w={w} label={windowLabel(w)} now={now} />
                <div className="faint" style={{ fontSize: 11.5 }}>
                  {t("{percent} used", { percent: pct(w.used_percent) })} · {w.resets_at ? absolute(w.resets_at) : t("no reset reported")}
                  <br />
                  {w.source === "passive" ? t("From live response headers {time}", { time: relative(w.observed_at, now) }) : w.source === "reset" ? t("Computed from the reset time {time}", { time: relative(w.observed_at, now) }) : t("From quota endpoint {time}", { time: relative(w.observed_at, now) })}
                  {w.stale && <span style={{ color: "var(--warning-text)" }}> · {t("stale")}</span>}
                </div>
                <BurnLine e={a.burn?.[w.key]} w={w} now={now} />
              </div>
            ))}
          </div>
        )}
      </section>

      <section>
        <h3 className="section-title">{t("Routing")}</h3>
        <dl className="kv">
          <dt>{t("Status")}</dt>
          <dd>{a.routing === "eligible" ? t("Eligible for new sessions") : reason(a.routing_reason) || t(a.routing)}</dd>
          <dt>{t("Quota state")}</dt>
          <dd>{t(a.quota_state.replace("_", " "))} <span className="faint">{t("({text})", { text: reason(a.quota_reason) || a.quota_reason })}</span></dd>
          <dt>{t("New-session rank")}</dt>
          <dd>{!a.rank ? t("Not ranked") : a.preferred ? t("#{n} · next new session goes here", { n: a.rank }) : t("#{n}", { n: a.rank })}</dd>
          <dt>{t("Bound sessions")}</dt>
          <dd className="num">{a.active_sessions}</dd>
          <dt>{t("CPA priority")}</dt>
          <dd className="num">{a.host_priority}</dd>
          <dt>{t("CPA status")}</dt>
          <dd>{a.disabled ? t("disabled") : t(a.host_status || "active")}{a.unavailable ? ` · ${t("cooling down in CPA")}` : ""}{a.host_message ? ` · ${a.host_message}` : ""}</dd>
        </dl>
      </section>

      <section>
        <h3 className="section-title">{t("Health")}</h3>
        <dl className="kv">
          <dt>{t("Last success")}</dt>
          <dd>{relative(h.last_success_at, now)}</dd>
          <dt>{t("Last failure")}</dt>
          <dd>{h.last_failure_at ? `${relative(h.last_failure_at, now)} · ${h.last_failure_status ? `HTTP ${h.last_failure_status}` : t("no HTTP response")}` : "—"}</dd>
          {h.auth_failed && (<><dt>{t("Login")}</dt><dd style={{ color: "var(--critical-text)" }}>{t("Rejected by provider; re-login in CPA")}</dd></>)}
          {h.auth_suspect && (<><dt>{t("Quota endpoint")}</dt><dd style={{ color: "var(--warning-text)" }}>{t("Rejected the token (traffic may still work)")}</dd></>)}
          {h.rate_limited_until && (<><dt>{t("Rate limited")}</dt><dd>{t("until {time}", { time: absolute(h.rate_limited_until) })}</dd></>)}
          {h.circuit_open_until && (<><dt>{t("Paused")}</dt><dd>{t("after repeated errors, until {time}", { time: absolute(h.circuit_open_until) })}</dd></>)}
          {h.blocked_models && h.blocked_models.length > 0 && (<><dt>{t("Unavailable models")}</dt><dd>{list(h.blocked_models)}</dd></>)}
        </dl>
      </section>

      <section>
        <h3 className="section-title">{t("Polling")}</h3>
        <dl className="kv">
          <dt>{t("Last quota poll")}</dt>
          <dd>{a.last_refresh_at ? `${relative(a.last_refresh_at, now)}${getLang() === "en" ? " " : ""}${t("({text})", { text: absolute(a.last_refresh_at) })}` : t("never succeeded")}</dd>
          <dt>{t("Last live observation")}</dt>
          <dd>{relative(a.last_observed_at, now)}</dd>
          <dt>{t("Next poll")}</dt>
          <dd>{a.next_poll_at ? until(a.next_poll_at, now) : a.poll_not_needed ? t("not needed (quota comes from response headers)") : t("not polled (custom endpoint, runtime-only, or disabled)")}</dd>
          {a.poll_error && (<><dt>{t("Last poll error")}</dt><dd className="mono">{a.poll_error}</dd></>)}
          <dt>{t("Credential ID")}</dt>
          <dd className="mono">{a.id}</dd>
        </dl>
        <div style={{ marginTop: 10 }}>
          <button className="btn sm" onClick={refresh}>
            <IconRefresh /> {t("Refresh quota now")}
          </button>
        </div>
      </section>

      <section>
        <h3 className="section-title">{t("Display and priority")}</h3>
        <div style={{ display: "grid", gridTemplateColumns: "1fr 120px", gap: 10 }}>
          <div className="field">
            <label htmlFor="alias">{t("Alias")}</label>
            <input id="alias" className="input" value={alias} maxLength={40} placeholder={a.display} onChange={(e) => setAlias(e.target.value)} />
          </div>
          <div className="field">
            <label htmlFor="prio">{t("Plugin priority")}</label>
            <input id="prio" className="input num" inputMode="numeric" value={priority} onChange={(e) => setPriority(e.target.value)} />
          </div>
        </div>
        <p className="hint">{t("Aliases are shown instead of the redacted file name. Plugin priority applies only with the manual-priority policy, after CPA's own priority tiers. Saving writes to CPA's config.yaml.")}</p>
        {err && <div className="error-text" role="alert">{t(err)}</div>}
        <div>
          <button className="btn primary sm" onClick={save} disabled={saving}>{saving ? t("Saving…") : t("Save")}</button>
        </div>
      </section>
    </Drawer>
  );
}
