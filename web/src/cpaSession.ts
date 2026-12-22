// Reads the management key that CPA's own panel remembers in this browser, so
// the dashboard opens without asking for it again. CPA serves both from one origin.
// The format is defined by useAuthStore.ts and encryption.ts in
// router-for-me/Cli-Proxy-API-Management-Center: obfuscated, not encrypted.

export const CPA_STORAGE_KEY = "cli-proxy-auth";
const SALT = "cli-proxy-api-webui::secure-storage";
const LEGACY = "enc::v1::"; // panels before 2026-10-30
const CURRENT = "enc::v2::";

function reveal(raw: string): string {
  const legacy = raw.startsWith(LEGACY);
  if (!legacy && !raw.startsWith(CURRENT)) return raw;
  const mask = new TextEncoder().encode(`${SALT}|${window.location.host}${legacy ? `|${navigator.userAgent}` : ""}`);
  const bytes = Uint8Array.from(atob(raw.slice(CURRENT.length)), (c) => c.charCodeAt(0));
  return new TextDecoder().decode(bytes.map((b, i) => b ^ mask[i % mask.length]));
}

/** The remembered key, or "" when CPA's panel is signed out or does not remember it. */
export function cpaKey(): string {
  // `pnpm dev` runs on its own origin, where CPA's panel stores nothing.
  if (import.meta.env.DEV && import.meta.env.VITE_MANAGEMENT_KEY) return import.meta.env.VITE_MANAGEMENT_KEY;
  try {
    const { state } = JSON.parse(reveal(localStorage.getItem(CPA_STORAGE_KEY) ?? "{}"));
    // The panel can be connected to another CPA, whose key must not be sent here.
    if (new URL(state.apiBase).origin !== window.location.origin) return "";
    return typeof state.managementKey === "string" ? state.managementKey : "";
  } catch {
    return "";
  }
}
