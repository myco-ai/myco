import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Check, ChevronLeft, ChevronRight, Download, Minus, Plus, X } from "lucide-react";
import { L } from "@/lib/i18n";

/** A picture to show full size: where it is, and how to keep it (a sent
 *  file; one not sent yet has nothing to save). */
export type Picture = { name: string; src: string; save?: () => Promise<unknown> };

/** How far it zooms in, over the picture fitted to the window. */
const MAX_ZOOM = 12;
/** One step of + / − (keys and buttons). */
const STEP = 1.5;

type View = { s: number; x: number; y: number };
const FIT: View = { s: 1, x: 0, y: 0 };

/** A picture full size over the app: Esc or a click outside closes it;
 *  ← → go through the pictures with it (a message's, or those waiting to be
 *  sent with one). It zooms as Preview and Photos do: a pinch, ⌘ or Ctrl
 *  with the wheel, or a mouse wheel; a double-click goes between the
 *  window's size and closer; + − and 0 (back to the window); zoomed in, it
 *  is dragged or scrolled around. Each picture opens fitted. */
export function Lightbox({ items, index, onIndex, onClose }: {
  items: Picture[]; index: number; onIndex: (i: number) => void; onClose: () => void;
}) {
  const a = items[index];
  const [saved, setSaved] = useState(false);
  const [view, setView] = useState<View>(FIT);
  const [dragging, setDragging] = useState(false);
  const img = useRef<HTMLImageElement>(null);
  const viewRef = useRef(view);
  viewRef.current = view;

  // Zoomed to s around the point p (window coordinates; the picture's
  // middle by default): what is under p stays under it. The picture's
  // laid-out box (fitted, untransformed) does not move, so its middle is
  // the origin; it is kept from leaving the window.
  const zoomTo = useCallback((s: number, p?: { x: number; y: number }) => {
    const el = img.current;
    if (!el) return;
    const v = viewRef.current;
    const next = Math.min(MAX_ZOOM, Math.max(1, s));
    if (next === 1) { setView(FIT); return; }
    const box = el.getBoundingClientRect();
    // (the untransformed middle: the box's middle less where it was moved)
    const cx = box.left + box.width / 2 - v.x;
    const cy = box.top + box.height / 2 - v.y;
    const k = next / v.s;
    const px = p ? p.x : cx + v.x;
    const py = p ? p.y : cy + v.y;
    setView(clampView({ s: next, x: (1 - k) * (px - cx) + k * v.x, y: (1 - k) * (py - cy) + k * v.y }, el));
  }, []);
  const panBy = useCallback((dx: number, dy: number) => {
    const el = img.current;
    const v = viewRef.current;
    if (!el || v.s === 1) return;
    setView(clampView({ ...v, x: v.x + dx, y: v.y + dy }, el));
  }, []);

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
      else if (e.key === "ArrowRight" && index < items.length - 1) onIndex(index + 1);
      else if (e.key === "ArrowLeft" && index > 0) onIndex(index - 1);
      else if (e.key === "+" || e.key === "=") { e.preventDefault(); zoomTo(viewRef.current.s * STEP); }
      else if (e.key === "-" || e.key === "_") { e.preventDefault(); zoomTo(viewRef.current.s / STEP); }
      else if (e.key === "0") { e.preventDefault(); setView(FIT); }
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [index, items.length, onClose, onIndex, zoomTo]);
  useEffect(() => { setSaved(false); setView(FIT); }, [index]);

  // The wheel (not passive: it must not scroll what is behind). A pinch on
  // a trackpad and ⌘/Ctrl with the wheel zoom; a mouse wheel zooms too
  // (whole lines or large steps, nothing sideways); two fingers on a
  // trackpad move a zoomed-in picture.
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = root.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      const mouse = e.deltaMode !== 0 || (e.deltaX === 0 && Math.abs(e.deltaY) >= 40 && Number.isInteger(e.deltaY));
      if (e.ctrlKey || e.metaKey || mouse) {
        const d = Math.max(-60, Math.min(60, e.deltaMode === 1 ? e.deltaY * 20 : e.deltaY));
        zoomTo(viewRef.current.s * Math.exp(-d * (e.ctrlKey && !mouse ? 0.012 : 0.005)), { x: e.clientX, y: e.clientY });
      } else {
        panBy(-e.deltaX, -e.deltaY);
      }
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
  }, [zoomTo, panBy, a]);

  // Dragging a zoomed-in picture, and a pinch on a touch screen.
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const pinch = useRef<{ d: number; s: number } | null>(null);
  const moved = useRef(false);
  const onPointerDown = (e: React.PointerEvent<HTMLImageElement>) => {
    e.stopPropagation();
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    e.currentTarget.setPointerCapture(e.pointerId);
    moved.current = false;
    if (pointers.current.size === 2) {
      const [p, q] = [...pointers.current.values()];
      pinch.current = { d: Math.hypot(p.x - q.x, p.y - q.y) || 1, s: viewRef.current.s };
    } else if (viewRef.current.s > 1) setDragging(true);
  };
  const onPointerMove = (e: React.PointerEvent<HTMLImageElement>) => {
    const last = pointers.current.get(e.pointerId);
    if (!last) return;
    const now = { x: e.clientX, y: e.clientY };
    pointers.current.set(e.pointerId, now);
    if (pinch.current && pointers.current.size === 2) {
      const [p, q] = [...pointers.current.values()];
      const d = Math.hypot(p.x - q.x, p.y - q.y);
      moved.current = true;
      zoomTo(pinch.current.s * d / pinch.current.d, { x: (p.x + q.x) / 2, y: (p.y + q.y) / 2 });
    } else if (pointers.current.size === 1 && viewRef.current.s > 1) {
      if (Math.abs(now.x - last.x) + Math.abs(now.y - last.y) > 0) moved.current = true;
      panBy(now.x - last.x, now.y - last.y);
    }
  };
  const onPointerUp = (e: React.PointerEvent<HTMLImageElement>) => {
    pointers.current.delete(e.pointerId);
    if (pointers.current.size < 2) pinch.current = null;
    if (!pointers.current.size) setDragging(false);
  };
  // Double-click: closer (to its own pixels when it was made smaller to
  // fit, else twice), at that point; again: back to the window.
  const onDoubleClick = (e: React.MouseEvent<HTMLImageElement>) => {
    e.stopPropagation();
    const el = img.current;
    if (!el) return;
    if (viewRef.current.s > 1) { setView(FIT); return; }
    const own = el.naturalWidth && el.offsetWidth ? el.naturalWidth / el.offsetWidth : 1;
    zoomTo(own > 1.25 ? own : 2, { x: e.clientX, y: e.clientY });
  };

  if (!a) return null;
  const save = async () => {
    try { await a.save?.(); setSaved(true); } catch { /* the row's way shows why */ }
  };
  // How big it shows against its own pixels (100%: one to one).
  const el = img.current;
  const pct = el && el.naturalWidth && el.offsetWidth ? Math.round(view.s * el.offsetWidth / el.naturalWidth * 100) : null;
  const zoomed = view.s > 1;
  return createPortal(
    <div ref={root} className="app-portal lightbox" role="dialog" aria-label={a.name} onClick={onClose}>
      <div className="lightbox-bar" onClick={(e) => e.stopPropagation()}>
        <span className="lightbox-name">{a.name}{items.length > 1 && <span className="lightbox-count">{index + 1} / {items.length}</span>}</span>
        <span className="lightbox-zoom" role="group" aria-label={L("缩放", "Zoom")}>
          <button type="button" className="lightbox-btn is-icon" onClick={() => zoomTo(view.s / STEP)} disabled={!zoomed}
            aria-label={L("缩小", "Zoom out")} title={L("缩小（−）", "Zoom out (−)")} data-testid="lightbox-zoom-out"><Minus /></button>
          <button type="button" className="lightbox-btn lightbox-level" onClick={() => setView(FIT)} disabled={!zoomed}
            title={L("适合窗口（0）", "Fit to window (0)")} data-testid="lightbox-zoom-level">{pct === null ? "" : `${pct}%`}</button>
          <button type="button" className="lightbox-btn is-icon" onClick={() => zoomTo(view.s * STEP)} disabled={view.s >= MAX_ZOOM}
            aria-label={L("放大", "Zoom in")} title={L("放大（+）", "Zoom in (+)")} data-testid="lightbox-zoom-in"><Plus /></button>
        </span>
        {a.save && (
          <button type="button" className="lightbox-btn" onClick={() => void save()} title={L("存到「下载」文件夹", "Save to Downloads")}>
            {saved ? <Check /> : <Download />}{saved ? L("已保存", "Saved") : L("保存", "Save")}
          </button>
        )}
        <button type="button" className="lightbox-btn is-icon" onClick={onClose} aria-label={L("关闭", "Close")} title={L("关闭（Esc）", "Close (Esc)")}><X /></button>
      </div>
      {index > 0 && (
        <button type="button" className="lightbox-nav is-prev" onClick={(e) => { e.stopPropagation(); onIndex(index - 1); }} aria-label={L("上一张", "Previous")}><ChevronLeft /></button>
      )}
      <img ref={img} className={"lightbox-img" + (zoomed ? " is-zoomed" : "") + (dragging ? " is-dragging" : "")} src={a.src} alt={a.name} draggable={false}
        style={zoomed ? { transform: `translate(${view.x}px, ${view.y}px) scale(${view.s})` } : undefined}
        onLoad={() => setView((v) => ({ ...v }))}
        onClick={(e) => e.stopPropagation()} onDoubleClick={onDoubleClick}
        onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={onPointerUp} onPointerCancel={onPointerUp} />
      {index < items.length - 1 && (
        <button type="button" className="lightbox-nav is-next" onClick={(e) => { e.stopPropagation(); onIndex(index + 1); }} aria-label={L("下一张", "Next")}><ChevronRight /></button>
      )}
    </div>,
    document.body,
  );
}

/** v, kept so the zoomed picture still covers the window where it is
 *  bigger than it (no empty edge beyond it), and stays in the middle where
 *  it is not. */
function clampView(v: View, el: HTMLImageElement): View {
  const w = el.offsetWidth * v.s;
  const h = el.offsetHeight * v.s;
  // (the laid-out box, untransformed, against the window)
  const left = el.offsetLeft;
  const top = el.offsetTop;
  const W = window.innerWidth;
  const H = window.innerHeight;
  const cx = left + el.offsetWidth / 2;
  const cy = top + el.offsetHeight / 2;
  const range = (size: number, c: number, view: number, t: number) => {
    // smaller than the window: it stays inside it; bigger: its edges may
    // not come inside the window's
    const [lo, hi] = size <= view ? [size / 2 - c, view - size / 2 - c] : [view - size / 2 - c, size / 2 - c];
    return Math.min(hi, Math.max(lo, t));
  };
  return { s: v.s, x: range(w, cx, W, v.x), y: range(h, cy, H, v.y) };
}
