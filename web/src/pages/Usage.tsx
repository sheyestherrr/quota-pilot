import { useState } from "react";
import type { PageProps } from "../App";
import { TimeChart } from "../components/Chart";
import { Empty, ProviderMark, providerName, Seg, Skeleton } from "../components/ui";
import { compact, goDuration, pct } from "../format";
import { usePoll } from "../hooks";
import { t } from "../i18n";
import type { Counts, Provider, Usage } from "../types";

type Range = "6h" | "24h" | "7d";

export function UsagePage({ now: _now }: PageProps) {
  const [range, setRange] = useState<Range>("24h");
  const [provider, setProvider] = useState<Provider>("claude");
  const q = usePoll<Usage>(`/usage?range=${range}`, 30000);
  const u = q.data;
  return (
    <>
      <div style={{ display: "flex", gap: 10, flexWrap: "wrap", alignItems: "center" }}>
        <Seg label={t("Provider")} value={provider} onChange={setProvider} options={[
          { value: "claude", label: <><ProviderMark provider="claude" />Claude</> },
          { value: "codex", label: <><ProviderMark provider="codex" />Codex</> },
        ]} />
        <Seg label={t("Time range")} value={range} onChange={setRange} options={[
          { value: "6h", label: t("6 hours") },
          { value: "24h", label: t("24 hours") },
          { value: "7d", label: t("7 days") },
        ]} />
        <span className="faint" style={{ fontSize: 12 }}>{t("Only metrics CLIProxyAPI reports per upstream attempt. Token counts are not converted to cost.")}</span>
      </div>
      {!u ? (
        <div className="panel"><Skeleton rows={6} /></div>
      ) : (
        <ProviderUsage u={u} p={provider} />
      )}
    </>
  );
}

function ProviderUsage({ u, p }: { u: Usage; p: Provider }) {
  const d = u.providers[p];
  const times = d.series.map((x) => x.at);
  const sum = d.totals;
  const vals = (k: keyof Counts) => d.series.map((x) => x[k]);
  const share = d.cache_read_share;
  const accounts = Object.entries(u.accounts)
    .filter(([id]) => u.labels[id] !== undefined)
    .map(([id, c]) => ({ id, name: u.labels[id] ?? id, c }))
    .filter((x) => x.c.requests > 0)
    .sort((a, b) => b.c.requests - a.c.requests);
  return (
    <>
      <section className="stats" aria-label={t("{provider} totals", { provider: providerName(p) })}>
        <Tile label={t("Requests")} value={compact(sum.requests)} foot={t("{n} failed ({percent})", { n: sum.failures, percent: sum.requests ? pct((sum.failures / sum.requests) * 100) : "—" })} />
        <Tile label={t("Input tokens")} value={compact(sum.input_tokens)} foot={t("{n} output", { n: compact(sum.output_tokens) })} />
        <Tile label={t("Cache reads")} value={compact(sum.cache_read_tokens)} foot={t("{n} cache writes", { n: compact(sum.cache_creation_tokens) })} />
        <Tile label={t("Cache read share")} value={share === null ? "—" : pct(share * 100)} foot={share === null ? t("No prompt tokens yet") : t(d.cache_share_basis)} />
        <Tile label={t("Affinity hits")} value={compact(sum.affinity_hits)} foot={t("{n} new sessions", { n: sum.new_sessions })} />
        <Tile label={t("Account switches")} value={compact(sum.failovers + sum.rebinds)} foot={t("{failovers} failovers · {rebinds} rebinds", { failovers: sum.failovers, rebinds: sum.rebinds })} />
      </section>
      <div className="charts">
        <ChartPanel title={t("Requests")} sub={t("per {step}", { step: goDuration(u.step) })}>
          <TimeChart title={t("Requests over time")} kind="bars" times={times} series={[
            { key: "ok", label: t("Succeeded"), color: "var(--s1)", values: d.series.map((x) => Math.max(0, x.requests - x.failures)) },
            { key: "fail", label: t("Failed"), color: "var(--critical)", values: vals("failures") },
          ]} />
        </ChartPanel>
        <ChartPanel title={t("Tokens")} sub={t("input, output, cache reads")}>
          <TimeChart title={t("Tokens over time")} kind="lines" times={times} series={[
            { key: "in", label: t("Input"), color: "var(--s1)", values: vals("input_tokens") },
            { key: "out", label: t("Output"), color: "var(--s2)", values: vals("output_tokens") },
            { key: "cache", label: t("Cache read"), color: "var(--s3)", values: vals("cache_read_tokens") },
          ]} />
        </ChartPanel>
        <ChartPanel title={t("Session routing")} sub={t("affinity vs new sessions")}>
          <TimeChart title={t("Session routing over time")} kind="bars" times={times} series={[
            { key: "aff", label: t("Affinity"), color: "var(--s1)", values: vals("affinity_hits") },
            { key: "new", label: t("New session"), color: "var(--s3)", values: vals("new_sessions") },
          ]} />
        </ChartPanel>
        <ChartPanel title={t("Account switches")} sub={t("failovers and rebinds")}>
          <TimeChart title={t("Account switches over time")} kind="bars" times={times} series={[
            { key: "fo", label: t("Failovers"), color: "var(--s2)", values: vals("failovers") },
            { key: "rb", label: t("Rebinds"), color: "var(--s1)", values: vals("rebinds") },
          ]} />
        </ChartPanel>
      </div>
      <section className="panel">
        <div className="panel-head"><h2>{t("By account")}</h2><span className="sub">{t("this range")}</span></div>
        {accounts.length === 0 ? (
          <Empty title={t("No traffic in this range")} />
        ) : (
          <div className="table-wrap" tabIndex={0} role="region" aria-label={t("Usage by account")}>
            <table className="grid">
              <caption className="sr-only">{t("Usage by account")}</caption>
              <thead>
                <tr>
                  <th scope="col">{t("Account")}</th>
                  <th scope="col" className="right">{t("Requests")}</th>
                  <th scope="col" className="right">{t("Failed")}</th>
                  <th scope="col" className="right">{t("Input")}</th>
                  <th scope="col" className="right">{t("Output")}</th>
                  <th scope="col" className="right hide-sm">{t("Cache read")}</th>
                  <th scope="col" className="right hide-sm">{t("Cache write")}</th>
                </tr>
              </thead>
              <tbody>
                {accounts.map(({ id, name, c }) => (
                  <tr key={id}>
                    <td>{name}</td>
                    <td className="right num">{compact(c.requests)}</td>
                    <td className="right num" style={{ color: c.failures ? "var(--critical-text)" : undefined }}>{compact(c.failures)}</td>
                    <td className="right num">{compact(c.input_tokens)}</td>
                    <td className="right num">{compact(c.output_tokens)}</td>
                    <td className="right num hide-sm">{compact(c.cache_read_tokens)}</td>
                    <td className="right num hide-sm">{compact(c.cache_creation_tokens)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </>
  );
}

function Tile({ label, value, foot }: { label: string; value: string; foot: string }) {
  return (
    <div className="stat">
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
      <div className="stat-foot" title={foot}>{foot}</div>
    </div>
  );
}

function ChartPanel({ title, sub, children }: { title: string; sub: string; children: React.ReactNode }) {
  return (
    <section className="panel">
      <div className="panel-head"><h2>{title}</h2><span className="sub">{sub}</span></div>
      <div className="panel-body">{children}</div>
    </section>
  );
}
