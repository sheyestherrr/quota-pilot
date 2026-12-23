import { useState, type ReactNode } from "react";
import { relative } from "../format";
import { usePoll } from "../hooks";
import { errorText, getLang, msg, rich, t, tn } from "../i18n";
import type { SeenID, SessionIDs, SessionRow } from "../types";
import { Banner, Drawer, Empty, Pill, Skeleton, Switch } from "./ui";

// In display order: first what identifies the client, then the rest.
const types: Record<string, string> = {
  session: msg("Session"),
  agent: msg("Subagent"),
  remote: msg("Remote environment"),
  user: msg("User"),
  device: msg("Device"),
  account: msg("Account"),
  prompt: msg("Prompt"),
  client_request: msg("Client request"),
  container: msg("Container"),
  tool: msg("Tool call"),
  message: msg("Message"),
  request: msg("Upstream request"),
  organization: msg("Organization"),
  workspace: msg("Workspace"),
  profile: msg("User profile"),
  other: msg("Other"),
};
const fromUpstream = new Set(["container", "tool", "message", "request"]);

const abbreviate = (id: string) => (id.length > 20 ? `${id.slice(0, 12)}…${id.slice(-4)}` : id);

/** "request header X-…" from the plugin, in the user's language. */
function place(text: string): ReactNode {
  if (text === "request text") return t("Conversation");
  const [, side, header, field] = /^(request|response) (header )?(.*)$/.exec(text) ?? [];
  const label = header ? (side === "request" ? t("Request header") : t("Response header")) : side === "request" ? t("Request body") : t("Response body");
  return <>{label} <span className="mono">{field}</span></>;
}

function groups(ids: SeenID[]): { type: string; ids: SeenID[] }[] {
  const order = Object.keys(types);
  const by = new Map<string, SeenID[]>();
  for (const id of ids) by.set(id.type, [...(by.get(id.type) ?? []), id]);
  return [...by].map(([type, list]) => ({ type, ids: list })).sort((a, b) => order.indexOf(a.type) - order.indexOf(b.type));
}

const note = (id: SeenID) =>
  id.state === "unknown" ? <Pill tone="warning">{t("Unknown field")}</Pill>
  : id.state === "text" ? tn(id.count ?? 1, "{n} place in the conversation", "{n} places in the conversation")
  : t("Too short or unusual characters");

