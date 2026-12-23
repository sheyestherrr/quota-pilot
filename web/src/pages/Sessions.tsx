import { useCallback, useId, useMemo, useState } from "react";
import type { PageProps } from "../App";
import { request } from "../api";
import { IDDrawer } from "../components/IDDrawer";
import { Banner, Dialog, Empty, Pill, ProviderMark, providerName, Skeleton, SortHeader, type SortDir } from "../components/ui";
import { usePoll, toast } from "../hooks";
import { absolute, goDuration, reason, relative, until } from "../format";
import { errorText, rich, t, tn } from "../i18n";
import type { SessionRow } from "../types";

interface SessionsResponse {
  now: string;
  sessions: SessionRow[] | null;
  ttl: string;
  enabled: boolean;
  mode: string;
}

type SortKey = "created_at" | "last_seen" | "requests";

function sortRows(list: SessionRow[], key: SortKey, dir: SortDir): SessionRow[] {
  const mul = dir === "asc" ? 1 : -1;
  const cmp: Record<SortKey, (a: SessionRow, b: SessionRow) => number> = {
    created_at: (a, b) => Date.parse(a.created_at) - Date.parse(b.created_at),
    last_seen: (a, b) => Date.parse(a.last_seen) - Date.parse(b.last_seen),
    requests: (a, b) => a.requests - b.requests,
  };
  return [...list].sort((a, b) => cmp[key](a, b) * mul || a.session.localeCompare(b.session));
}

