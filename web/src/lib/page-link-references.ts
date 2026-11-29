import { Marked, type Token, type Tokens } from "marked";
import { parsePageLink, type PageHub, type PageLink } from "./page-links";

export type PageReference = PageLink & { url: string; label?: string };
const markdown = new Marked({ gfm: true });
const urls = /https?:\/\/[^\s<>()"'`，。；、]+/g;
const trimURL = (url: string) => url.replace(/[.,;:!?)\]]+$/, "");

function plain(tokens: Token[]): string {
  return tokens.map(token => {
    if (token.type === "html") return "";
    if ("tokens" in token && token.tokens) return plain(token.tokens);
    if (token.type === "br") return " ";
    return "text" in token ? token.text : "";
  }).join("");
}

function decodedText(text: string): string {
  // Match the rendered anchor's entity decoding without rendering its markup.
  if (typeof document !== "undefined") {
    const area = document.createElement("textarea");
    area.innerHTML = text.replace(/</g, "&lt;").replace(/>/g, "&gt;");
    text = area.value;
  }
  return text;
}
const cleanLabel = (text: string) => decodedText(text).replace(/[\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069]/g, " ").replace(/\s+/g, " ").trim().slice(0, 180);

/** Link wording belongs to this message, never to the shared page's metadata. */
export function messagePageLinks(body: string, hubs: PageHub[]): PageReference[] {
  const found = new Map<string, PageReference>();
  const add = (url: string, label?: string) => {
    const page = parsePageLink(url, hubs);
    if (!page) return;
    const key = `${page.hubId}/${page.id}${page.fragment || ""}`;
    const previous = found.get(key);
    // A later named reference improves a bare link to the same destination.
    if (!previous) found.set(key, { ...page, url, ...(label ? { label } : {}) });
    else if (!previous.label && label) found.set(key, { ...previous, label });
  };
  markdown.walkTokens(markdown.lexer(body), token => {
    if (token.type !== "link") return;
    const link = token as Tokens.Link;
    if (link.raw.startsWith("[")) {
      const label = cleanLabel(plain(link.tokens));
      const href = decodedText(link.href);
      add(href, label && label !== href ? label : undefined);
    } else {
      // Preserve bare-link boundaries next to Chinese punctuation, as in chat.
      for (const match of decodedText(link.href).matchAll(urls)) add(trimURL(match[0]));
    }
  });
  return [...found.values()];
}

/** An opaque route is only a fallback hint; the host does not parse app data. */
export function pageRouteHint(url: string): string {
  try {
    const fragment = new URL(url).hash;
    if (!fragment || fragment === "#") return "";
    let text = fragment;
    try { text = decodeURIComponent(fragment); } catch { /* keep malformed escapes literal */ }
    return cleanLabel(text).slice(0, 100);
  } catch { return ""; }
}