function IDTable({ title, caption, ids, columns }: { title: string; caption: string; ids: SeenID[]; columns: { label: string; cell: (id: SeenID) => ReactNode }[] }) {
  const [open, setOpen] = useState<string[]>([]);
  if (ids.length === 0) return null;
  return (
    <div>
      <h4 className="id-title">{title}</h4>
      <div className="table-wrap" tabIndex={0} role="region" aria-label={title}>
        <table className="grid stack ids">
          <caption className="sr-only">{caption}</caption>
          <thead>
            <tr>
              <th scope="col">{t("Type")}</th>
              {columns.map((c) => <th scope="col" key={c.label}>{c.label}</th>)}
              <th scope="col">{t("Location")}</th>
            </tr>
          </thead>
          <tbody>
            {groups(ids).flatMap(({ type, ids }) => {
              const all = open.includes(type);
              const rows = (all ? ids : ids.slice(0, 1)).map((id, i) => (
                <tr key={`${type} ${id.state} ${id.client} ${id.upstream} ${id.places[0]}`}>
                  <td data-label={i === 0 ? t("Type") : ""}>
                    {i === 0 && (
                      <>
                        <div className="nowrap">{t(types[type] ?? type)}</div>
                        {id.state === "mapped" && <div className="faint nowrap" style={{ fontSize: 11 }}>{fromUpstream.has(type) ? t("issued upstream") : t("issued by the client")}</div>}
                      </>
                    )}
                  </td>
                  {columns.map((c) => <td data-label={c.label} key={c.label}>{c.cell(id)}</td>)}
                  <td data-label={t("Location")} className="faint" style={{ fontSize: 11.5 }}>
                    {id.places.map((p) => <div key={p}>{place(p)}</div>)}
                  </td>
                </tr>
              ));
              if (ids.length > 1) {
                rows.push(
                  <tr key={type}>
                    <td colSpan={columns.length + 2}>
                      <button className="btn sm ghost" aria-expanded={all} onClick={() => setOpen(all ? open.filter((x) => x !== type) : [...open, type])}>
                        {all
                          ? t("Show only the latest: {type}", { type: t(types[type] ?? type) })
                          : t("Show {n} more: {type}", { n: ids.length - 1, type: t(types[type] ?? type) })}
                      </button>
                    </td>
                  </tr>,
                );
              }
              return rows;
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}

/** What ID mapping did to the IDs of one session, for each account that served it. */
export function IDDrawer({ row, now, onClose }: { row: SessionRow; now: number; onClose: () => void }) {
  const q = usePoll<SessionIDs>(`/sessions/ids?session=${encodeURIComponent(row.session)}`, 10000);
  const [full, setFull] = useState(false);
  const value = (id?: string) => (id ? <span className="mono" title={full ? undefined : t("Shortened")}>{full ? id : abbreviate(id)}</span> : <span className="faint">{t("Removed @id")}</span>);
  const accounts = q.data?.accounts ?? [];
  const replaced = accounts.some((a) => a.ids.some((id) => id.state === "mapped" && (id.type === "device" || id.type === "account")));

  return (
    <Drawer wide onClose={onClose} title={t("ID mapping")} subtitle={<>{t("Session")} <span className="mono">{row.session}</span> · {row.model} · {row.account}</>}>
      {q.error && <Banner tone="critical">{errorText(q.error)}</Banner>}
      {!q.data ? (
        !q.error && <Skeleton rows={5} />
      ) : !q.data.enabled ? (
        <Empty title={t("ID mapping is off")}>{rich("Turn on {setting} in {settings}.", { setting: <code>id_mapping</code>, settings: <a href="#/settings">{t("Settings")}</a> })}</Empty>
      ) : accounts.length === 0 ? (
        <Empty title={t("No IDs recorded")}>{t("They appear after the session's next request. Records are kept in memory only.")}</Empty>
      ) : (
        <>
          <div className="id-options">
            <span>{t("Show complete IDs")}</span>
            <Switch checked={full} onChange={setFull} label={t("Show complete IDs")} />
          </div>
          {accounts.map((a) => (
            <section key={a.auth_id} className="id-account">
              <h3 className="section-title">{q.data?.labels?.[a.auth_id] ?? row.account} · {relative(a.at, now)}</h3>
              <IDTable
                title={t("Mapped")}
                caption={t("IDs that differ between the client and the upstream")}
                ids={a.ids.filter((id) => id.state === "mapped")}
                columns={[
                  { label: t("Client"), cell: (id) => value(id.client) },
                  { label: t("Upstream"), cell: (id) => value(id.upstream) },
                ]}
              />
              <IDTable
                title={t("Removed from the response")}
                caption={t("Response headers that the client does not get")}
                ids={a.ids.filter((id) => id.state === "removed")}
                columns={[
                  { label: t("Client"), cell: (id) => value(id.client) },
                  { label: t("Upstream"), cell: (id) => value(id.upstream) },
                ]}
              />
              <IDTable
                title={t("Not mapped")}
                caption={t("IDs that are the same for the client and the upstream")}
                ids={a.ids.filter((id) => id.state === "text" || id.state === "kept" || id.state === "unknown")}
                columns={[
                  { label: "ID", cell: (id) => value(id.client) },
                  { label: t("Reason"), cell: note },
                ]}
              />
            </section>
          ))}
          <p className="hint" style={{ margin: 0 }}>
            {t("Up to 200 of the latest IDs per type, kept in memory only. A restart of CPA or turning ID mapping off clears them.")}
            {replaced && <>{getLang() === "en" && " "}{t("For OAuth accounts, CPA then replaces the device and account IDs with the account's own.")}</>}
          </p>
        </>
      )}
    </Drawer>
  );
}
