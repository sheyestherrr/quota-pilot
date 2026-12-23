// CPAMP shows this dashboard in a frame and writes its own theme to the document:
// data-cpamp-plugin-host="true" and data-theme="dark" or "white". That theme applies
// there. Elsewhere it is the one chosen here, or the one of CPA's panel.
import { useSyncExternalStore } from "react";

export type Theme = "dark" | "light";
const OWN_KEY = "qr-theme";
const PANEL_KEY = "cli-proxy-theme";
const root = document.documentElement;

const valid = (v: unknown): v is Theme => v === "light" || v === "dark";
const hosted = () => root.hasAttribute("data-cpamp-plugin-host");
const current = (): Theme => (root.dataset.theme === "dark" ? "dark" : "light");

function preferred(): Theme {
  try {
    const own = localStorage.getItem(OWN_KEY);
    if (valid(own)) return own;
    const panel = JSON.parse(localStorage.getItem(PANEL_KEY) ?? "null")?.state?.resolvedTheme;
    if (valid(panel)) return panel;
  } catch {
    // Storage is disabled, or another format.
  }
  return "dark";
}

export function initTheme() {
  if (!hosted()) root.dataset.theme = preferred();
}

export function setTheme(theme: Theme) {
  if (hosted()) return;
  root.dataset.theme = theme;
  try {
    localStorage.setItem(OWN_KEY, theme); // not sensitive
  } catch {
    // Storage is disabled: the choice lasts until the page is closed.
  }
}

function subscribe(changed: () => void) {
  const observer = new MutationObserver(changed);
  observer.observe(root, { attributes: true, attributeFilter: ["data-theme", "data-cpamp-plugin-host"] });
  return () => observer.disconnect();
}

/** The theme in use, and whether CPAMP decides it. */
export function useTheme(): { theme: Theme; hosted: boolean } {
  return { theme: useSyncExternalStore(subscribe, current), hosted: useSyncExternalStore(subscribe, hosted) };
}
