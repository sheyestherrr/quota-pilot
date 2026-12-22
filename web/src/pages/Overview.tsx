import { useMemo, useState } from "react";
import type { PageProps } from "../App";
import { request } from "../api";
import { AccountDrawer } from "../components/AccountDrawer";
import { AccountTable } from "../components/AccountTable";
import { IconStar } from "../components/icons";
import { Empty, Pill, ProviderMark, providerName, Skeleton } from "../components/ui";
import { absolute, duration, policyName, rankReason, reason, until } from "../format";
import { toast } from "../hooks";
import { errorText, getLang, list as joinList, rich, t, tn } from "../i18n";
import type { Account, NextUp, Overview, Provider } from "../types";

export function matches(a: Account, provider: string, search: string) {
  if (provider !== "all" && a.provider !== provider) return false;
  const q = search.trim().toLowerCase();
  if (!q) return true;
  return [a.alias, a.display, a.plan, a.id].some((v) => v?.toLowerCase().includes(q));
}

export async function refreshAccount(a: Account, after: () => void) {
  try {
    await request("/refresh", { method: "POST", body: { auth_id: a.id } });
    toast(t("Refreshing {account}…", { account: a.alias || a.display }));
    setTimeout(after, 1500);
  } catch (e) {
    toast(errorText(e), "critical");
  }
}

export function OverviewPage({ overview, reloadOverview, provider, search, now }: PageProps) {
  const [open, setOpen] = useState<string>();
  if (!overview) return <div className="panel"><Skeleton rows={6} /></div>;
  const ov = overview;
  const accounts = ov.accounts.filter((a) => matches(a, provider, search));
  const providers = (["claude", "codex"] as Provider[]).filter((p) => provider === "all" || provider === p);
  const opened = ov.accounts.find((a) => a.id === open);
  return (
    <>
      <Stats ov={ov} now={now} />
      <section className="split" aria-label={t("Next account for a new session")}>
        {providers.map((p) => (
          <NextPanel key={p} n={ov.next_up.find((x) => x.provider === p)} accounts={ov.accounts} now={now} />
        ))}
      </section>
      {providers.map((p) => {
        const list = accounts.filter((a) => a.provider === p);
        const s = ov.summary[p];
        return (
          <section className="panel" key={p} aria-labelledby={`group-${p}`}>
            <div className="group-head">
              <ProviderMark provider={p} />
              <h2 id={`group-${p}`}>{providerName(p)}</h2>
              <span className="faint num">{tn(s.total, "{n} account", "{n} accounts")}</span>
              <div className="counts">
                {s.eligible > 0 && <Pill tone="good">{t("{n} eligible", { n: s.eligible })}</Pill>}
                {s.limited + s.unknown > 0 && <Pill tone="warning">{t("{n} limited", { n: s.limited + s.unknown })}</Pill>}
                {s.exhausted > 0 && <Pill tone="critical">{t("{n} exhausted", { n: s.exhausted })}</Pill>}
                {s.blocked > 0 && <Pill tone="critical">{t("{n} blocked", { n: s.blocked })}</Pill>}
                {s.expiring_soon > 0 && <Pill tone="warning" title={t("Usable quota resets within 24 hours")}>{t("{n} expiring soon", { n: s.expiring_soon })}</Pill>}
              </div>
              <span style={{ marginLeft: "auto" }} className="faint num hide-sm">{tn(s.active_sessions, "{n} active session", "{n} active sessions")}</span>
            </div>
            {list.length === 0 ? (
              <Empty title={s.total === 0 ? t("No {provider} accounts", { provider: providerName(p) }) : t("No accounts match")}>
                {s.total === 0 ? t("Add {provider} OAuth credentials in CLIProxyAPI; they appear here within a few seconds.", { provider: providerName(p) }) : t("Clear the search to see all accounts.")}
              </Empty>
            ) : (
              <AccountTable regionLabel={t("{provider} accounts", { provider: providerName(p) })} accounts={list} now={now} onOpen={(a) => setOpen(a.id)} onRefresh={(a) => refreshAccount(a, reloadOverview)} selected={open} />
            )}
          </section>
        );
      })}
      {opened && <AccountDrawer a={opened} now={now} onClose={() => setOpen(undefined)} onChanged={reloadOverview} />}
    </>
  );
}

