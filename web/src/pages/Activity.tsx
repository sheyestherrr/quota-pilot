import { useEffect, useState, type KeyboardEvent } from "react";
import type { PageProps } from "../App";
import { request } from "../api";
import { Drawer, Empty, Pill, ProviderMark, providerName, Seg, Skeleton } from "../components/ui";
import { absolute, clock, outcomeName, policyName, rankReason, reason, relative } from "../format";
import { usePoll } from "../hooks";
import { msg, t } from "../i18n";
import type { Decision } from "../types";

type Outcome = "" | "new_session" | "affinity" | "inherited" | "failover" | "rebind" | "delegated";

const OUTCOMES: { value: Outcome; label: string }[] = [
  { value: "", label: msg("All") },
  { value: "new_session", label: msg("New") },
  { value: "affinity", label: msg("Affinity") },
  { value: "inherited", label: msg("Inherited") },
  { value: "failover", label: msg("Failover") },
  { value: "rebind", label: msg("Rebound") },
  { value: "delegated", label: msg("Delegated") },
];

interface ActivityResponse {
  now: string;
  decisions: Decision[] | null;
  labels: Record<string, string>;
}

interface DecisionResponse {
  decision: Decision;
  labels: Record<string, string>;
}

interface Fetched {
  id: number;
  decision?: Decision;
  labels: Record<string, string>;
  error?: string;
}

const named = (map: Record<string, string>) => (id?: string) => (id ? (map[id] ?? id) : "—");

function toneFor(outcome: string): "good" | "warning" | "info" | undefined {
  switch (outcome) {
    case "failover":
      return "warning";
    case "rebind":
    case "host_pinned":
      return "info";
    case "delegated":
      return undefined;
    default:
      return "good";
  }
}

function whyText(d: Decision): string {
  if (d.cause) return reason(d.cause);
  if (d.outcome === "affinity") return t("Bound session");
  if (d.outcome === "inherited") return t("Parent session's account");
  if (d.outcome === "new_session") return d.ranked?.[0] ? rankReason(d.ranked[0].reason) : t("Top ranked");
  return "";
}

function outcomeSentence(d: Decision): string {
  const why = reason(d.cause) || t("no reason recorded");
  switch (d.outcome) {
    case "affinity":
      return t("Kept the session on its bound account.");
    case "inherited":
      return t("New subagent session inherited its parent's account.");
    case "new_session":
      return t("New session; chose the top-ranked account and bound the session to it.");
    case "no_session":
      return t("No trustworthy session ID; chose the top-ranked account without binding.");
    case "failover":
      return t("Bound account was unavailable for this request ({why}); served elsewhere and kept the binding.", { why });
    case "rebind":
      return t("Bound account became unusable ({why}); moved the session permanently.", { why });
    case "host_pinned":
      return t("CLIProxyAPI pinned this request to one account (WebSocket continuation).");
    case "delegated":
      return t("The plugin did not choose: {why}. CLIProxyAPI's built-in scheduler picked.", { why });
    default:
      return outcomeName(d.outcome);
  }
}

/** Outcome of a failed attempt; network errors have no HTTP status. */
function failureText(r: NonNullable<Decision["result"]>): string {
  if (r.network) return t("Network error");
  return r.status ? `HTTP ${r.status}` : t("Failed");
}

const whyStyle = {
  display: "inline-block",
  maxWidth: 320,
  overflow: "hidden",
  textOverflow: "ellipsis",
  whiteSpace: "nowrap",
  verticalAlign: "bottom",
} as const;

