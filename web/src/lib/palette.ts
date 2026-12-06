import { localPreferences, PREFERENCES_CHANGED } from "@/lib/localPreferences";
import { useEffect, useState } from "react";

/*
 * 配色 (colour themes), beside 外观 (light / dark / system): which colours
 * the App's tokens take. Each built-in one has a light and a dark side
 * (app.css, html[data-palette=…]), so following the system still works.
 * People can also write their own as CSS, as in VS Code: a custom theme is
 * a name and a style sheet, put at the end of the page so it wins over the
 * App's own. Both are kept on this computer, like the theme, and apply in
 * every window of the App.
 */
export type Palette = { id: string; zh: string; en: string };
export const PALETTES: Palette[] = [
  { id: "myco", zh: "默认", en: "Default" },
  { id: "graphite", zh: "石墨", en: "Graphite" },
  { id: "paper", zh: "暖纸", en: "Paper" },
  { id: "nord", zh: "北境", en: "Nord" },
  { id: "solarized", zh: "日晒", en: "Solarized" },
  { id: "contrast", zh: "高对比", en: "High contrast" },
];

export type CustomTheme = { id: string; name: string; css: string };

const KEY = "myco-palette";
const CUSTOM_KEY = "myco-custom-themes";
const EVENT = "myco-palette";
export const CUSTOM_PREFIX = "custom:";
const MAX_CSS = 200_000;

export function customThemes(): CustomTheme[] {
  try {
    const v = JSON.parse(localPreferences.getItem(CUSTOM_KEY) || "[]") as unknown;
    if (!Array.isArray(v)) return [];
    return v.filter((t): t is CustomTheme => !!t && typeof t === "object" && typeof (t as CustomTheme).id === "string" && typeof (t as CustomTheme).name === "string" && typeof (t as CustomTheme).css === "string");
  } catch { return []; }
}

export function storedPalette(): string {
  try {
    const v = localPreferences.getItem(KEY) || "myco";
    if (PALETTES.some((p) => p.id === v)) return v;
    if (v.startsWith(CUSTOM_PREFIX) && customThemes().some((t) => CUSTOM_PREFIX + t.id === v)) return v;
  } catch { /* storage unavailable */ }
  return "myco";
}

let draft: string | null = null; // a custom theme's CSS being edited, shown meanwhile
let watching = false;

/** Puts a palette on the page: the attribute for a built-in one, the style
 *  sheet for a custom one (or the draft being edited, over everything). */
export function applyPalette(id: string = storedPalette()) {
  // Chosen in another window of the App (or this one's Settings): follow.
  if (!watching) {
    watching = true;
    window.addEventListener(PREFERENCES_CHANGED, () => applyPalette());
  }
  const root = document.documentElement;
  const custom = id.startsWith(CUSTOM_PREFIX) ? customThemes().find((t) => CUSTOM_PREFIX + t.id === id) : undefined;
  if (id === "myco" || custom || !PALETTES.some((p) => p.id === id)) delete root.dataset.palette;
  else root.dataset.palette = id;
  const css = draft ?? custom?.css ?? "";
  let el = document.getElementById("myco-custom-theme");
  if (!css) { el?.remove(); return; }
  if (!el) {
    el = document.createElement("style");
    el.id = "myco-custom-theme";
  }
  // Last in the page, so it wins over the App's style sheets, those loaded
  // later too (they go to <head>).
  document.body.appendChild(el);
  if (el.textContent !== css) el.textContent = css;
}

/** Shows CSS being edited (null: back to the chosen palette). */
export function previewCustomCss(css: string | null) {
  draft = css;
  applyPalette();
}

