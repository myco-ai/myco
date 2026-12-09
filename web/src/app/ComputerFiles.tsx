import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  ChevronLeft, ChevronRight, Columns3, Eye, EyeOff, File, FileArchive, FileCode, FileImage, FileText, FileType, Folder,
  LayoutGrid, Link2, List, RefreshCw, Search, X,
} from "lucide-react";
import { ApiError, appApi, type MachineFileEntry, type MachineFiles, type MachineImage } from "@/appapi";
import type { Machine } from "@/api";
import { ErrorText, type ErrorSummary } from "@/app/dialogs";
import { Markdown } from "@/app/Markdown";
import { CopyButton } from "@/app/copy";
import { OwnerConfirm, ownerToConfirm } from "@/app/OwnerConfirm";
import { bytes, cn, timeAgo } from "@/lib/utils";
import { L, E } from "@/lib/i18n";

/*
 * 文件: a computer's files, as a view of it beside its terminal, browsed
 * the way Finder does: icons, a list or columns, back and forward, the
 * keyboard, Quick Look. Read-only and for its owner: what the workspace
 * may start sessions in (its allowed folders, else its home), never a
 * credentials directory; a file shows at most its first 100 KB of text.
 * What it shows travels through the workspace, as terminal output does,
 * so a folder seen once shows again at once (and is asked again behind).
 */

type View = "icons" | "list" | "columns";
type SortKey = "name" | "kind" | "size" | "modified";
type Sort = { key: SortKey; desc: boolean };

const VIEW_KEY = "myco.files.view";
const SORT_KEY = "myco.files.sort";
/** A folder seen this recently is not asked again when shown. */
const FRESH_MS = 15_000;
// Thumbnails are asked again after this long.
const THUMBS_MS = 60_000;

/** A picture the computer sent, as an image source. */
function imageSrc(i: MachineImage): string {
  return `data:${i.type};base64,${i.data}`;
}

function stored<T>(key: string, fallback: T, ok: (v: unknown) => boolean): T {
  try {
    const v = JSON.parse(localStorage.getItem(key) || "null");
    return ok(v) ? (v as T) : fallback;
  } catch { return fallback; }
}
function store(key: string, v: unknown) {
  try { localStorage.setItem(key, JSON.stringify(v)); } catch { /* private window */ }
}

/** The separator a path there uses ("\\" for a Windows path outside home). */
const sepOf = (p: string) => (p.startsWith("~") || p.includes("/") || !p.includes("\\") ? "/" : "\\");
const join = (dir: string, name: string) => {
  const s = sepOf(dir);
  return dir.endsWith(s) ? dir + name : dir + s + name;
};
const baseName = (p: string) => p.split(/[\\/]/).filter(Boolean).pop() || p;
/** The allowed folder a path is in (the longest), and its parts below it. */
function crumbsOf(path: string, roots: string[]): { root: string; parts: string[] } {
  const inside = (r: string) => path === r || path.startsWith(r.endsWith(sepOf(r)) ? r : r + sepOf(r));
  const root = roots.filter(inside).sort((a, b) => b.length - a.length)[0] || path;
  return { root, parts: path.slice(root.length).split(/[\\/]/).filter(Boolean) };
}
/** The folders from its allowed folder down to path. */
function chainOf(path: string, roots: string[]): string[] {
  const { root, parts } = crumbsOf(path, roots);
  const out = [root];
  for (const p of parts) out.push(join(out[out.length - 1], p));
  return out;
}