export function SessionsPage({ provider, search, now }: PageProps) {
  const q = usePoll<SessionsResponse>("/sessions", 10000);
  const [sort, setSort] = useState<{ key: string; dir: SortDir }>({ key: "last_seen", dir: "desc" });
  const [clearOpen, setClearOpen] = useState(false);
  const [confirmText, setConfirmText] = useState("");
  const [clearing, setClearing] = useState(false);
  const [shown, setShown] = useState<SessionRow>();
  const hide = useCallback(() => setShown(undefined), []);
  const confirmId = useId();

  const all = q.data?.sessions ?? [];
  const term = search.trim().toLowerCase();
  const filtered = useMemo(
    () =>
      all.filter((r) => {
        if (provider !== "all" && r.provider !== provider) return false;
        if (!term) return true;
        return [r.session, r.account, r.model, r.client ?? "", r.kind].some((v) => v.toLowerCase().includes(term));
      }),
    [all, provider, term],
  );
  const rows = useMemo(() => sortRows(filtered, sort.key as SortKey, sort.dir), [filtered, sort]);

  if (!q.data) return <div className="panel"><Skeleton rows={6} /></div>;
  const ttl = goDuration(q.data.ttl);

  async function release(row: SessionRow) {
    try {
      await request("/sessions/clear", { method: "POST", body: { session: row.session } });
      toast(t("Session released; its next request is scheduled as new"));
      await q.reload();
    } catch (err) {
      toast(errorText(err), "critical");
    }
  }

  async function clearAll() {
    setClearing(true);
    try {
      const r = await request<{ cleared: number }>("/sessions/clear", {
        method: "POST",
        body: { confirm: "clear sessions", provider: provider === "all" ? "" : provider },
      });
      toast(tn(r.cleared, "Cleared {n} binding", "Cleared {n} bindings"));
      setClearOpen(false);
      setConfirmText("");
      await q.reload();
    } catch (err) {
      toast(errorText(err), "critical");
    } finally {
      setClearing(false);
    }
  }

  return (
    <>
      {q.data.enabled ? (
        <p className="faint" style={{ margin: 0, fontSize: 12 }}>
          {rich("Sessions stay on their account while it is usable. Temporary errors fail over one request without moving the session. Exhaustion, login failure, or removal moves it (rebind). Bindings expire after {ttl} of inactivity.", {
            ttl: <strong>{ttl}</strong>,
          })}
        </p>
      ) : (
        <Banner tone="warning">{t("Session affinity is disabled in Settings; requests are ranked independently.")}</Banner>
      )}
      <section className="panel">
        <div className="panel-head" style={{ flexWrap: "wrap" }}>
          <h2>{t("Bound sessions")}</h2>
          <span className="sub num">{t("{n} shown", { n: rows.length })}</span>
          <span className="spacer" />
          <button className="btn sm danger" onClick={() => setClearOpen(true)} disabled={rows.length === 0}>
            {t("Clear all…")}
          </button>
        </div>
        {rows.length === 0 ? (
          <Empty title={t("No active sessions")}>{t("Sessions appear when Claude Code or Codex sends a request with a session header.")}</Empty>
        ) : (
          <div className="table-wrap" tabIndex={0} role="region" aria-label={t("Sessions")}>
            <table className="grid stack">
              <caption className="sr-only">{t("Sessions bound to accounts, with status, age, and expiry")}</caption>
              <thead>
                <tr>
                  <th scope="col">{t("Session")}</th>
                  <th scope="col">{t("Provider / model")}</th>
                  <th scope="col">{t("Account")}</th>
                  <SortHeader label={t("Age")} k="created_at" sort={sort} setSort={setSort} />
                  <SortHeader label={t("Last activity")} k="last_seen" sort={sort} setSort={setSort} />
                  <SortHeader label={t("Requests")} k="requests" sort={sort} setSort={setSort} className="right hide-sm" />
                  <th scope="col">{t("Status")}</th>
                  <th scope="col" className="hide-md">{t("Expires")}</th>
                  <th scope="col"><span className="sr-only">{t("Actions")}</span></th>
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <tr key={row.session}>
                    <td data-label={t("Session")}>
                      <div className="mono">{row.session}</div>
                      <div className="faint" style={{ fontSize: 11.5 }}>
                        {t(row.kind)} · {row.client ?? t("unknown client")}
                        {row.parent && (
                          <>
                            {" "}· {rich("child of {session}", { session: <span className="mono">{row.parent}</span> })}
                          </>
                        )}
                        {!row.applied && (
                          <>
                            {" "}
                            <Pill tone="info">{t("proposed")}</Pill>
                          </>
                        )}
                      </div>
                    </td>
                    <td data-label={t("Model")} className="nowrap">
                      <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                        <ProviderMark provider={row.provider} />
                        <span>{row.model}</span>
                      </div>
                    </td>
                    <td data-label={t("Account")}>
                      <div>{row.account}</div>
                      {row.actual_auth_id && row.actual_auth_id !== row.auth_id && (
                        <div className="faint" style={{ fontSize: 11.5 }}>{t("last served by another account")}</div>
                      )}
                    </td>
                    <td data-label={t("Age")} className="nowrap num">{relative(row.created_at, now)}</td>
                    <td data-label={t("Last active")} className="nowrap num">{relative(row.last_seen, now)}</td>
                    <td data-label={t("Requests")} className="right num hide-sm">{row.requests}</td>
                    <td data-label={t("Status")}>
                      {!row.account_usable ? (
                        <Pill tone="warning">{t("Account unusable")}</Pill>
                      ) : row.rebinds > 0 ? (
                        <>
                          <Pill tone="info">{t("Rebound @status")}</Pill>
                          <div className="faint" style={{ fontSize: 11.5, marginTop: 3 }}>
                            {reason(row.last_rebind_cause)}
                            {row.last_rebind_at && <> · {relative(row.last_rebind_at, now)}</>}
                          </div>
                        </>
                      ) : row.failovers > 0 ? (
                        <>
                          <Pill tone="good">{t("Kept")}</Pill>
                          <div className="faint" style={{ fontSize: 11.5, marginTop: 3 }}>
                            {tn(row.failovers, "{n} temporary failover, binding kept", "{n} temporary failovers, binding kept")}
                          </div>
                        </>
                      ) : (
                        <Pill tone="good">{t("Bound")}</Pill>
                      )}
                    </td>
                    <td data-label={t("Expires")} className="nowrap num hide-md" title={absolute(row.expires_at)}>{until(row.expires_at, now)}</td>
                    <td data-label="" className="right">
                      <div className="row-actions">
                        {row.provider === "claude" && (
                          <button
                            className="btn sm ghost"
                            aria-label={t("ID mapping of session {session}", { session: row.session })}
                            onClick={() => setShown(row)}
                          >
                            {t("ID mapping")}
                          </button>
                        )}
                        <button
                          className="btn sm ghost"
                          aria-label={t("Release session {session}", { session: row.session })}
                          onClick={() => void release(row)}
                        >
                          {t("Release")}
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {shown && <IDDrawer row={shown} now={now} onClose={hide} />}
      {clearOpen && (
        <Dialog
          title={t("Clear session bindings?")}
          onClose={() => {
            if (!clearing) setClearOpen(false);
          }}
          actions={
            <>
              <button className="btn" onClick={() => setClearOpen(false)} disabled={clearing}>
                {t("Cancel")}
              </button>
              <button
                className="btn danger solid"
                onClick={() => void clearAll()}
                disabled={confirmText !== t("clear sessions") || clearing}
              >
                {clearing ? t("Clearing…") : t("Clear bindings")}
              </button>
            </>
          }
        >
          <p>
            {provider === "all"
              ? t("Every session, including those hidden by the search, will be scheduled as a new session on its next request and may lose provider-side prompt cache.")
              : t("Every {provider} session, including those hidden by the search, will be scheduled as a new session on its next request and may lose provider-side prompt cache.", { provider: providerName(provider) })}
          </p>
          <div className="field">
            <label htmlFor={confirmId}>{t("Type {phrase} to confirm", { phrase: t("clear sessions") })}</label>
            <input
              id={confirmId}
              className="input"
              type="text"
              autoComplete="off"
              spellCheck={false}
              value={confirmText}
              onChange={(e) => setConfirmText(e.target.value)}
            />
          </div>
        </Dialog>
      )}
    </>
  );
}
