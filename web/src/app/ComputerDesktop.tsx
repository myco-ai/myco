import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { Grip, LayoutGrid, Maximize2, Minimize2, Minus, Palette, Search, Square, X, type LucideIcon } from "lucide-react";
import { appApi } from "@/appapi";
import { cn } from "@/lib/utils";
import { L } from "@/lib/i18n";

/** One "app" on the desktop: what used to be a tab of the computer's page. */
export type DesktopApp<K extends string> = { key: K; label: string; n?: number; icon: LucideIcon; tint: string;
  /** a red badge on its icon: only for what asks to be dealt with (not a
   *  plain count, which would only nag) */
  badge?: number;
  /** on the desktop only (no tab of its own) */
  desktopOnly?: boolean;
  /** its panel is a whole app of its own (files, a terminal): edge to edge
   *  in the window, its toolbar one with the title bar */
  bare?: boolean };

type Win<K> = { key: K; x: number; y: number; w: number; h: number; max: boolean; min: boolean };

/** The look follows the computer's own system, as close as it can without
 *  its logos: macOS (a translucent menu bar, icons on the right, a dock that
 *  magnifies), Windows 11 (a centred taskbar with a Start menu, the clock
 *  over the date, Fluent caption buttons) or GNOME (a black top bar with the
 *  clock in the middle, an app grid, round header-bar buttons). */
export type DesktopLook = "mac" | "linux" | "windows";

// ("system": the one that system ships with, in spirit)
const WALLPAPERS = ["system", "dawn", "lagoon", "moss", "dusk"] as const;
type Wallpaper = typeof WALLPAPERS[number];
const WALLPAPER_KEY = "myco.pc.wallpaper";
function savedWallpaper(): Wallpaper {
  try { const v = localStorage.getItem(WALLPAPER_KEY); if (WALLPAPERS.includes(v as Wallpaper)) return v as Wallpaper; } catch { /* private window */ }
  return "system";
}

const NARROW = 640; // under this, windows always fill the desktop
const TASKBAR = 46; // a Windows taskbar's height (app.css .pcdk-taskbar)
// What in a title bar (or an app's own toolbar standing in for one) is a
// control, not a place to grab the window by.
const INTERACTIVE = "button, input, select, textarea, a, label, [role=tab], [role=button], [contenteditable=true]";
// An app's own toolbar that stands in for the title bar (bare apps).
const APP_BAR = ".pcf-bar, .pcd-term-bar, .pccon-bar";

/** A computer's page as a small desktop of its own (app-ui.md 6.x, 电脑 ›
 *  桌面视图): wallpaper, its apps as icons, each opening in a window that
 *  moves, resizes, minimizes and maximizes. The windows show the same
 *  panels as the tabs; nothing here works differently. */