export function ActivityPage({ provider, search, now }: PageProps) {
  const [outcome, setOutcome] = useState<Outcome>("");
  const [selectedId, setSelectedId] = useState<number>();
  const [fetched, setFetched] = useState<Fetched>();

  const feed = usePoll<ActivityResponse>(
    `/activity?limit=300${outcome ? `&outcome=${outcome}` : ""}${provider !== "all" ? `&provider=${provider}` : ""}`,
    5000,
  );
  const decisions = feed.data?.decisions ?? [];
  const labels = feed.data?.labels ?? {};
  const name = named(labels);

  // A selected decision that aged out of the current list is fetched once by id.
  const fetchedId = fetched?.id;
  const needFetch = selectedId !== undefined && !decisions.some((x) => x.id === selectedId);
  useEffect(() => {
    if (selectedId === undefined || !needFetch || fetchedId === selectedId) return;
    let live = true;
    request<DecisionResponse>(`/decision?id=${selectedId}`)
      .then((r) => {
        if (live) setFetched({ id: selectedId, decision: r.decision, labels: r.labels ?? {} });
      })
      .catch((e: unknown) => {
        if (live) setFetched({ id: selectedId, labels: {}, error: e instanceof Error ? e.message : String(e) });
      });
    return () => {
      live = false;
    };
  }, [selectedId, needFetch, fetchedId]);

  if (!feed.data) {
    return (
      <div className="panel">
        {feed.error ? <Empty title={t("Could not load decisions")}>{t(feed.error.message)}</Empty> : <Skeleton rows={8} />}
      </div>
    );
  }

  const needle = search.trim().toLowerCase();
  const list = decisions.filter((d) => {
    if (!needle) return true;
    const hay = [d.model, d.session ?? "", d.outcome, outcomeName(d.outcome), name(d.auth_id), reason(d.cause)].join(" ").toLowerCase();
    return hay.includes(needle);
  });

  const fromList = selectedId === undefined ? undefined : decisions.find((x) => x.id === selectedId);
  const fromFetch = fetched && fetched.id === selectedId ? fetched : undefined;
  const d = fromList ?? fromFetch?.decision;
  const dname = named(fromList ? labels : fromFetch?.labels ?? labels);

  function open(id: number) {
    setSelectedId(id);
  }
  function onRowKey(e: KeyboardEvent<HTMLTableRowElement>, id: number) {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      open(id);
    }
  }

  return (
    <>
      <section className="panel">
        <div className="panel-head" style={{ flexWrap: "wrap" }}>
          <h2>{t("Routing decisions")}</h2>
          <span className="sub num">{t("{n} shown", { n: list.length })}</span>
          <span className="spacer" />
          <Seg label={t("Outcome")} value={outcome} onChange={setOutcome} options={OUTCOMES.map((o) => ({ value: o.value, label: t(o.label) }))} />
        </div>
        <p className="faint" style={{ margin: 0, padding: "8px 16px", fontSize: 12 }}>
          {t("Every scheduler decision for Claude and Codex requests. Results are matched to decisions by session when CLIProxyAPI reports the attempt.")}
        </p>
        {list.length === 0 ? (
          decisions.length === 0 && !needle ? (
            <Empty title={t("No decisions yet")}>{t("Decisions appear as requests arrive.")}</Empty>
          ) : (
            <Empty title={t("No decisions match")}>{t("Change the outcome filter, provider, or search.")}</Empty>
          )
        ) : (
          <div className="table-wrap" tabIndex={0} role="region" aria-label={t("Routing decisions")}>
            <table className="grid stack">
              <caption className="sr-only">{t("Routing decisions")}</caption>
              <thead>
                <tr>
                  <th scope="col">{t("Time")}</th>
                  <th scope="col">{t("Request")}</th>
                  <th scope="col">{t("Outcome")}</th>
                  <th scope="col">{t("Account")}</th>
                  <th scope="col" className="hide-md">{t("Why")}</th>
                  <th scope="col" className="hide-sm">{t("Result")}</th>
                </tr>
              </thead>
              <tbody>
                {list.map((x) => (
                  <tr
                    key={x.id}
                    className={`clickable ${selectedId === x.id ? "selected" : ""}`}
                    tabIndex={0}
                    onClick={() => open(x.id)}
                    onKeyDown={(e) => onRowKey(e, x.id)}
                  >
                    <td data-label={t("Time")} className="nowrap">
                      <div className="mono num">{clock(x.at)}</div>
                      <div className="faint" style={{ fontSize: 11.5 }}>{relative(x.at, now)}</div>
                    </td>
                    <td data-label={t("Request")}>
                      <div className="acct">
                        <ProviderMark provider={x.provider} />
                        <div style={{ minWidth: 0 }}>
                          <div className="acct-name">{x.model}</div>
                          <div className="acct-sub">
                            <span className="mono">{x.session ? x.session.slice(0, 8) : t("no session")}</span>
                            {x.session_kind && <span>· {t(x.session_kind)}</span>}
                          </div>
                        </div>
                      </div>
                    </td>
                    <td data-label={t("Outcome")}>
                      <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                        <Pill tone={toneFor(x.outcome)}>{outcomeName(x.outcome)}</Pill>
                        {x.retry ? <Pill tone="info">{t("Retry {n}", { n: x.retry })}</Pill> : null}
                        {!x.applied && x.outcome !== "delegated" && <Pill>{t("shadow")}</Pill>}
                      </div>
                    </td>
                    <td data-label={t("Account")} className="nowrap">{x.auth_id ? name(x.auth_id) : <span className="faint">{t("CLIProxyAPI chose")}</span>}</td>
                    <td data-label={t("Why")} className="hide-md">
                      <span style={whyStyle} title={whyText(x)}>{whyText(x) || <span className="faint">—</span>}</span>
                    </td>
                    <td data-label={t("Result")} className="hide-sm nowrap">
                      {x.result ? (
                        <>
                          {name(x.result.auth_id)}{" "}
                          <span style={x.result.failed ? { color: "var(--critical-text)" } : undefined}>
                            {x.result.failed ? failureText(x.result) : t("OK")}
                          </span>
                        </>
                      ) : (
                        <span className="faint">—</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {selectedId !== undefined && (
        <Drawer
          title={t("Decision #{id}", { id: selectedId })}
          subtitle={d ? `${absolute(d.at)} · ${providerName(d.provider)} · ${d.model}` : undefined}
          onClose={() => setSelectedId(undefined)}
        >
          {!d ? (
            fromFetch?.error ? (
              <Empty title={t("Decision not available")}>{t(fromFetch.error)}</Empty>
            ) : (
              <Skeleton rows={4} />
            )
          ) : (
            <>
              <section>
                <h3 className="section-title">{t("Outcome")}</h3>
                <p style={{ margin: "0 0 10px" }}>{outcomeSentence(d)} {d.retry ? t("This is retry {n} of the request on the same account.", { n: d.retry }) : null}</p>
                <dl className="kv">
                  <dt>{t("Chosen account")}</dt>
                  <dd>{d.auth_id ? dname(d.auth_id) : t("CLIProxyAPI chose")}</dd>
                  {d.bound_auth_id && (
                    <>
                      <dt>{t("Bound account")}</dt>
                      <dd>{dname(d.bound_auth_id)}</dd>
                    </>
                  )}
                  <dt>{t("Policy")}</dt>
                  <dd>{policyName(d.policy)}</dd>
                  <dt>{t("Mode")}</dt>
                  <dd>{d.mode !== "active" ? t("Shadow (proposal only)") : d.applied ? t("Active (applied)") : t("Active (CLIProxyAPI chose)")}</dd>
                  <dt>{t("Affinity overrode ranking")}</dt>
                  <dd>
                    {d.affinity_overrode_ranking ? t("Yes") : t("No")}
                    {d.affinity_overrode_ranking && (
                      <div className="faint" style={{ fontSize: 12, marginTop: 4 }}>
                        {t("The bound account was kept even though another account ranked higher.")}
                      </div>
                    )}
                  </dd>
                  {d.fallback && (
                    <>
                      <dt>{t("Fallback")}</dt>
                      <dd>{t("No account had fresh quota; avoided known-unusable accounts")}</dd>
                    </>
                  )}
                  <dt>{t("Stream")}</dt>
                  <dd>{d.stream ? t("Yes") : t("No")}</dd>
                </dl>
              </section>

              <section>
                <h3 className="section-title">{t("Eligible accounts (ranked)")}</h3>
                {d.ranked && d.ranked.length > 0 ? (
                  <ol className="rank-list">
                    {d.ranked.map((r, i) => (
                      <li key={`${r.auth_id}-${i}`}>
                        <span className="n">{i + 1}</span>
                        <span className="r" style={{ fontWeight: r.auth_id === d.auth_id ? 650 : undefined }}>
                          {dname(r.auth_id)}
                        </span>
                        <span className="faint">{rankReason(r.reason)}</span>
                      </li>
                    ))}
                  </ol>
                ) : (
                  <div className="faint">{t("None had fresh quota.")}</div>
                )}
              </section>

              <section>
                <h3 className="section-title">{t("Skipped")}</h3>
                {d.skipped && d.skipped.length > 0 ? (
                  <ul style={{ margin: 0, paddingLeft: 18, fontSize: 12.5, display: "flex", flexDirection: "column", gap: 4 }}>
                    {d.skipped.map((s, i) => (
                      <li key={`${s.auth_id}-${i}`}>
                        <strong style={{ fontWeight: 600 }}>{dname(s.auth_id)}</strong>{" "}
                        <span className="faint">{reason(s.reason)}</span>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <div className="faint">{t("None")}</div>
                )}
              </section>

              <section>
                <h3 className="section-title">{t("Observed result")}</h3>
                {d.result ? (
                  <dl className="kv">
                    <dt>{t("Account")}</dt>
                    <dd>{dname(d.result.auth_id)}</dd>
                    <dt>{t("HTTP status")}</dt>
                    <dd className="num" style={d.result.failed ? { color: "var(--critical-text)" } : undefined}>{d.result.status || "—"}</dd>
                    <dt>{t("Outcome @result")}</dt>
                    <dd style={d.result.failed ? { color: "var(--critical-text)" } : undefined}>{d.result.failed ? (d.result.network ? t("Network error") : t("Failed")) : t("Succeeded")}</dd>
                    <dt>{t("When")}</dt>
                    <dd>{relative(d.result.at, now)} <span className="faint">{t("({text})", { text: absolute(d.result.at) })}</span></dd>
                  </dl>
                ) : (
                  <div className="faint">{t("No usage record matched this decision yet (requests without a session cannot be matched).")}</div>
                )}
              </section>
            </>
          )}
        </Drawer>
      )}
    </>
  );
}