function Stats({ ov, now }: { ov: Overview; now: number }) {
  const next = ov.upcoming?.[0];
  const age = ov.last_refresh ? now - Date.parse(ov.last_refresh) : 0;
  const sessions = ov.summary.claude.active_sessions + ov.summary.codex.active_sessions;
  const healthy = !ov.plugin.worker_failed && ov.plugin.worker_running && ov.roster.ok;
  const tile = (p: Provider) => {
    const s = ov.summary[p];
    return (
      <div className="stat">
        <div className="stat-label"><ProviderMark provider={p} />{t("{provider} accounts", { provider: providerName(p) })}</div>
        <div className="stat-value">{s.total}<small>{t("{n} eligible", { n: s.eligible })}</small></div>
        <div className="stat-foot">
          {s.exhausted > 0 ? <span style={{ color: "var(--critical-text)" }}>{t("{n} exhausted", { n: s.exhausted })}</span> : t("none exhausted")}
          {s.blocked > 0 && <> · <span style={{ color: "var(--critical-text)" }}>{t("{n} blocked", { n: s.blocked })}</span></>}
        </div>
      </div>
    );
  };
  return (
    <section className="stats" aria-label={t("Summary")}>
      {tile("claude")}
      {tile("codex")}
      <div className="stat">
        <div className="stat-label">{t("Active sessions")}</div>
        <div className="stat-value">{sessions}<small>{t("bound")}</small></div>
        <div className="stat-foot">Claude {ov.summary.claude.active_sessions} · Codex {ov.summary.codex.active_sessions}</div>
      </div>
      <div className="stat">
        <div className="stat-label">{t("Next reset")}</div>
        <div className="stat-value">{next ? duration(Math.max(0, Date.parse(next.resets_at) - now)) : "—"}</div>
        <div className="stat-foot">{next ? `${next.account} · ${absolute(next.resets_at)}` : t("None in the next 24 hours")}</div>
      </div>
      <div className="stat">
        <div className="stat-label">{t("Last quota data")}</div>
        <div className="stat-value">{!ov.last_refresh ? "—" : age < 5000 ? t("now") : duration(age)}<small>{ov.last_refresh && age >= 5000 ? t("ago") : ""}</small></div>
        <div className="stat-foot">{ov.roster.ok ? t("Polling and live headers") : t("Credential list failed: {error}", { error: ov.roster.error })}</div>
      </div>
      <div className="stat">
        <div className="stat-label">{t("Routing")}</div>
        <div className="stat-value" style={{ fontSize: 16 }}>{policyName(ov.policy)}</div>
        <div className="stat-foot">
          <span className={`dot ${healthy ? "good" : "critical"}`} style={{ display: "inline-block", marginRight: 6 }} />
          {ov.mode === "active" ? t("Active") : t("Shadow")} · {healthy ? t("healthy") : t("degraded")} · {t("{n} routed", { n: ov.counters.routed })}
        </div>
      </div>
    </section>
  );
}

function NextPanel({ n, accounts, now }: { n: NextUp | undefined; accounts: Account[]; now: number }) {
  const byId = useMemo(() => new Map(accounts.map((a) => [a.id, a])), [accounts]);
  if (!n) return null;
  const top = n.auth_id ? byId.get(n.auth_id) : undefined;
  const ranked = (n.ranked ?? []).slice(1, 4);
  const name = (id: string) => {
    const a = byId.get(id);
    return a ? a.alias || a.display : id;
  };
  const skipped = n.skipped ?? [];
  const skippedText = joinList(skipped.slice(0, 3).map((s) => t("{account} ({reason})", { account: name(s.auth_id), reason: getLang() === "en" ? reason(s.reason).toLowerCase() : reason(s.reason) })));
  return (
    <div className="panel">
      <div className="panel-head">
        <ProviderMark provider={n.provider} />
        <h2>{t("Next {provider} session", { provider: providerName(n.provider) })}</h2>
        <span className="sub">{policyName(n.policy)}{n.model ? ` · ${n.model}` : ""}</span>
      </div>
      <div className="panel-body next">
        {top ? (
          <>
            <div className="next-top">
              <span className="star"><IconStar /></span>
              <span className="next-name">{top.alias || top.display}</span>
              {top.plan && <Pill>{top.plan}</Pill>}
              {n.fallback && <Pill tone="warning">{t("fallback")}</Pill>}
            </div>
            <div className="next-reason">{n.fallback ? rankReason(n.reason) : capitalize(rankReason(n.ranked?.[0]?.reason ?? n.reason))}</div>
          </>
        ) : (
          <div className="next-reason">
            {rich("{decision}. {reason}.", { decision: <strong style={{ color: "var(--text)" }}>{t("CLIProxyAPI decides")}</strong>, reason: rankReason(n.reason) })}
          </div>
        )}
        {ranked.length > 0 && (
          <ol className="rank-list" start={2} aria-label={t("Runners-up")}>
            {ranked.map((r, i) => (
              <li key={r.auth_id}>
                <span className="n">{i + 2}</span>
                <span className="r">{rich("{account} — {reason}", { account: <span style={{ color: "var(--text)" }}>{name(r.auth_id)}</span>, reason: rankReason(r.reason) })}</span>
                <span />
              </li>
            ))}
          </ol>
        )}
        {skipped.length > 0 && (
          <div className="faint" style={{ fontSize: 12 }}>
            {skipped.length > 3
              ? t("Not considered: {accounts} and {n} more", { accounts: skippedText, n: skipped.length - 3 })
              : t("Not considered: {accounts}", { accounts: skippedText })}
          </div>
        )}
        {top?.next_reset && <div className="faint" style={{ fontSize: 12 }}>{t("Applies to new sessions only. Usable quota on this account resets {time}.", { time: until(top.next_reset, now) })}</div>}
      </div>
    </div>
  );
}

function capitalize(s: string) {
  return s ? s.charAt(0).toUpperCase() + s.slice(1) : s;
}
