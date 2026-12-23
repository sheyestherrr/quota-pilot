// Finds the management key in this browser. CPA serves its panel and this dashboard
// from one origin, so the key that the panel remembers can be used here. The panel is
// either the official one or CPAMP; the format is defined by useAuthStore.ts and
// encryption.ts in router-for-me/Cli-Proxy-API-Management-Center and cpamp-hq/cpamp.
// Otherwise the key is entered here once and remembered in the same way.
// The stored values are obfuscated, not encrypted.

export const CPA_STORAGE_KEY = "cli-proxy-auth";
export const OWN_STORAGE_KEY = "quota-pilot-key";
const SALT = "cli-proxy-api-webui::secure-storage";
const LEGACY = "enc::v1::"; // panels before 2026-10-30
const CURRENT = "enc::v2::";

/** Why the panel's sign-in cannot be used. */
export type Problem = "signed_out" | "not_remembered" | "other_address" | "unreadable";

function mask(bytes: Uint8Array, salt: string): Uint8Array {
  const by = new TextEncoder().encode(salt);
  return bytes.map((b, i) => b ^ by[i % by.length]);
}

function reveal(raw: string): any {
  const salts = raw.startsWith(LEGACY)
    ? [`${SALT}|${window.location.host}|${navigator.userAgent}`]
    : // The official panel and CPAMP 2.x, then CPAMP 1.x, which uses the same prefix.
      [`${SALT}|${window.location.host}`, `${SALT}|v2|${window.location.host}`];
  if (!raw.startsWith(LEGACY) && !raw.startsWith(CURRENT)) return JSON.parse(raw);
  const bytes = Uint8Array.from(atob(raw.slice(CURRENT.length)), (c) => c.charCodeAt(0));
  for (const salt of salts) {
    try {
      return JSON.parse(new TextDecoder().decode(mask(bytes, salt)));
    } catch {
      // Written with another salt.
    }
  }
  throw new Error("unknown format");
}

/** The key that CPA's panel remembers, or the reason why there is none. */
export function panelKey(): { key: string; problem?: Problem; address?: string } {
  // `pnpm dev` runs on its own origin, where CPA's panel stores nothing.
  if (import.meta.env.DEV && import.meta.env.VITE_MANAGEMENT_KEY) return { key: import.meta.env.VITE_MANAGEMENT_KEY };
  try {
    const raw = localStorage.getItem(CPA_STORAGE_KEY);
    if (!raw) return { key: "", problem: "signed_out" };
    const { apiBase, managementKey } = reveal(raw).state;
    if (!apiBase) return { key: "", problem: "signed_out" };
    // The panel can be connected to another CPA, whose key must not be sent here.
    const address = new URL(apiBase).origin;
    if (address !== window.location.origin) return { key: "", problem: "other_address", address };
    if (typeof managementKey !== "string" || !managementKey) return { key: "", problem: "not_remembered" };
    return { key: managementKey };
  } catch {
    return { key: "", problem: "unreadable" };
  }
}

/** The key that was entered in this dashboard, or "". */
export function ownKey(): string {
  try {
    const raw = localStorage.getItem(OWN_STORAGE_KEY);
    return raw ? String(reveal(raw)) : "";
  } catch {
    return "";
  }
}

/** Remembers `key` in this browser; "" forgets it. */
export function setOwnKey(key: string) {
  try {
    if (!key) return localStorage.removeItem(OWN_STORAGE_KEY);
    const bytes = mask(new TextEncoder().encode(JSON.stringify(key)), `${SALT}|${window.location.host}`);
    localStorage.setItem(OWN_STORAGE_KEY, CURRENT + btoa(String.fromCharCode(...bytes)));
  } catch {
    // Storage is disabled: the key works until this page is closed.
  }
}
