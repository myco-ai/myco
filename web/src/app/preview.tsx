import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Check, Download, ListTree, Maximize2, Minimize2, X } from "lucide-react";
import { appApi } from "@/appapi";
import type { Attachment, Message } from "@/api";
import { Markdown } from "@/app/Markdown";
import { bytes } from "@/app/attach";
import { handleLinkClick } from "@/app/links";
import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { SeekMushroom } from "@/app/Working";

/*
 * A file someone sent, read in the App: Markdown rendered as a document,
 * other text (a log, code, JSON) as it is. A file sent again under the same
 * name is its next version: its row says 第 2 版, and the preview can show
 * what changed since the one before. Anything that is not text is saved to
 * Downloads instead.
 *
 * It opens in a panel from the right, as a member's card does, at its full
 * height from the start (nothing grows or jumps as the file arrives), and
 * floats over the page, so a split view keeps both its columns. Full screen
 * (the button, or a double click on its head) gives it the whole window;
 * the choice is kept for the next file.
 */

const TEXT_TYPE = /^(text\/|application\/(json|xml|x-yaml|yaml|toml|x-sh|javascript|typescript|x-ndjson))/;
const TEXT_EXT = /\.(md|markdown|txt|text|log|json|jsonl|ya?ml|toml|csv|tsv|ini|conf|cfg|env|go|ts|tsx|js|jsx|mjs|cjs|py|rb|rs|java|kt|swift|c|h|cc|cpp|hpp|cs|php|sh|bash|zsh|ps1|sql|html?|css|scss|xml|diff|patch|lock)$/i;
const MARKDOWN = /\.(md|markdown)$/i;

/** Whether a file can be read in the App as text. */
export function isText(a: Attachment): boolean {
  const t = (a.content_type || "").split(";")[0].trim().toLowerCase();
  return TEXT_TYPE.test(t) || TEXT_EXT.test(a.name);
}

export function isHtml(a: Attachment): boolean {
  return /\.html?$/i.test(a.name) || /^text\/html\b/i.test(a.content_type || "");
}

/** A page from a file, for a sandboxed frame: no scripts (the frame's
 *  sandbox), and nothing it may load but pictures, styles and fonts. */
function pageDoc(html: string): string {
  const csp = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data: https: http:; style-src 'unsafe-inline' https: http:; font-src data: https: http:; media-src data: https:">`;
  // Its scripts could not run in the frame anyway: left out, so the frame
  // does not report each one it refused.
  const quiet = html.replace(/<script\b[\s\S]*?(<\/script\s*>|$)/gi, "");
  return `<!doctype html><html><head><meta charset="utf-8">${csp}<base target="_blank"></head><body>${quiet}</body></html>`;
}

export function isMarkdown(a: Attachment): boolean {
  return MARKDOWN.test(a.name) || /markdown/i.test(a.content_type || "");
}

/** Which version of its name a file is in a conversation, and the one
 *  before it. */
export type Version = { n: number; prev?: Attachment };

/** Versions by file id: files are counted by name, oldest first. */
export function versionsOf(messages: Message[]): Map<string, Version> {
  const seen = new Map<string, Attachment[]>();
  const out = new Map<string, Version>();
  const sorted = [...messages].sort((a, b) => new Date(a.created_at).getTime() - new Date(b.created_at).getTime());
  for (const m of sorted) {
    for (const a of m.attachments || []) {
      if (out.has(a.file_id)) continue;
      const list = seen.get(a.name) || [];
      out.set(a.file_id, { n: list.length + 1, prev: list[list.length - 1] });
      list.push(a);
      seen.set(a.name, list);
    }
  }
  return out;
}

export const VersionsContext = createContext<Map<string, Version> | null>(null);
export const useVersion = (id: string) => useContext(VersionsContext)?.get(id);

async function readText(hubId: string, fileId: string): Promise<string> {
  const res = await fetch(`${appApi.attachmentUrl(hubId, fileId)}?as=text`);
  if (!res.ok) {
    let code = "";
    try { code = (await res.json())?.error || ""; } catch { /* not JSON */ }
    throw Object.assign(new Error(code === "not_text"
      ? L("这个文件不是文字，没法在这里看", "This file is not text and cannot be shown here")
      : code === "not_found"
        ? L("拿不到这个文件了：可能已过期，或者工作区的 myco 版本太旧", "This file is not available: it may have expired, or the workspace's myco is too old")
        : L("文件读不出来", "Could not read the file")), { code });
  }
  return res.text();
}