export function usePalette() {
  const [id, setId] = useState(storedPalette);
  const [customs, setCustoms] = useState(customThemes);
  useEffect(() => {
    const on = () => { setId(storedPalette()); setCustoms(customThemes()); applyPalette(); };
    window.addEventListener(EVENT, on);
    window.addEventListener(PREFERENCES_CHANGED, on);
    return () => { window.removeEventListener(EVENT, on); window.removeEventListener(PREFERENCES_CHANGED, on); };
  }, []);
  const changed = () => window.dispatchEvent(new Event(EVENT));
  const choose = (next: string) => {
    try { localPreferences.setItem(KEY, next); } catch { /* not kept */ }
    applyPalette(next);
    setId(next);
    changed();
  };
  /** Saves a custom theme (new when its id is empty) and chooses it. */
  const save = (t: { id?: string; name: string; css: string }): string => {
    const all = customThemes();
    const id = t.id || Math.random().toString(36).slice(2, 10);
    const next = { id, name: t.name.trim().slice(0, 60) || "Custom", css: t.css.slice(0, MAX_CSS) };
    const i = all.findIndex((x) => x.id === id);
    if (i >= 0) all[i] = next; else all.push(next);
    try { localPreferences.setItem(CUSTOM_KEY, JSON.stringify(all)); } catch { /* not kept */ }
    setCustoms(all);
    choose(CUSTOM_PREFIX + id);
    return id;
  };
  const remove = (themeId: string) => {
    const all = customThemes().filter((x) => x.id !== themeId);
    try { localPreferences.setItem(CUSTOM_KEY, JSON.stringify(all)); } catch { /* not kept */ }
    setCustoms(all);
    if (id === CUSTOM_PREFIX + themeId) choose("myco"); else changed();
  };
  return { id, customs, choose, save, remove };
}

/** The tokens a theme sets, with the default palette's values: where a new
 *  custom theme starts. */
const LIGHT: [string, string][] = [
  ["--bg", "#f8f8fa"], ["--card", "#ffffff"], ["--chrome", "#ebebef"], ["--pill", "#f1f1f4"], ["--pill-hover", "#e9e9ee"],
  ["--nav-hover", "rgba(20, 22, 30, 0.045)"], ["--nav-sel", "rgba(255, 255, 255, 0.88)"], ["--seg-track", "#e6e6eb"],
  ["--line", "#e3e3e8"], ["--line-2", "#ececf0"], ["--fg", "#1c1c21"], ["--fg-2", "#4b4b53"], ["--muted", "#85858d"], ["--faint", "#b9b9c2"],
  ["--accent", "#3a9a78"], ["--ring", "rgba(16, 185, 129, 0.25)"], ["--btn", "#26262c"], ["--btn-hover", "#37373f"], ["--btn-fg", "#ffffff"],
];
const DARK: [string, string][] = [
  ["--bg", "#1b1b1f"], ["--card", "#232327"], ["--chrome", "#121215"], ["--pill", "#2d2d33"], ["--pill-hover", "#36363d"],
  ["--nav-hover", "rgba(255, 255, 255, 0.05)"], ["--nav-sel", "rgba(255, 255, 255, 0.09)"], ["--seg-track", "rgba(255, 255, 255, 0.035)"],
  ["--line", "#333339"], ["--line-2", "#2c2c32"], ["--fg", "#ededf1"], ["--fg-2", "#b9b9c1"], ["--muted", "#8b8b94"], ["--faint", "#56565f"],
  ["--accent", "#52a685"], ["--ring", "rgba(52, 211, 153, 0.28)"], ["--btn", "#e8e8ed"], ["--btn-hover", "#ffffff"], ["--btn-fg", "#17171b"],
];

/** A new custom theme's CSS: the default palette's colours, light then
 *  dark, from the shown page (so a built-in palette chosen now is where it
 *  starts). */
export function starterCss(intro: string, more: string): string {
  const read = (pairs: [string, string][], dark: boolean) => {
    const probe = document.createElement("div");
    probe.className = "app-shell";
    probe.style.display = "none";
    const host = document.createElement("div");
    if (dark) host.className = "dark";
    host.appendChild(probe);
    // (inside <html> so html[data-palette] and .dark selectors apply)
    const wasDark = document.documentElement.classList.contains("dark");
    document.documentElement.classList.toggle("dark", dark);
    document.body.appendChild(host);
    const cs = getComputedStyle(probe);
    const out = pairs.map(([k, v]) => `  ${k}: ${cs.getPropertyValue(k).trim() || v};`);
    host.remove();
    document.documentElement.classList.toggle("dark", wasDark);
    return out.join("\n");
  };
  return `/* ${intro} */
.app-shell, .app-portal {
${read(LIGHT, false)}
}
.dark .app-shell, .dark .app-portal {
${read(DARK, true)}
}
/* ${more}
.app-shell { font-family: "LXGW WenKai", -apple-system, sans-serif; }
*/
`;
}