// What a file is, from its name (the computer sends no type).
type Kind = "folder" | "md" | "text" | "code" | "image" | "archive" | "pdf" | "other";
const EXT: Record<string, Kind> = {};
for (const e of ["md", "markdown", "mdx"]) EXT[e] = "md";
for (const e of ["txt", "log", "csv", "tsv", "rtf", "ini", "conf", "cfg", "env"]) EXT[e] = "text";
for (const e of ["go", "ts", "tsx", "js", "jsx", "mjs", "cjs", "py", "rb", "rs", "java", "kt", "swift", "c", "h", "cc", "cpp", "hpp", "cs", "php", "sh", "bash", "zsh", "fish", "ps1", "json", "yaml", "yml", "toml", "xml", "html", "css", "scss", "sql", "lua", "vue", "svelte", "mod", "sum", "lock"]) EXT[e] = "code";
for (const e of ["png", "jpg", "jpeg", "gif", "webp", "svg", "heic", "bmp", "ico", "tiff"]) EXT[e] = "image";
for (const e of ["zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar", "dmg", "pkg", "deb", "rpm"]) EXT[e] = "archive";
EXT.pdf = "pdf";
const CODE_NAMES = new Set(["makefile", "dockerfile", "justfile", "gemfile", "procfile", "rakefile", ".gitignore", ".zshrc", ".bashrc", ".profile", ".editorconfig"]);
function kindOf(x: { name: string; dir?: boolean }): Kind {
  if (x.dir) return "folder";
  const n = x.name.toLowerCase();
  if (CODE_NAMES.has(n)) return "code";
  const dot = n.lastIndexOf(".");
  return (dot > 0 && EXT[n.slice(dot + 1)]) || (n === "readme" || n === "license" ? "text" : "other");
}
const KIND_ICON: Record<Kind, typeof File> = { folder: Folder, md: FileType, text: FileText, code: FileCode, image: FileImage, archive: FileArchive, pdf: FileText, other: File };
function kindLabel(x: MachineFileEntry): string {
  switch (kindOf(x)) {
    case "folder": return L("文件夹", "Folder");
    case "md": return "Markdown";
    case "text": return L("文本", "Text");
    case "code": return L("源代码", "Source code");
    case "image": return L("图像", "Image");
    case "archive": return L("压缩包", "Archive");
    case "pdf": return "PDF";
    default: {
      const dot = x.name.lastIndexOf(".");
      return dot > 0 ? L(E`${x.name.slice(dot + 1).toUpperCase()} 文件`, E`${x.name.slice(dot + 1).toUpperCase()} file`) : L("文件", "File");
    }
  }
}

/** Folders first, then by the column asked for (names as Finder sorts them). */
function sorted(entries: MachineFileEntry[], s: Sort): MachineFileEntry[] {
  const byName = (a: MachineFileEntry, b: MachineFileEntry) => a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" });
  const cmp = (a: MachineFileEntry, b: MachineFileEntry) => {
    switch (s.key) {
      case "size": return a.size - b.size || byName(a, b);
      case "modified": return Date.parse(a.modified) - Date.parse(b.modified) || byName(a, b);
      case "kind": return kindLabel(a).localeCompare(kindLabel(b)) || byName(a, b);
      default: return byName(a, b);
    }
  };
  return [...entries].sort((a, b) => (Number(!!b.dir) - Number(!!a.dir)) || (s.desc ? -cmp(a, b) : cmp(a, b)));
}

/** What a refusal means, for people. */
function summaryOf(e: unknown): ErrorSummary | null {
  if (!(e instanceof ApiError)) return null;
  if (e.code === "too_old") return { message: L("这台电脑上的 myco 还看不了文件。", "The myco on this computer can't show its files yet."), suggestion: L("先升级它的 myco（电脑页顶上一键升级）。", "Upgrade its myco first (the upgrade at the top of this page).") };
  if (e.code === "hub_too_old") return { message: L("工作区的 myco 还不支持看电脑的文件。", "This workspace can't show a computer's files yet."), suggestion: L("先升级工作区，再试。", "Upgrade the workspace, then try again.") };
  if (e.code === "permission_denied") return { message: L("只有这台电脑的主人能看它的文件。", "Only this computer's owner can look at its files.") };
  return null;
}

type Cached = { v: MachineFiles; at: number };