export function ComputerDesktop<K extends string>({ apps, render, focus, ask, onFocus, look, name, status, clockNow }: {
  apps: DesktopApp<K>[];
  render: (key: K) => ReactNode;
  /** the app asked for (a tab chosen elsewhere: the health line, a terminal's 打开) */
  focus: K; ask: number;
  onFocus: (key: K) => void;
  look: DesktopLook; name: string;
  /** a few words about the computer for the bar: online, load */
  status: ReactNode;
  clockNow: number;
}) {
  const desk = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 900, h: 560 });
  const [wins, setWins] = useState<Win<K>[]>([]);
  const [picked, setPicked] = useState<K | null>(null);
  const [wallpaper, setWallpaper] = useState<Wallpaper>(savedWallpaper);
  // The dock (or taskbar) hides itself: it slides up when the pointer
  // reaches the bottom edge, and shows for a moment at first so it is found.
  const [dock, setDock] = useState(true);
  const dockTimer = useRef<ReturnType<typeof setTimeout>>();
  const showDock = () => { clearTimeout(dockTimer.current); setDock(true); };
  const hideDock = (ms = 450) => { clearTimeout(dockTimer.current); dockTimer.current = setTimeout(() => setDock(false), ms); };
  useEffect(() => { hideDock(1800); return () => clearTimeout(dockTimer.current); }, []); // eslint-disable-line react-hooks/exhaustive-deps
  // Full screen: the desktop takes the whole screen (the App's own window
  // full screen, else the browser's); Esc or the button leaves it.
  const [full, setFull] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!full) return;
    let winFull = false, gone = false;
    appApi.info().then((i) => {
      if (gone) return;
      if (i?.fullscreen) { winFull = true; void appApi.windowFullscreen(true).catch(() => undefined); }
      else if (!document.fullscreenElement) void document.documentElement.requestFullscreen?.()?.catch(() => undefined);
    }).catch(() => { if (!gone && !document.fullscreenElement) void document.documentElement.requestFullscreen?.()?.catch(() => undefined); });
    // Esc leaves it, unless something inside takes Esc (a terminal, a field, a dialog).
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.isComposing) return;
      if (document.querySelector(".app-modal, .app-menu, .lightbox, [data-radix-popper-content-wrapper]")) return;
      const at = document.activeElement as HTMLElement | null;
      if (at?.closest(".pcdk-win-body, input, textarea, [contenteditable=true]")) return;
      e.preventDefault(); e.stopPropagation(); setFull(false);
    };
    let was = !!document.fullscreenElement;
    const changed = () => { const now = !!document.fullscreenElement; if (was && !now && !winFull) setFull(false); was = now; };
    window.addEventListener("keydown", key, true);
    document.addEventListener("fullscreenchange", changed);
    document.documentElement.classList.add("is-pcdk-full");
    return () => {
      gone = true;
      document.documentElement.classList.remove("is-pcdk-full");
      window.removeEventListener("keydown", key, true);
      document.removeEventListener("fullscreenchange", changed);
      if (winFull) void appApi.windowFullscreen(false).catch(() => undefined);
      else if (document.fullscreenElement) void document.exitFullscreen?.()?.catch(() => undefined);
    };
  }, [full]);
  const drag = useRef<{ key: K; mode: "move" | "size"; sx: number; sy: number; ox: number; oy: number; ow: number; oh: number; zoom: number } | null>(null);
  useLayoutEffect(() => {
    const el = desk.current; if (!el) return;
    const measure = () => setSize({ w: el.clientWidth, h: el.clientHeight });
    measure();
    const ro = new ResizeObserver(measure); ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const narrow = size.w < NARROW;
  const top = 0; // the menu bar sits above the desk, not on it
  // The dock hides itself (windows get the whole height); a Windows taskbar
  // stays, as on Windows, and windows keep clear of it.
  const bottom = look === "windows" ? TASKBAR : 0;
  const areaOf = (w: number, h: number) => ({ w, h: Math.max(200, h - top - bottom) });
  const area = areaOf(size.w, size.h);
  const known = (k: K) => apps.some((a) => a.key === k);
  const open = (key: K) => {
    if (!known(key)) return;
    // (measured now: the first open runs before the size above is set)
    const area = areaOf(desk.current?.clientWidth || size.w, desk.current?.clientHeight || size.h);
    setWins((ws) => {
      const was = ws.find((w) => w.key === key);
      if (was) return [...ws.filter((w) => w.key !== key), { ...was, min: false }];
      const n = ws.length % 6;
      // New windows open clear of the icons' columns, so they stay reachable.
      const perColumn = Math.max(1, Math.floor((area.h - 24) / 94));
      const icons = 16 + Math.ceil(apps.length / perColumn) * 90;
      const room = area.w - icons - 16;
      const w = Math.min(Math.max(520, Math.round(area.w * 0.7)), Math.max(360, room));
      const h = Math.min(Math.max(360, Math.round(area.h * 0.82)), area.h - 16);
      // (a Mac keeps its icons on the right)
      const from = look === "mac" ? 16 : icons;
      const x = Math.min(from + Math.max(0, Math.round((room - w) / 2)) + n * 28, area.w - w - 8);
      const y = Math.min(top + Math.max(8, Math.round((area.h - h) / 2) - 20 + n * 24), top + area.h - h - 8);
      return [...ws, { key, x, y, w, h, max: false, min: false }];
    });
    setPicked(key);
    onFocus(key);
  };
  // The app asked for opens (or comes to the front): only when asked (the
  // health line, a terminal's 打开); the desktop itself opens with none.
  const seenAsk = useRef(ask);
  useEffect(() => {
    if (ask === seenAsk.current) return;
    seenAsk.current = ask;
    open(focus);
  }, [ask]); // eslint-disable-line react-hooks/exhaustive-deps
  const front = [...wins].reverse().find((w) => !w.min)?.key;
  const raise = (key: K) => { if (front !== key) setWins((ws) => { const w = ws.find((x) => x.key === key); return w ? [...ws.filter((x) => x.key !== key), w] : ws; }); onFocus(key); };
  const close = (key: K) => setWins((ws) => ws.filter((w) => w.key !== key));
  const minimize = (key: K) => setWins((ws) => ws.map((w) => (w.key === key ? { ...w, min: true } : w)));
  const toggleMax = (key: K) => setWins((ws) => ws.map((w) => (w.key === key ? { ...w, max: !w.max } : w)));
  const fromDock = (key: K) => {
    const w = wins.find((x) => x.key === key);
    if (w && !w.min && front === key) minimize(key); else open(key);
  };
  const startDrag = (e: ReactPointerEvent, w: Win<K>, mode: "move" | "size") => {
    if (e.button !== 0 || w.max || narrow) return;
    if (mode === "move" && (e.target as HTMLElement).closest(INTERACTIVE)) return;
    e.preventDefault();
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    // Pointer moves are in screen pixels; the App's text size zooms the
    // page, so a window follows the pointer only once they are scaled back.
    const el = desk.current;
    const zoom = el && el.offsetWidth ? el.getBoundingClientRect().width / el.offsetWidth || 1 : 1;
    drag.current = { key: w.key, mode, sx: e.clientX, sy: e.clientY, ox: w.x, oy: w.y, ow: w.w, oh: w.h, zoom };
    raise(w.key);
  };
  const moveDrag = (e: ReactPointerEvent) => {
    const d = drag.current; if (!d) return;
    const dx = (e.clientX - d.sx) / d.zoom, dy = (e.clientY - d.sy) / d.zoom;
    setWins((ws) => ws.map((w) => {
      if (w.key !== d.key) return w;
      if (d.mode === "size") return { ...w, w: Math.max(360, Math.min(d.ow + dx, size.w - w.x)), h: Math.max(240, Math.min(d.oh + dy, top + area.h - w.y)) };
      // Its title bar always stays reachable.
      return { ...w, x: Math.min(Math.max(d.ox + dx, 80 - w.w), size.w - 80), y: Math.min(Math.max(d.oy + dy, top), top + area.h - 34) };
    }));
  };
  const endDrag = () => { drag.current = null; };
  const nextWallpaper = () => {
    const v = WALLPAPERS[(WALLPAPERS.indexOf(wallpaper) + 1) % WALLPAPERS.length];
    setWallpaper(v);
    try { localStorage.setItem(WALLPAPER_KEY, v); } catch { /* private window */ }
  };
  const appOf = (k: K) => apps.find((a) => a.key === k)!;
  const at = new Date(clockNow);
  const clock = at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  const date = look === "windows" ? at.toLocaleDateString([], { year: "numeric", month: "numeric", day: "numeric" })
    : at.toLocaleDateString([], look === "mac" ? { month: "short", day: "numeric", weekday: "short" } : { month: "short", day: "numeric" });
  // The Start menu (Windows) or the app grid (GNOME): every app, to find by name.
  const [launcher, setLauncher] = useState(false);
  const [find, setFind] = useState("");
  const launch = (k: K) => { setLauncher(false); setFind(""); open(k); };
  const tile = (a: DesktopApp<K>, small?: boolean) => (
    <span className={cn("pcdk-tile", small && "is-small")} style={{ "--tint": a.tint } as CSSProperties} aria-hidden>
      <a.icon />
      {a.badge !== undefined && a.badge > 0 && <i className="pcdk-badge">{a.badge}</i>}
    </span>
  );
  const fullButton = <button type="button" className="pcdk-bar-btn" onClick={() => setFull((f) => !f)} title={full ? L("退出全屏（Esc）", "Exit full screen (Esc)") : L("全屏", "Full screen")} aria-label={full ? L("退出全屏", "Exit full screen") : L("全屏", "Full screen")} aria-pressed={full} data-testid="pc-desktop-full">{full ? <Minimize2 /> : <Maximize2 />}</button>;
  const wallpaperButton = <button type="button" className="pcdk-bar-btn" onClick={nextWallpaper} title={L("换壁纸", "Change wallpaper")} aria-label={L("换壁纸", "Change wallpaper")} data-testid="pc-desktop-wallpaper"><Palette /></button>;
  const winButtons = (w: Win<K>) => {
    const label = appOf(w.key).label;
    const buttons = [
      { k: "close", icon: X, title: L("关闭", "Close"), on: () => close(w.key) },
      { k: "min", icon: Minus, title: L("最小化", "Minimize"), on: () => minimize(w.key) },
      { k: "max", icon: Square, title: w.max ? L("还原", "Restore") : L("最大化", "Maximize"), on: () => toggleMax(w.key) },
    ];
    const ordered = look === "mac" ? buttons : [buttons[1], buttons[2], buttons[0]];
    return <span className="pcdk-win-btns">{ordered.map((b) => (
      <button key={b.k} type="button" className={`pcdk-win-btn is-${b.k}`} title={b.title} aria-label={`${b.title} ${label}`} data-testid={`pc-window-${b.k}`}
        onClick={(e) => { e.stopPropagation(); b.on(); }}><b.icon /></button>
    ))}</span>;
  };
  const launcherButton = (
    <button type="button" className={cn("pcdk-start", launcher && "is-on")} onClick={() => setLauncher((v) => !v)} aria-expanded={launcher}
      title={look === "windows" ? L("开始", "Start") : L("显示应用", "Show apps")} aria-label={look === "windows" ? L("开始", "Start") : L("显示应用", "Show apps")} data-testid="pc-desktop-start">
      {look === "windows" ? <LayoutGrid /> : <Grip />}
    </button>
  );
  const found = apps.filter((a) => !find.trim() || a.label.toLowerCase().includes(find.trim().toLowerCase()));
  const dockApps = (small: boolean) => apps.map((a) => {
    const w = wins.find((x) => x.key === a.key);
    return <button key={a.key} type="button" className={cn("pcdk-dock-app", w && "is-open", w && !w.min && front === a.key && "is-front")} aria-label={a.label} data-label={a.label}
      title={small ? a.label : undefined} onClick={() => fromDock(a.key)} data-testid={`pc-dock-${a.key}`}>{tile(a, small)}</button>;
  });
  return (
    <div ref={root} className={cn("pcdk", `is-${look}`, `wp-${wallpaper}`, narrow && "is-narrow", full && "is-full")} data-testid="pc-desktop"
      onKeyDown={(e) => { if (e.key === "Escape" && launcher) { e.stopPropagation(); setLauncher(false); } }}>
      {look === "mac" && (
        // A Mac's menu bar: the front app in bold, the status items, the date and time.
        <div className="pcdk-menubar">
          <b className="pcdk-menubar-name">{front ? appOf(front).label : name}</b>
          {front && <span className="pcdk-menubar-app">{name}</span>}
          <span className="pcdk-menubar-gap" />
          <span className="pcdk-menubar-status">{status}</span>
          {wallpaperButton}
          {fullButton}
          <span className="pcdk-clock"><span className="pcdk-date">{date}</span> {clock}</span>
        </div>
      )}
      {look === "linux" && (
        // GNOME's top bar: the app grid on the left, the clock in the middle, the status on the right.
        <div className="pcdk-menubar">
          {launcherButton}
          <b className="pcdk-menubar-name">{front ? appOf(front).label : name}</b>
          <span className="pcdk-menubar-gap" />
          <span className="pcdk-clock pcdk-clock-mid"><span className="pcdk-date">{date}</span> {clock}</span>
          <span className="pcdk-menubar-gap" />
          <span className="pcdk-menubar-status">{status}</span>
          {wallpaperButton}
          {fullButton}
        </div>
      )}
      <div className="pcdk-desk" ref={desk} onPointerDown={(e) => { if (e.target === e.currentTarget) { setPicked(null); setLauncher(false); } }}>
        <div className="pcdk-icons" role="list" aria-label={L("应用", "Apps")} >
          {apps.map((a) => (
            <button key={a.key} type="button" role="listitem" className={cn("pcdk-icon", picked === a.key && "is-picked")} data-testid={`pc-app-${a.key}`}
              onClick={() => (narrow ? open(a.key) : setPicked(a.key))} onDoubleClick={() => open(a.key)}
              onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); open(a.key); } }}
              title={L("双击打开", "Double-click to open")}>
              {tile(a)}
              <span className="pcdk-icon-label">{a.label}</span>
            </button>
          ))}
        </div>
        {wins.map((w, i) => {
          const a = appOf(w.key);
          if (!a) return null;
          const max = w.max || narrow;
          const style: CSSProperties = max ? { left: 0, top, width: size.w, height: area.h, zIndex: 10 + i } : { left: w.x, top: w.y, width: w.w, height: w.h, zIndex: 10 + i };
          return (
            <section key={w.key} className={cn("pcdk-win", front === w.key && "is-front", max && "is-max", w.min && "is-min", a.bare && "is-bare")} style={style}
              role="dialog" aria-label={a.label} data-testid={`pc-window-${w.key}`} onPointerDown={() => raise(w.key)}>
              {a.bare ? (
                // Its own toolbar is the title bar: the window's buttons sit in
                // its corner, and it moves the window (as Finder's, Explorer's).
                <header className="pcdk-win-bar is-overlay" onPointerDown={(e) => startDrag(e, w, "move")} onPointerMove={moveDrag} onPointerUp={endDrag} onPointerCancel={endDrag}>
                  {winButtons(w)}
                </header>
              ) : (
                <header className="pcdk-win-bar" onPointerDown={(e) => startDrag(e, w, "move")} onPointerMove={moveDrag} onPointerUp={endDrag} onPointerCancel={endDrag}
                  onDoubleClick={(e) => { if (!(e.target as HTMLElement).closest(INTERACTIVE)) toggleMax(w.key); }}>
                  {look === "mac" && winButtons(w)}
                  <span className="pcdk-win-title">{look === "windows" && tile(a, true)}{a.label}</span>
                  {look !== "mac" && winButtons(w)}
                </header>
              )}
              <div className="pcdk-win-body"
                {...(a.bare ? {
                  onPointerDown: (e: ReactPointerEvent) => { if ((e.target as HTMLElement).closest(APP_BAR)) startDrag(e, w, "move"); },
                  onPointerMove: moveDrag, onPointerUp: endDrag, onPointerCancel: endDrag,
                  onDoubleClick: (e: ReactMouseEvent) => { const t = e.target as HTMLElement; if (t.closest(APP_BAR) && !t.closest(INTERACTIVE)) toggleMax(w.key); },
                } : {})}>{render(w.key)}</div>
              {!max && <span className="pcdk-win-size" onPointerDown={(e) => startDrag(e, w, "size")} onPointerMove={moveDrag} onPointerUp={endDrag} onPointerCancel={endDrag} aria-hidden />}
            </section>
          );
        })}
        {launcher && look !== "mac" && (
          // Windows' Start menu, or GNOME's app grid over the desk.
          <div className="pcdk-launcher" role="dialog" aria-label={look === "windows" ? L("开始", "Start") : L("应用", "Apps")} data-testid="pc-desktop-launcher">
            <label className="pcdk-launcher-find">
              <Search />
              <input autoFocus value={find} onChange={(e) => setFind(e.target.value)} placeholder={L("搜索应用", "Search apps")} aria-label={L("搜索应用", "Search apps")}
                onKeyDown={(e) => { if (e.key === "Enter" && found[0]) launch(found[0].key); }} />
            </label>
            {look === "windows" && <div className="pcdk-launcher-head">{L("已固定", "Pinned")}</div>}
            <div className="pcdk-launcher-grid">
              {found.map((a) => (
                <button key={a.key} type="button" className="pcdk-launcher-app" onClick={() => launch(a.key)} data-testid={`pc-launch-${a.key}`}>
                  {tile(a)}<span>{a.label}</span>
                </button>
              ))}
              {!found.length && <p className="pcdk-launcher-none">{L("没有这个应用。", "No app by that name.")}</p>}
            </div>
            {look === "windows" && (
              <div className="pcdk-launcher-foot">
                <span className="pcdk-launcher-me"><i aria-hidden>{name.slice(0, 1).toUpperCase()}</i>{name}</span>
                <span className="pcdk-launcher-status">{status}</span>
              </div>
            )}
          </div>
        )}
        {look !== "windows" && <div className="pcdk-edge" onPointerEnter={showDock} aria-hidden />}
        {look === "windows" ? (
          // A Windows 11 taskbar: Start and the apps in the middle, the tray and the clock over the date on the right.
          <div className="pcdk-taskbar is-shown" data-testid="pc-desktop-dock">
            <span className="pcdk-taskbar-side" />
            <span className="pcdk-taskbar-apps">{launcherButton}{dockApps(true)}</span>
            <span className="pcdk-taskbar-side pcdk-taskbar-status">{status}{wallpaperButton}{fullButton}<span className="pcdk-clock pcdk-clock-two"><span>{clock}</span><span className="pcdk-date">{date}</span></span></span>
          </div>
        ) : (
          <div className={cn("pcdk-dock", dock && "is-shown")} onPointerEnter={showDock} onPointerLeave={() => hideDock()} onFocus={showDock} onBlur={() => hideDock()} data-testid="pc-desktop-dock">{dockApps(false)}</div>
        )}
      </div>
    </div>
  );
}
