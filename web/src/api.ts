// Management API client. It uses the key CPA's panel remembers, holds it in this
// module's memory, and never stores it itself or puts it in a URL.
// Error messages stay in English here; errorText() localizes them for display.
import { CPA_STORAGE_KEY, cpaKey } from "./cpaSession";
import { goDuration } from "./format";
import { msg, t } from "./i18n";

export const PLUGIN_ID = "kpatdev-quota-router";
export const API_BASE = `/v0/management/plugins/${PLUGIN_ID}`;

export type Connection = { status: "connecting" | "connected" } | { status: "failed"; error: ApiError };

let managementKey = "";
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

/** Signs in with the key CPA's panel remembers. */
export async function connect() {
  const mine = ++attempt;
  managementKey = cpaKey();
  if (!managementKey) {
    update({ status: "failed", error: new ApiError(401, "no_key", msg("This browser has no remembered CPA sign-in.")) });
    return;
  }
  update({ status: "connecting" });
  let next: Connection = { status: "connected" };
  try {
    // One request before the pages start polling: CPA blocks an address after five rejected keys.
    await request("/settings");
  } catch (e) {
    next = { status: "failed", error: e instanceof ApiError ? e : new ApiError(0, "unknown", String(e)) };
  }
  if (mine === attempt) update(next);
}

/** Follows sign-in, sign-out, and key changes in CPA's panel in this browser. */
export function followCpa() {
  window.addEventListener("storage", (e) => {
    if ((e.key === CPA_STORAGE_KEY || e.key === null) && cpaKey() !== managementKey) void connect();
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
      return msg("CPA rejected the remembered management key.");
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