export function ComputerFiles({ hubId, machine }: { hubId: string; machine: Machine }) {
  // What the computer has answered, by path: "d:" folders, "f:" files.
  const cache = useRef(new Map<string, Cached>());
  const [, setTick] = useState(0);
  const got = (k: string) => cache.current.get(k)?.v;
  // Where you are: the folder shown, and the history ‹ › walk.
  const [dir, setDir] = useState("");
  const [hist, setHist] = useState<{ list: string[]; i: number }>({ list: [], i: -1 });
  const [sel, setSel] = useState<string | null>(null);
  const [view, setView] = useState<View>(() => stored(VIEW_KEY, "icons" as View, (v) => v === "icons" || v === "list" || v === "columns"));
  const [sort, setSort] = useState<Sort>(() => stored(SORT_KEY, { key: "name", desc: false } as Sort, (v) => !!v && typeof v === "object" && ["name", "kind", "size", "modified"].includes((v as Sort).key)));
  const [hidden, setHidden] = useState(false);
  const [filter, setFilter] = useState("");
  const [look, setLook] = useState(false);
  const [busy, setBusy] = useState(0);
  const [error, setError] = useState<unknown>(null);
  const [now, setNow] = useState(Date.now());
  const nav = useRef(0);
  const pane = useRef<HTMLDivElement>(null);
  const typed = useRef({ s: "", at: 0 });

  useEffect(() => { store(VIEW_KEY, view); }, [view]);
  useEffect(() => { store(SORT_KEY, sort); }, [sort]);

  const fetchOne = useCallback(async (path: string, read: boolean): Promise<MachineFiles> => {
    setBusy((n) => n + 1);
    try {
      const v = await appApi.machineFiles(hubId, machine.id, path, read);
      const at = Date.now();
      const p = read ? "f:" : "d:";
      cache.current.set(p + path, { v, at });
      cache.current.set(p + v.path, { v, at });
      setNow(at);
      setTick((n) => n + 1);
      return v;
    } finally {
      setBusy((n) => n - 1);
    }
  }, [hubId, machine.id]);

  /** Shows a folder: at once when seen before (asked again behind it when
   *  not fresh), else once it answers; select picks a row in it. */
  const go = useCallback(async (path: string, opts: { select?: string | null; push?: boolean } = {}) => {
    const n = ++nav.current;
    const push = opts.push ?? true;
    const show = (p: string) => {
      setDir(p);
      setSel(opts.select ?? null);
      setFilter("");
      if (push) setHist((h) => (h.list[h.i] === p ? h : { list: [...h.list.slice(0, h.i + 1), p], i: h.i + 1 }));
    };
    setError(null);
    const c = cache.current.get("d:" + path);
    if (c) {
      show(c.v.path);
      if (Date.now() - c.at < FRESH_MS) return;
    }
    try {
      const v = await fetchOne(path, false);
      if (n === nav.current && !c) show(v.path);
    } catch (e) {
      if (n === nav.current) setError(e);
    }
  }, [fetchOne]);

  // A new computer (or it came back): start at its first allowed folder.
  useEffect(() => {
    cache.current = new Map();
    setDir(""); setSel(null); setHist({ list: [], i: -1 }); setLook(false); setError(null);
    if (machine.online) void go("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hubId, machine.id, machine.online]);

  const cur = got("d:" + dir);
  const roots = cur?.roots || [];
  const shown = useCallback((v?: MachineFiles) => {
    const f = filter.trim().toLowerCase();
    return sorted((v?.entries || []).filter((x) => (hidden || !x.name.startsWith(".")) && (!f || x.name.toLowerCase().includes(f))), sort);
  }, [filter, hidden, sort]);
  const items = useMemo(() => shown(cur), [cur, shown]);
  const selItem = items.find((x) => x.name === sel) || null;
  const selPath = selItem ? join(dir, selItem.name) : "";
  const chain = useMemo(() => (dir && roots.length ? chainOf(dir, roots) : []), [dir, roots]);

  // Columns: each folder above this one is a column; ask for any not seen.
  useEffect(() => {
    if (view !== "columns") return;
    for (const p of chain) if (!cache.current.has("d:" + p)) { void fetchOne(p, false).catch(() => {}); break; }
  }, [view, chain, fetchOne, now]);

  // The file selected, shown by Quick Look or the columns' last column
  // (asked a moment after the selection settles, as arrows run through).
  const preview = selItem && !selItem.dir && (look || view === "columns") ? selPath : "";
  const previewed = preview ? got("f:" + preview) : undefined;
  const [previewError, setPreviewError] = useState<unknown>(null);

  // Pictures' thumbnails, asked of the computer once a folder with any is
  // shown (a computer too old to make them is not asked again).
  const thumbs = useRef(new Map<string, { at: number; v?: Record<string, MachineImage> }>());
  const noThumbs = useRef(false);
  useEffect(() => { thumbs.current = new Map(); noThumbs.current = false; }, [hubId, machine.id]);
  const thumbDirs = view === "columns" ? chain : dir ? [dir] : [];
  useEffect(() => {
    for (const p of thumbDirs) {
      const v = got("d:" + p);
      if (!v || noThumbs.current || !(v.entries || []).some((x) => !x.dir && kindOf(x) === "image")) continue;
      const t = thumbs.current.get(p);
      if (t && (!t.v || Date.now() - t.at < THUMBS_MS)) continue;
      thumbs.current.set(p, { at: Date.now(), v: t?.v });
      appApi.machineThumbs(hubId, machine.id, p).then(
        (r) => { thumbs.current.set(p, { at: Date.now(), v: r.thumbs || {} }); setTick((n) => n + 1); },
        (e) => { if (e instanceof ApiError && (e.code === "too_old" || e.code === "hub_too_old")) noThumbs.current = true; },
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [thumbDirs.join("\u0000"), now, hubId, machine.id]);
  const thumbOf = (at: string, name: string) => thumbs.current.get(at)?.v?.[name];
  useEffect(() => {
    setPreviewError(null);
    if (!preview || cache.current.has("f:" + preview)) return;
    const t = setTimeout(() => { fetchOne(preview, true).catch((e) => setPreviewError(e)); }, 180);
    return () => clearTimeout(t);
  }, [preview, fetchOne]);

  // Keep the selection in sight.
  useEffect(() => {
    if (!sel) return;
    pane.current?.querySelector<HTMLElement>(`[data-name="${CSS.escape(sel)}"].is-sel`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [sel, view, dir]);
  // Columns: the newest column in sight.
  useLayoutEffect(() => {
    if (view !== "columns") return;
    const el = pane.current?.querySelector<HTMLElement>(".pcf-cols");
    if (el) el.scrollLeft = el.scrollWidth;
  }, [view, chain.length, preview]);

  // As tall as the window leaves below it (as the terminal is).
  const box = useRef<HTMLDivElement>(null);
  const [tall, setTall] = useState(0);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const fit = () => {
      const scroller = el.closest(".app-scroll");
      const bottom = scroller ? scroller.getBoundingClientRect().bottom : window.innerHeight;
      const top = el.getBoundingClientRect().top + (scroller ? scroller.scrollTop : 0);
      // Rects are in zoomed pixels when the App is zoomed; a height is not.
      const unit = el.offsetHeight ? el.getBoundingClientRect().height / el.offsetHeight : 1;
      setTall(Math.max(380, Math.floor((bottom - top) / (unit || 1) - 20)));
    };
    fit();
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  }, [machine.online]);

  const parentOf = (p: string) => {
    const c = chainOf(p, roots);
    return c.length > 1 ? c[c.length - 2] : null;
  };
  const open = (x: MachineFileEntry) => {
    if (x.dir) void go(join(dir, x.name));
    else { setSel(x.name); setLook(true); }
  };
  const up = () => {
    const p = parentOf(dir);
    if (p) void go(p, { select: baseName(dir) });
  };
  const back = () => { if (hist.i > 0) { const p = hist.list[hist.i - 1]; setHist((h) => ({ ...h, i: h.i - 1 })); void go(p, { push: false }); } };
  const fwd = () => { if (hist.i < hist.list.length - 1) { const p = hist.list[hist.i + 1]; setHist((h) => ({ ...h, i: h.i + 1 })); void go(p, { push: false }); } };
  const refresh = () => {
    cache.current.delete("d:" + dir);
    if (preview) cache.current.delete("f:" + preview);
    void go(dir, { select: sel, push: false });
  };

  const move = (d: number) => {
    if (!items.length) return;
    const i = items.findIndex((x) => x.name === sel);
    const j = i < 0 ? (d > 0 ? 0 : items.length - 1) : Math.max(0, Math.min(items.length - 1, i + d));
    setSel(items[j].name);
  };
  /** Icons in one row of the grid (for ↑ ↓ there). */
  const perRow = () => {
    const tiles = pane.current?.querySelectorAll<HTMLElement>(".pcf-tile");
    if (!tiles || !tiles.length) return 1;
    const top = tiles[0].offsetTop;
    let n = 0;
    while (n < tiles.length && tiles[n].offsetTop === top) n++;
    return Math.max(1, n);
  };
  const onKey = (e: React.KeyboardEvent) => {
    if ((e.target as HTMLElement).tagName === "INPUT") return;
    const mod = e.metaKey || e.ctrlKey;
    const k = e.key;
    let done = true;
    if (k === " ") { if (selItem && !selItem.dir) setLook((v) => !v); else if (selItem) open(selItem); }
    else if (k === "Escape") { if (look) setLook(false); else setSel(null); }
    else if (mod && k === "ArrowUp") up();
    else if (mod && (k === "ArrowDown" || k === "o")) { if (selItem) open(selItem); }
    else if (mod && k === "[") back();
    else if (mod && k === "]") fwd();
    else if (k === "Enter") { if (selItem) open(selItem); }
    else if (k === "ArrowDown") move(view === "icons" && !look ? perRow() : 1);
    else if (k === "ArrowUp") move(view === "icons" && !look ? -perRow() : -1);
    else if (k === "ArrowRight") { if (view === "icons") move(1); else if (view === "columns" && selItem?.dir) void go(selPath); else done = false; }
    else if (k === "ArrowLeft") { if (view === "icons") move(-1); else if (view === "columns") up(); else done = false; }
    else if (k === "Home") { if (items.length) setSel(items[0].name); }
    else if (k === "End") { if (items.length) setSel(items[items.length - 1].name); }
    else if (k.length === 1 && !mod && !e.altKey) {
      // Typing a name's start selects it.
      const t = typed.current;
      t.s = (Date.now() - t.at < 800 ? t.s : "") + k.toLowerCase();
      t.at = Date.now();
      const hit = items.find((x) => x.name.toLowerCase().startsWith(t.s));
      if (hit) setSel(hit.name);
    } else done = false;
    if (done) e.preventDefault();
  };

  if (!machine.online) return (
    <div className="pcd-empty" data-testid="pc-files-away">
      <span>{L("这台电脑现在不在线，看不了它的文件。", "This computer is away: its files can't be shown now.")}</span>
    </div>
  );

  const { root, parts } = crumbsOf(dir, roots);
  const pathAt = (i: number) => parts.slice(0, i + 1).reduce((p, x) => join(p, x), root);
  const hiddenCount = (cur?.entries || []).filter((x) => x.name.startsWith(".")).length;
  const rowProps = (x: MachineFileEntry, at: string, inDir: boolean) => ({
    "data-name": x.name,
    role: "option" as const,
    "aria-selected": inDir && x.name === sel,
    title: join(at, x.name),
    onClick: () => { if (inDir) setSel(x.name); else void go(at, { select: x.name }); },
    onDoubleClick: () => { if (inDir) open(x); },
  });
  // A picture's thumbnail where the computer sent one, else its kind's icon.
  const icon = (x: MachineFileEntry, cls: string, at?: string) => {
    const k = kindOf(x);
    const t = at !== undefined && k === "image" ? thumbOf(at, x.name) : undefined;
    if (t) return <img className={cn("pcf-thumb", cls)} src={imageSrc(t)} alt="" draggable={false} />;
    const I = KIND_ICON[k];
    return <I className={cn(cls, `is-${k}`)} />;
  };
  const sortHead = (key: SortKey, label: string, cls?: string) => (
    <button type="button" className={cn("pcf-th", cls, sort.key === key && "is-on")} aria-sort={sort.key === key ? (sort.desc ? "descending" : "ascending") : "none"}
      onClick={() => setSort((s) => ({ key, desc: s.key === key ? !s.desc : key === "modified" || key === "size" }))}>
      {label}{sort.key === key && <ChevronRight className={cn("pcf-th-dir", sort.desc ? "is-desc" : "is-asc")} />}
    </button>
  );
  const fileBody = (v: MachineFiles | undefined, err: unknown, compact: boolean) => {
    if (err) return <ErrorText error={err} summary={summaryOf(err)} />;
    if (!v?.file) return <div className="pcf-wait"><span className="app-spinner" /></div>;
    const f = v.file;
    if (f.image) return (
      <div className={cn("pcf-img", compact && "is-compact")} data-testid="pc-file-image">
        <img src={imageSrc(f.image)} alt={baseName(v.path)} />
        {f.image.width && f.image.height ? <span className="pcf-img-size">{f.image.width} × {f.image.height}</span> : null}
      </div>
    );
    if (f.binary) return (
      <div className="pcf-nontext">
        {icon({ name: baseName(v.path), size: f.size, modified: f.modified }, "pcf-big")}
        <p>{L("这不是文本文件，这里不显示它的内容。", "This is not a text file, so its contents aren't shown here.")}</p>
      </div>
    );
    return (<>
      {f.truncated && <p className="pcf-note">{L("文件比较大，这里只显示前 100 KB。", "A large file: only its first 100 KB is shown.")}</p>}
      {kindOf({ name: v.path }) === "md" ? <div className={cn("pcf-md", compact && "is-compact")}><Markdown text={f.text || ""} zoom={false} /></div>
        : <pre className={cn("pcf-text mono", compact && "is-compact")}>{f.text || ""}</pre>}
    </>);
  };
  const meta = (x: { size: number; modified: string }) => `${bytes(x.size)} · ${L(E`${timeAgo(x.modified, now)}改过`, E`changed ${timeAgo(x.modified, now)}`)}`;

  return (
    <div ref={box} className="pcf" data-testid="pc-files" style={tall ? { height: tall } : undefined}>
      <div className="pcf-bar" role="toolbar" aria-label={L("文件", "Files")}>
        <div className="pcf-nav">
          <button type="button" className="pcf-tool" onClick={back} disabled={hist.i <= 0} title={L("后退（⌘[）", "Back (⌘[)")} aria-label={L("后退", "Back")}><ChevronLeft /></button>
          <button type="button" className="pcf-tool" onClick={fwd} disabled={hist.i >= hist.list.length - 1} title={L("前进（⌘]）", "Forward (⌘])")} aria-label={L("前进", "Forward")}><ChevronRight /></button>
        </div>
        <nav className="pcf-crumbs mono" aria-label={L("位置", "Location")} data-testid="pc-files-crumbs">
          {cur && <button type="button" className={cn(!parts.length && "is-cur")} onClick={() => void go(root)}>{root}</button>}
          {parts.map((x, i) => (
            <span key={i} className="pcf-crumb"><ChevronRight />
              <button type="button" className={cn(i === parts.length - 1 && "is-cur")} onClick={() => void go(pathAt(i), { select: parts[i + 1] ?? null })}>{x}</button>
            </span>
          ))}
        </nav>
        <div className="pcf-tools">
          <label className="pcf-find">
            <Search />
            <input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={L("筛选", "Filter")} aria-label={L("在这个文件夹里筛选", "Filter this folder")}
              onKeyDown={(e) => { if (e.key === "Escape") { setFilter(""); pane.current?.focus(); } if (e.key === "ArrowDown" || e.key === "Enter") { e.preventDefault(); pane.current?.focus(); if (items.length && !selItem) setSel(items[0].name); } }} />
            {filter && <button type="button" onClick={() => setFilter("")} aria-label={L("清除", "Clear")}><X /></button>}
          </label>
          <button type="button" className={cn("pcf-tool", hidden && "is-on")} onClick={() => setHidden((v) => !v)} aria-pressed={hidden}
            title={hidden ? L("不显示隐藏项", "Hide hidden items") : L("显示隐藏项", "Show hidden items")} aria-label={hidden ? L("不显示隐藏项", "Hide hidden items") : L("显示隐藏项", "Show hidden items")}>
            {hidden ? <Eye /> : <EyeOff />}
          </button>
          <div className="seg seg-sm pcf-views" role="radiogroup" aria-label={L("显示方式", "View")} data-testid="pc-files-views">
            {([["icons", LayoutGrid, L("图标", "Icons")], ["list", List, L("列表", "List")], ["columns", Columns3, L("分栏", "Columns")]] as const).map(([v, I, label]) => (
              <button key={v} type="button" role="radio" aria-checked={view === v} className={cn("seg-btn", view === v && "active")} onClick={() => { setView(v); pane.current?.focus(); }} title={label} aria-label={label}><I /></button>
            ))}
          </div>
          <button type="button" className="pcf-tool" title={L("刷新", "Refresh")} aria-label={L("刷新", "Refresh")} onClick={refresh} disabled={!cur}>
            <RefreshCw className={cn(busy > 0 && "pcf-spin")} />
          </button>
        </div>
      </div>
      <div className={cn("pcf-loading", busy > 0 && "is-on")} aria-hidden />

      {roots.length > 1 && (
        <div className="pcf-roots" role="tablist" aria-label={L("允许的文件夹", "Allowed folders")} data-testid="pc-files-roots">
          {roots.map((r) => (
            <button key={r} type="button" role="tab" aria-selected={r === root} className={cn("pcf-root mono", r === root && "is-on")} onClick={() => void go(r)}><Folder />{r}</button>
          ))}
        </div>
      )}

      {ownerToConfirm(error)
        ? <OwnerConfirm hubId={hubId} machine={machine} owner={ownerToConfirm(error)!} onDone={() => void go(dir)} />
        : <ErrorText error={error} summary={summaryOf(error)} onRetry={() => void go(dir)} />}

      <div className="pcf-body" onKeyDown={onKey}>
      <div ref={pane} className={cn("pcf-pane", `is-${view}`)} tabIndex={0} role="listbox" aria-label={dir || L("文件", "Files")}
        data-testid="pc-files-list"
        onMouseDown={(e) => { if (e.target === e.currentTarget) setSel(null); }}>
        {!cur ? (busy ? <div className="pcf-wait"><span className="app-spinner" /><span>{L("正在问这台电脑……", "Asking the computer…")}</span></div> : null)
          : !items.length ? (
            <div className="pcf-empty-dir">{filter ? L(E`没有名字里带「${filter}」的项`, E`Nothing named like “${filter}”`) : L("这个文件夹是空的。", "This folder is empty.")}</div>
          ) : view === "icons" ? (
            <div className="pcf-grid" onMouseDown={(e) => { if (e.target === e.currentTarget) setSel(null); }}>
              {items.map((x) => (
                <div key={x.name} className={cn("pcf-tile", x.name === sel && "is-sel", x.dir && "is-dir")} {...rowProps(x, dir, true)}>
                  <span className="pcf-tile-icon">{icon(x, "pcf-big", dir)}{x.link && <Link2 className="pcf-link-badge" />}</span>
                  <span className="pcf-tile-name">{x.name}</span>
                </div>
              ))}
            </div>
          ) : view === "list" ? (
            <div className="pcf-table">
              <div className="pcf-thead">
                {sortHead("name", L("名称", "Name"), "pcf-c-name")}
                {sortHead("modified", L("修改时间", "Date modified"), "pcf-c-when")}
                {sortHead("size", L("大小", "Size"), "pcf-c-size")}
                {sortHead("kind", L("种类", "Kind"), "pcf-c-kind")}
              </div>
              {items.map((x) => (
                <div key={x.name} className={cn("pcf-row", x.name === sel && "is-sel", x.dir && "is-dir")} {...rowProps(x, dir, true)}>
                  <span className="pcf-c-name">{icon(x, "pcf-icon", dir)}<span className="pcf-name mono">{x.name}</span>{x.link && <Link2 className="pcf-link" aria-label={L("链接", "Link")} />}</span>
                  <span className="pcf-c-when">{timeAgo(x.modified, now)}</span>
                  <span className="pcf-c-size">{x.dir ? "--" : bytes(x.size)}</span>
                  <span className="pcf-c-kind">{kindLabel(x)}</span>
                </div>
              ))}
            </div>
          ) : (
            <div className="pcf-cols">
              {chain.map((p, ci) => {
                const v = got("d:" + p);
                const last = ci === chain.length - 1;
                const pick = last ? sel : chain[ci + 1] ? baseName(chain[ci + 1]) : null;
                return (
                  <div key={p} className={cn("pcf-col", last && "is-last")}>
                    {!v ? <div className="pcf-wait"><span className="app-spinner" /></div> : (last ? items : shown(v)).map((x) => (
                      <div key={x.name} className={cn("pcf-crow", x.name === pick && (last ? "is-sel" : "is-path"), x.dir && "is-dir")}
                        {...rowProps(x, p, last)} onClick={() => { if (last && x.dir) void go(join(p, x.name)); else if (last) setSel(x.name); else if (x.dir) void go(join(p, x.name)); else void go(p, { select: x.name }); }}>
                        {icon(x, "pcf-icon", p)}<span className="pcf-name mono">{x.name}</span>
                        {x.dir && <ChevronRight className="pcf-crow-go" />}
                      </div>
                    ))}
                  </div>
                );
              })}
              {preview && (
                <div className="pcf-col pcf-col-preview" data-testid="pc-file">
                  <div className="pcf-pv-head">
                    {icon(selItem!, "pcf-pv-icon", dir)}
                    <b className="mono">{selItem!.name}</b>
                    <span>{kindLabel(selItem!)} · {meta(selItem!)}</span>
                  </div>
                  {fileBody(previewed, previewError, true)}
                </div>
              )}
            </div>
          )}
      </div>

        {look && selItem && !selItem.dir && (
          <div className="pcf-look" data-testid="pc-file" role="dialog" aria-label={selItem.name}>
            <header className="pcf-look-head">
              <button type="button" className="pcf-tool" onClick={() => { setLook(false); pane.current?.focus(); }} aria-label={L("关闭", "Close")} title={L("关闭（空格）", "Close (Space)")}><X /></button>
              <b className="mono">{selItem.name}</b>
              <span className="pcf-look-meta">{meta(selItem)}</span>
              <CopyButton value={selPath} />
            </header>
            <div className="pcf-look-body">{fileBody(previewed, previewError, false)}</div>
          </div>
        )}
      </div>

      <footer className="pcf-status">
        <span>{cur ? L(E`${items.length} 项`, items.length === 1 ? "1 item" : E`${items.length} items`) : ""}{!hidden && hiddenCount > 0 ? L(E`，另有 ${hiddenCount} 个隐藏项`, E`, ${hiddenCount} hidden`) : ""}{cur?.more ? L("（只列了前 500 项）", " (only the first 500 listed)") : ""}</span>
        <span className="pcf-status-sel">{selItem ? `${selItem.name}${selItem.dir ? "" : ` · ${bytes(selItem.size)}`}` : ""}</span>
        <span className="pcf-status-note" title={L("凭据目录（~/.ssh 这类）不显示。", "Credentials directories (~/.ssh and the like) are never shown.")}>{L("只读 · 只有你能看", "Read-only · only you can see it")}</span>
      </footer>
    </div>
  );
}