// A line diff (longest common subsequence), with unchanged stretches folded
// to a few lines around each change. Long files are compared by their
// first lines only.
type Line = { kind: "same" | "add" | "del" | "fold"; text: string };
const MAX_LINES = 1500;
const CONTEXT = 3;

function diffLines(before: string, after: string): Line[] {
  const a = before.split("\n").slice(0, MAX_LINES);
  const b = after.split("\n").slice(0, MAX_LINES);
  const n = a.length, m = b.length;
  const lcs: Uint16Array[] = Array.from({ length: n + 1 }, () => new Uint16Array(m + 1));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i][j] = a[i] === b[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
    }
  }
  const all: Line[] = [];
  let i = 0, j = 0;
  while (i < n && j < m) {
    if (a[i] === b[j]) { all.push({ kind: "same", text: a[i] }); i++; j++; }
    else if (lcs[i + 1][j] >= lcs[i][j + 1]) { all.push({ kind: "del", text: a[i] }); i++; }
    else { all.push({ kind: "add", text: b[j] }); j++; }
  }
  while (i < n) all.push({ kind: "del", text: a[i++] });
  while (j < m) all.push({ kind: "add", text: b[j++] });
  // Fold what did not change, away from the changes.
  const near = all.map(() => false);
  all.forEach((l, k) => {
    if (l.kind === "same") return;
    for (let d = -CONTEXT; d <= CONTEXT; d++) if (all[k + d]) near[k + d] = true;
  });
  const out: Line[] = [];
  let folded = 0;
  all.forEach((l, k) => {
    if (l.kind !== "same" || near[k]) {
      if (folded) out.push({ kind: "fold", text: L(E`… ${folded} 行没变`, E`… ${folded} unchanged lines`) });
      folded = 0;
      out.push(l);
    } else folded++;
  });
  if (folded) out.push({ kind: "fold", text: L(E`… ${folded} 行没变`, E`… ${folded} unchanged lines`) });
  return out;
}

const FULL_KEY = "myco-preview-full";
const WIDTH_KEY = "myco-preview-width";
/** The panel's width (CSS px), as dragged last; 0 = the usual. */
const keptWidth = () => { try { return Number(localStorage.getItem(WIDTH_KEY)) || 0; } catch { return 0; } };
const keepWidth = (w: number) => { try { localStorage.setItem(WIDTH_KEY, String(Math.round(w))); } catch { /* not kept */ } };
const MIN_WIDTH = 380;
// A file goes beside the chat when each can have this much of what the
// sidebar leaves.
const DOCK_HALF = 420;
const keptFull = () => { try { return localStorage.getItem(FULL_KEY) === "1"; } catch { return false; } };
const keepFull = (on: boolean) => { try { localStorage.setItem(FULL_KEY, on ? "1" : "0"); } catch { /* not kept */ } };

/**
 * The panel a file or a page opens in: beside the chat in a window wide
 * enough (the App's main area makes room, so you can read and go on with
 * the chat: scroll it, write, send), over the App when narrow or full
 * screen. Its left edge drags it wider; one panel at a time.
 */
