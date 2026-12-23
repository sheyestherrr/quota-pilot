// Management API client. It uses the key found by cpaSession.ts, holds it in this
// module's memory, and never puts it in a URL.
// Error messages stay in English here; errorText() localizes them for display.
import { CPA_STORAGE_KEY, OWN_STORAGE_KEY, ownKey, panelKey, setOwnKey, type Problem } from "./cpaSession";
import { goDuration } from "./format";
import { msg, t } from "./i18n";

export const PLUGIN_ID = "quota-pilot";
export const API_BASE = `/v0/management/plugins/${PLUGIN_ID}`;

export type Connection = { status: "connecting" | "connected" } | { status: "failed"; error: ApiError };

let managementKey = "";
let tried = ""; // The remembered keys at the last attempt.
let connection: Connection = { status: "connecting" };
let attempt = 0;
const listeners = new Set<() => void>();

function update(next: Connection) {
  connection = next;
  listeners.forEach((l) => l());
}

export function getConnection(): Connection {
  return connection;
}

export function onConnectionChange(fn: () => void) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

/** The remembered keys, the panel's first: it follows key changes in CPA. */
const remembered = () => [...new Set([panelKey().key, ownKey()])].filter(Boolean);

const problems: Record<Problem, string> = {
  signed_out: msg("This browser has no remembered CPA sign-in."),
  not_remembered: msg("The management page was signed in to without “Remember password” (“Remember credential” in CPAMP), so its key cannot be used here."),
  other_address: msg("CPA's management page is connected to another address ({address}). Its key is not used here."),
  unreadable: msg("The sign-in saved by CPA's management page has an unknown format."),
};

/** Signs in with `entered`, which is remembered once CPA accepts it, or with the remembered keys. */
export async function connect(entered = "") {
  const mine = ++attempt;
  const keys = entered ? [entered] : remembered();
  tried = remembered().join("\n");
  if (!keys.length) {
    managementKey = "";
    const { problem = "signed_out", address = "" } = panelKey();
    update({ status: "failed", error: new ApiError(401, "no_key", address ? t(problems[problem], { address }) : problems[problem]) });
    return;
  }
  update({ status: "connecting" });
  let next: Connection = { status: "connected" };
  for (const key of keys) {
    managementKey = key;
    next = { status: "connected" };
    try {
      // One request before the pages start polling: CPA blocks an address after five rejected keys.
      await request("/settings");
    } catch (e) {
      next = { status: "failed", error: e instanceof ApiError ? e : new ApiError(0, "unknown", String(e)) };
    }
    if (mine !== attempt) return;
    if (next.status === "connected" && entered) setOwnKey(entered);
    const rejected = next.status === "failed" && next.error.status === 401;
    if (rejected && key === ownKey()) setOwnKey("");
    if (!rejected) break;
  }
  tried = remembered().join("\n");
  update(next);
}

/** Forgets the key entered in this dashboard, and stops using it. */
export function forgetOwnKey() {
  setOwnKey("");
  if (!remembered().includes(managementKey)) void connect();
}

/** Follows sign-in, sign-out, and key changes in this browser. */
export function followCpa() {
  window.addEventListener("storage", (e) => {
    if ((e.key === CPA_STORAGE_KEY || e.key === OWN_STORAGE_KEY || e.key === null) && remembered().join("\n") !== tried) void connect();
  });
}

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
    public body?: unknown,
  ) {
    super(message);
  }
}

export async function request<T>(path: string, init: { method?: string; body?: unknown; absolute?: boolean } = {}): Promise<T> {
  const url = init.absolute ? path : API_BASE + path;
  const headers: Record<string, string> = { Authorization: `Bearer ${managementKey}` };
  if (init.body !== undefined) headers["Content-Type"] = "application/json";
  let res: Response;
  try {
    res = await fetch(url, {
      method: init.method ?? "GET",
      headers,
      body: init.body === undefined ? undefined : JSON.stringify(init.body),
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
    });
  } catch {
    throw new ApiError(0, "network", msg("CLIProxyAPI is unreachable."));
  }
  const text = await res.text();
  let body: unknown = undefined;
  try {
    body = text ? JSON.parse(text) : undefined;
  } catch {
    body = undefined;
  }
  if (!res.ok) {
    const b = body as { error?: string; message?: string } | undefined;
    const error = new ApiError(res.status, b?.error ?? `http_${res.status}`, b?.message ?? messageFor(res.status, b?.error), body);
    // A rejected key stops the pages, and with them further rejected requests.
    if ((res.status === 401 || res.status === 403) && connection.status === "connected") update({ status: "failed", error });
    throw error;
  }
  return body as T;
}

function messageFor(status: number, detail = "") {
  switch (status) {
    case 401:
      return msg("CPA rejected the management key. It may be wrong or have changed.");
    case 403: {
      const wait = detail.match(/^IP banned .* Try again in (\S+)$/)?.[1];
      if (wait) return t("CPA blocked this address after too many failed attempts. Try again in {time}.", { time: goDuration(wait) });
      if (detail === "remote management key not set") return msg("CPA has no management key configured.");
      return msg("Remote management is disabled for this address.");
    }
    case 404:
      return msg("The plugin is not loaded or not enabled.");
    case 429:
      return msg("Too many requests. Try again shortly.");
    default:
      return t("Request failed ({status}).", { status });
  }
}
