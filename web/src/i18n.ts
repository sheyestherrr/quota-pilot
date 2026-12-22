// Interface language. The English source text is the lookup key, so the code
// stays readable, upstream wording changes merge cleanly, and text without a
// translation falls back to English. locales/coverage.test.ts lists gaps.
import { createElement, Fragment, type ReactNode } from "react";
import { zh } from "./locales/zh-CN";

export type Lang = "zh-CN" | "en";
export const DEFAULT_LANG: Lang = "zh-CN";
const STORAGE_KEY = "qr-lang";

// Like the theme, the language is not sensitive, so it may persist.
function initial(): Lang {
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (v === "zh-CN" || v === "en") return v;
  } catch {
    /* storage disabled */
  }
  return DEFAULT_LANG;
}

let lang = initial();
const listeners = new Set<() => void>();
document.documentElement.lang = lang;

export function getLang(): Lang {
  return lang;
}

export function setLang(next: Lang) {
  lang = next;
  document.documentElement.lang = next;
  try {
    localStorage.setItem(STORAGE_KEY, next);
  } catch {
    /* ignore */
  }
  listeners.forEach((l) => l());
}

export function onLangChange(fn: () => void) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

/** Locale for dates and times. English keeps the browser's regional variant. */
export function locale(): string {
  if (lang !== "en") return lang;
  return navigator.language.startsWith("en") ? navigator.language : "en-US";
}

/** Marks a constant for translation; pass it to t() when rendering. */
export const msg = (text: string) => text;

function template(text: string): string {
  // " @context" tells apart equal English words that need different translations.
  return lang === "en" ? text.replace(/ @\w+$/, "") : (zh[text] ?? text.replace(/ @\w+$/, ""));
}

/** Translates `text` and fills its {placeholders}. */
export function t(text: string, params: Record<string, string | number> = {}): string {
  return template(text).replace(/\{(\w+)\}/g, (m, k) => (k in params ? String(params[k]) : m));
}

/** Like t(), choosing the English singular or plural by `n`, which fills {n}. */
export function tn(n: number, one: string, other: string, params: Record<string, string | number> = {}): string {
  return t(lang === "en" && n === 1 ? one : other, { n, ...params });
}

/** Like t(), for placeholders filled with elements. */
export function rich(text: string, params: Record<string, ReactNode>): ReactNode[] {
  return template(text)
    .split(/(\{\w+\})/)
    .map((part, i) => {
      const k = part.slice(1, -1);
      return createElement(Fragment, { key: i }, part.startsWith("{") && k in params ? params[k] : part);
    });
}

/** Joins items with the language's list separator. */
export function list(items: string[]): string {
  return items.join(lang === "en" ? ", " : "、");
}

/** Text of a caught error in the current language. */
export function errorText(e: unknown): string {
  return t(e instanceof Error ? e.message : String(e));
}