export function DockPanel({ open, onOpenChange, onClose, closeLabel, keepMounted, title, titleHint, about, head, tools, bodyClass, className, keepOpenOn, children }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** its × does this instead of onOpenChange(false) (Esc and a click
   *  outside still call onOpenChange) */
  onClose?: () => void;
  closeLabel?: string;
  /** closed, it stays (hidden): what it shows keeps going (pages) */
  keepMounted?: boolean;
  title: string;
  titleHint?: string;
  about?: React.ReactNode;
  /** beside the titles (e.g. what to show it as) */
  head?: React.ReactNode;
  /** its own buttons, before full screen and close */
  tools?: React.ReactNode;
  bodyClass?: string;
  className?: string;
  keepOpenOn?: string;
  children: React.ReactNode;
}) {
  const [full, setFull] = useState(keptFull);
  // Its left edge: drag to make it wider or narrower (double-click: back
  // to the usual). Measured in the panel's own scale (text size zooms it).
  const [width, setWidth] = useState(keptWidth);
  const [dragging, setDragging] = useState(false);
  const panel = useRef<HTMLDivElement | null>(null);
  // (the element itself too: it mounts a moment after the panel opens, and
  // its size is watched from then on)
  const [panelEl, setPanelEl] = useState<HTMLDivElement | null>(null);
  const setPanel = useCallback((el: HTMLDivElement | null) => { panel.current = el; setPanelEl(el); }, []);
  const drag = useRef<{ x: number; w: number; scale: number } | null>(null);
  const edge = {
    onPointerDown: (e: React.PointerEvent) => {
      const el = panel.current;
      if (!el || e.button !== 0) return;
      e.preventDefault();
      (e.target as HTMLElement).setPointerCapture(e.pointerId);
      const rect = el.getBoundingClientRect();
      drag.current = { x: e.clientX, w: el.offsetWidth, scale: rect.width / (el.offsetWidth || 1) || 1 };
      setDragging(true);
    },
    onPointerMove: (e: React.PointerEvent) => {
      const d = drag.current;
      if (!d) return;
      const max = (window.innerWidth / d.scale) - 32;
      setWidth(Math.round(Math.min(max, Math.max(MIN_WIDTH, d.w + (d.x - e.clientX) / d.scale))));
    },
    onPointerUp: () => {
      if (!drag.current) return;
      drag.current = null;
      setDragging(false);
      setWidth((w) => { keepWidth(w); return w; });
    },
    onDoubleClick: () => { setWidth(0); keepWidth(0); },
  };
  const toggleFull = () => setFull((f) => { keepFull(!f); return !f; });

  // (what the sidebar leaves: half for the chat, half for the panel)
  const room = () => (typeof window === "undefined" ? 0
    : window.innerWidth - (document.querySelector(".app-sidebar")?.getBoundingClientRect().width || 0) - 24);
  const [avail, setAvail] = useState(room);
  useEffect(() => {
    if (!open) return;
    const on = () => setAvail(room());
    on();
    window.addEventListener("resize", on);
    return () => window.removeEventListener("resize", on);
  }, [open]);
  const docked = open && !full && avail >= 2 * DOCK_HALF;
  const dockWidth = Math.min(620, Math.round(avail / 2));
  useEffect(() => {
    if (!docked || !panelEl) return;
    const root = document.documentElement;
    root.classList.add("fp-docked");
    // (its layout width, as the App's own sizes are: not the zoomed one;
    // watched, so dragging its edge moves the chat's edge along)
    const set = () => root.style.setProperty("--fp-w", `${panelEl.offsetWidth}px`);
    set();
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(set) : null;
    ro?.observe(panelEl);
    return () => {
      ro?.disconnect();
      root.classList.remove("fp-docked");
      root.style.removeProperty("--fp-w");
    };
  }, [docked, panelEl]);
  // One panel beside the chat at a time: opening another closes this one.
  const token = useRef({});
  useEffect(() => {
    if (!open) return;
    const mine = token.current;
    window.dispatchEvent(new CustomEvent("myco-fp-open", { detail: mine }));
    const on = (e: Event) => { if ((e as CustomEvent).detail !== mine) onOpenChange(false); };
    window.addEventListener("myco-fp-open", on);
    return () => window.removeEventListener("myco-fp-open", on);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const fullLabel = full ? L("退出全屏", "Exit full screen") : L("全屏", "Full screen");
  return (
    // Never modal: Radix draws a modal and a non-modal panel as different
    // components, so switching between them (full screen, a window too
    // narrow to dock) would mount it afresh and reload a page in it. The
    // scrim is ours, and a click on it closes the panel as before.
    <Dialog.Root open={open} onOpenChange={onOpenChange} modal={false}>
      <Dialog.Portal forceMount={keepMounted || undefined}>
        {!docked && open && <div className="app-portal fp-scrim" onClick={() => onOpenChange(false)} aria-hidden />}
        <Dialog.Content ref={setPanel} forceMount={keepMounted || undefined} className={cn("app-portal fp-panel", full && "is-full", docked && "is-docked", dragging && "is-dragging", className)}
          style={!full && width ? { width: `min(${width}px, calc(100% - 32px))` } : docked ? { width: dockWidth } : undefined}
          // Beside the chat, working in the chat does not close it; Esc
          // does, from the panel only (in the chat's box it is the box's).
          onInteractOutside={(e) => { if (docked || (keepOpenOn && e.target instanceof Element && e.target.closest(keepOpenOn))) e.preventDefault(); }}
          // (a picture opened from it, full size, takes Esc for itself)
          onEscapeKeyDown={(e) => { if ((docked && !panel.current?.contains(document.activeElement)) || document.querySelector(".lightbox")) e.preventDefault(); }}>
          {!full && (
            <div className="fp-edge" role="separator" aria-orientation="vertical" aria-label={L("拖动调整宽度", "Drag to resize")}
              title={L("拖动调整宽度，双击恢复", "Drag to resize; double-click to reset")} {...edge} onPointerCancel={edge.onPointerUp} />
          )}
          <div className="fp-head" onDoubleClick={(e) => { if (!(e.target as HTMLElement).closest("button")) toggleFull(); }}>
            <div className="fp-titles">
              <div className="fp-title-line"><Dialog.Title asChild><h3 title={title}>{title}</h3></Dialog.Title>{titleHint && <span className="fp-title-hint" role="img" aria-label={titleHint} title={titleHint} />}</div>
              <Dialog.Description asChild><p>{about}</p></Dialog.Description>
            </div>
            {head}
            <div className="fp-tools">
              {tools}
              <button type="button" className="app-btn app-btn-plain fp-full-btn" onClick={toggleFull} title={fullLabel} aria-label={fullLabel} aria-pressed={full}>
                {full ? <Minimize2 /> : <Maximize2 />}
              </button>
              {onClose ? (
                <button type="button" className="app-btn app-btn-plain" onClick={onClose} title={closeLabel || L("关闭", "Close")} aria-label={closeLabel || L("关闭", "Close")}><X /></button>
              ) : (
                <Dialog.Close asChild>
                  <button type="button" className="app-btn app-btn-plain" title={L("关闭", "Close")} aria-label={L("关闭", "Close")}><X /></button>
                </Dialog.Close>
              )}
            </div>
          </div>
          <div className={cn("fp-body", bodyClass)}>{children}</div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/** A text file read in the App, with Save, and what changed since its
 *  previous version when there is one. */
export function FilePreview({ hubId, file, version, open, onOpenChange }: {
  hubId: string;
  file: Attachment;
  version?: Version;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [text, setText] = useState<string | null>(null);
  const [prevText, setPrevText] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [view, setView] = useState<"file" | "source" | "changes">("file");
  const [saved, setSaved] = useState(false);
  // The outline beside a document: on unless turned off (kept on this
  // computer); in a narrow panel it is a list over the page, opened by hand.
  const [outline, setOutline] = useState(keptOutline);
  const [peek, setPeek] = useState(false);
  const [heads, setHeads] = useState(0);
  const [wide, setWide] = useState(true);
  const prev = version?.prev;

  useEffect(() => {
    if (!open) return;
    let live = true;
    setText(null); setPrevText(null); setError(""); setView("file"); setSaved(false); setPeek(false); setHeads(0);
    readText(hubId, file.file_id).then((t) => live && setText(t), (e) => live && setError((e as Error).message));
    if (prev) readText(hubId, prev.file_id).then((t) => live && setPrevText(t), () => undefined);
    return () => { live = false; };
  }, [open, hubId, file.file_id, prev]);

  const changes = useMemo(() => (view === "changes" && text !== null && prevText !== null ? diffLines(prevText, text) : null), [view, text, prevText]);
  const md = isMarkdown(file);
  const html = isHtml(file);
  // What it can be seen as: a page and its source, and the changes since
  // the version before.
  const views: { key: "file" | "source" | "changes"; label: string }[] = [
    { key: "file", label: html ? L("页面", "Page") : prev ? L("这一版", "This version") : "" },
    ...(html ? [{ key: "source" as const, label: L("源码", "Source") }] : []),
    ...(prev && prevText !== null ? [{ key: "changes" as const, label: L("和上一版比", "Changes since the last") }] : []),
  ];
  const save = async () => {
    try { await appApi.saveAttachment(hubId, file.file_id); setSaved(true); } catch (e) { setError((e as Error).message); }
  };

  const about = [bytes(file.size), version && version.n > 1 ? L(E`第 ${version.n} 版`, E`version ${version.n}`) : ""].filter(Boolean).join(" · ");
  return (
    <DockPanel open={open} onOpenChange={onOpenChange} title={file.name} about={about}
      bodyClass={cn(md && view === "file" && "is-doc", md && view === "file" && text !== null && !error && "has-outline", html && view === "file" && "is-page")}
      head={views.length > 1 && text !== null && (
        <div className="seg seg-sm fp-views" role="tablist" aria-label={L("看什么", "Show")}>
          {views.map((v) => (
            <button key={v.key} type="button" role="tab" aria-selected={view === v.key} className={cn("seg-btn", view === v.key && "active")} onClick={() => setView(v.key)}>
              {v.label}
            </button>
          ))}
        </div>
      )}
      tools={(<>
        {md && view === "file" && heads > 1 && (() => {
          const shown = wide ? outline : peek;
          const label = shown ? L("收起目录", "Hide contents") : L("目录", "Contents");
          return <button type="button" className="app-btn app-btn-plain" data-testid="doc-outline-toggle" aria-pressed={shown} title={label} aria-label={label}
            onClick={() => { if (wide) setOutline((o) => { keepOutline(!o); return !o; }); else setPeek((o) => !o); }}><ListTree /></button>;
        })()}
        <button type="button" className="app-btn app-btn-plain" onClick={() => void save()}
          title={saved ? L("已存到「下载」", "Saved to Downloads") : L("存到「下载」", "Save to Downloads")}
          aria-label={saved ? L("已存到「下载」", "Saved to Downloads") : L("存到「下载」", "Save to Downloads")}>
          {saved ? <Check /> : <Download />}
        </button>
      </>)}>
      {error ? <p className="fp-note">{error}</p>
        : text === null ? <FileLoading name={file.name} />
        : changes ? (
          <pre className="fp-diff">{changes.map((l, k) => (
            <span key={k} className={cn("fp-line", `is-${l.kind}`)}>{l.kind === "add" ? "+ " : l.kind === "del" ? "− " : "  "}{l.text}{"\n"}</span>
          ))}</pre>
        ) : md && view === "file" ? <OutlinedDoc text={text} side={outline} peek={peek} onPeek={setPeek} onHeads={setHeads} onWide={setWide} />
        // A page as a page, in a frame of its own that runs nothing.
        : html && view === "file" ? <iframe className="fp-frame" title={file.name} sandbox="allow-same-origin" referrerPolicy="no-referrer" srcDoc={pageDoc(text)}
            // (no scripts run in it; same origin only so its links
            // can be opened from here: the sandbox lets none open)
            onLoad={(e) => e.currentTarget.contentDocument?.addEventListener("click", (ev) => { handleLinkClick(ev); })} />
        : <pre className="fp-code">{text}</pre>}
    </DockPanel>
  );
}

const OUTLINE_KEY = "myco-preview-outline";
const keptOutline = () => { try { return localStorage.getItem(OUTLINE_KEY) !== "0"; } catch { return true; } };
const keepOutline = (on: boolean) => { try { localStorage.setItem(OUTLINE_KEY, on ? "1" : "0"); } catch { /* not kept */ } };
/** Below this width the outline does not sit beside the text. */
const OUTLINE_SIDE_MIN = 640;

type Head = { el: HTMLElement; text: string; level: number };

/** A Markdown document with its outline: the headings (levels 1 to 3) down
 *  the left, the one being read marked as it scrolls, a click going to it.
 *  Beside the text when the panel is wide enough (and it is on); in a
 *  narrow one a list over the text, opened from the head's button, that
 *  closes once a heading is picked. With fewer than two headings there is
 *  none. */
function OutlinedDoc({ text, side, peek, onPeek, onHeads, onWide }: {
  text: string; side: boolean; peek: boolean;
  onPeek: (on: boolean) => void; onHeads: (n: number) => void; onWide: (wide: boolean) => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const nav = useRef<HTMLElement>(null);
  const [heads, setHeads] = useState<Head[]>([]);
  const [active, setActive] = useState(0);
  const [wide, setWide] = useState(true);

  useEffect(() => {
    const root = scroller.current;
    if (!root) return;
    const found = [...root.querySelectorAll<HTMLElement>(".md h1, .md h2, .md h3")]
      .map((el) => ({ el, text: (el.textContent || "").trim(), level: Number(el.tagName[1]) }))
      .filter((h) => h.text);
    setHeads(found); setActive(0); onHeads(found.length);
  }, [text, onHeads]);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => { const w = el.clientWidth >= OUTLINE_SIDE_MIN; setWide(w); onWide(w); };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [onWide]);

  // The heading being read: the last one at or above the top of the view
  // (the last one when the end is reached).
  useEffect(() => {
    const root = scroller.current;
    if (!root || heads.length < 2) return;
    let frame = 0;
    const update = () => {
      frame = 0;
      const top = root.getBoundingClientRect().top + 24;
      let at = 0;
      heads.forEach((h, k) => { if (h.el.getBoundingClientRect().top <= top) at = k; });
      if (root.scrollTop + root.clientHeight >= root.scrollHeight - 2) at = heads.length - 1;
      setActive(at);
    };
    const onScroll = () => { if (!frame) frame = requestAnimationFrame(update); };
    root.addEventListener("scroll", onScroll, { passive: true });
    update();
    return () => { root.removeEventListener("scroll", onScroll); if (frame) cancelAnimationFrame(frame); };
  }, [heads]);

  // Keep the marked heading in sight in a long outline.
  useEffect(() => {
    const item = nav.current?.querySelector<HTMLElement>(`[data-k="${active}"]`);
    const list = nav.current;
    if (!item || !list) return;
    if (item.offsetTop < list.scrollTop || item.offsetTop + item.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = item.offsetTop - list.clientHeight / 3;
  }, [active]);

  const go = (k: number) => {
    const root = scroller.current, h = heads[k];
    if (!root || !h) return;
    const top = root.scrollTop + h.el.getBoundingClientRect().top - root.getBoundingClientRect().top - 12;
    const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    root.scrollTo({ top, behavior: still ? "auto" : "smooth" });
    setActive(k);
    onPeek(false);
  };

  const shown = heads.length > 1 && (wide ? side : peek);
  const least = heads.reduce((m, h) => Math.min(m, h.level), 6);
  return (
    <div ref={box} className="fp-outlined">
      {shown && (
        <nav ref={nav} className={cn("fp-outline", !wide && "is-peek")} aria-label={L("文档目录", "Contents")} data-testid="doc-outline">
          <div className="fp-outline-title">{L("目录", "Contents")}</div>
          {heads.map((h, k) => (
            <button key={k} type="button" data-k={k} className={cn("fp-outline-item", k === active && "is-on")} aria-current={k === active ? "location" : undefined}
              style={{ paddingLeft: 8 + (h.level - least) * 12 }} title={h.text} onClick={() => go(k)}>{h.text}</button>
          ))}
        </nav>
      )}
      <div ref={scroller} className="fp-doc-scroll" onClick={() => { if (peek) onPeek(false); }}>
        <div className="fp-doc"><Markdown text={text} /></div>
      </div>
    </div>
  );
}

/** While a file is fetched for the preview: the mushroom with its
 *  magnifying glass pacing (as search does), a line that changes every few
 *  seconds, and a hint when it takes long. */
function FileLoading({ name }: { name: string }) {
  const [t, setT] = useState(0);
  useEffect(() => {
    const started = Date.now();
    const id = window.setInterval(() => setT(Date.now() - started), 600);
    return () => window.clearInterval(id);
  }, []);
  const lines: [string, string][] = [
    [`正在翻找「${name}」…`, `Looking for "${name}"…`],
    ["从工作区里把它搬过来", "Carrying it over from the workspace"],
    ["拍拍灰，马上就好", "Dusting it off, nearly there"],
    ["一页一页理整齐", "Putting the pages in order"],
  ];
  const [zh, en] = t > 10_000 ? ["大文件要多等一会儿", "A big file takes a little longer"] : lines[Math.floor(t / 2200) % lines.length];
  return (
    <div className="fp-loading" role="status" aria-live="polite" data-testid="file-loading">
      <div className="seek-track"><span className="seek-walker"><SeekMushroom /></span></div>
      <span key={zh} className="work-verb fp-loading-line">{L(zh, en)}</span>
    </div>
  );
}

