import { useEffect, useRef, useState } from "react";
import { appApi, type VoiceState } from "@/appapi";

/*
 * The voice call's picture: a small dot matrix (as on a device's LED
 * panel) that shows what the call is doing, and moves with the sound when
 * the App can hear its levels (the Mac app: /app/voice/levels):
 *   listening  a ring that widens as you speak
 *   thinking   an arc going round
 *   speaking   equalizer columns, as loud as the voice
 *   muted      a flat dim line
 *   connecting one dot sweeping across
 * Lit dots are the text colour; no glow. With reduced motion it is a still
 * picture of the state.
 */

export type Levels = { available: boolean; in: number; out: number };

// One poller for whoever shows the levels (the bar, the chip, the meters).
const levels: Levels = { available: false, in: 0, out: 0 };
let users = 0;
let timer: number | undefined;
let stopped = false; // the platform cannot say: stop asking
async function poll() {
  if (users <= 0 || stopped) { timer = undefined; return; }
  try {
    const r = await appApi.voiceLevels();
    levels.available = !!r.available;
    levels.in = r.in || 0;
    levels.out = r.out || 0;
    if (!r.available) stopped = true;
  } catch (e) {
    levels.in = levels.out = 0;
    // An older backend without the route: stop asking.
    const code = (e as { code?: string; status?: number }).code, status = (e as { status?: number }).status;
    if (code === "not_found" || status === 404) { levels.available = false; stopped = true; }
  }
  timer = window.setTimeout(poll, 60);
}
/** While mounted, keeps `levels` fresh (about 16 times a second). */
export function useVoiceLevels(on: boolean): Levels {
  useEffect(() => {
    if (!on) return;
    users++;
    stopped = false;
    if (timer === undefined) void poll();
    return () => { users--; if (users <= 0) { levels.in = levels.out = 0; } };
  }, [on]);
  return levels;
}

/** The theme changed (the root's class): redraw in its colours. */
function onThemeChange(f: () => void): () => void {
  const mo = new MutationObserver(() => f());
  mo.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-theme"] });
  return () => mo.disconnect();
}
const reduced = () => typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
const wobble = (t: number, k: number) => Math.sin(t * 7.1 + k) * 0.5 + Math.sin(t * 13.3 + k * 2) * 0.3 + Math.sin(t * 23.7 + k * 3) * 0.2;

export type MatrixState = VoiceState | "muted" | "connecting";

/** cols × rows dots, `pitch` px apart. With `fade`, the dots dim towards
 *  the edges until they are gone: a field with no border, not a panel. */
export function VoiceMatrix({ state, on, cols = 17, rows = 13, pitch = 5, fade = false, className }: {
  state: MatrixState; on: boolean; cols?: number; rows?: number; pitch?: number; fade?: boolean; className?: string;
}) {
  const ref = useRef<HTMLCanvasElement>(null);
  const lv = useVoiceLevels(on);
  const stateRef = useRef(state);
  stateRef.current = state;
  const [colour, setColour] = useState("");
  // With reduced motion the picture is redrawn when the state changes;
  // otherwise the loop follows the state without restarting.
  const redrawOn = reduced() ? state : "";
  // The text colour, read again when the theme changes.
  useEffect(() => {
    const read = () => { if (ref.current) setColour(getComputedStyle(ref.current).color); };
    read();
    return onThemeChange(read);
  }, []);
  useEffect(() => {
    const cv = ref.current;
    if (!cv || !colour) return;
    const dpr = window.devicePixelRatio || 1;
    const W = cols * pitch, H = rows * pitch;
    cv.width = Math.round(W * dpr); cv.height = Math.round(H * dpr);
    const g = cv.getContext("2d");
    if (!g) return;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    const lit = colour, dimAlpha = 0.1;
    const cx = (cols - 1) / 2, cy = (rows - 1) / 2;
    const maxR = Math.min(cx, cy);
    // Smoothed levels: quick to rise, slower to fall.
    let si = 0, so = 0, raf = 0, last = performance.now(), since = performance.now(), was = stateRef.current;
    const still = reduced();
    const draw = (now: number) => {
      const t = now / 1000, dt = Math.min(0.1, (now - last) / 1000);
      last = now;
      const st = stateRef.current;
      if (st !== was) { was = st; since = now; }
      const k = (x: number, target: number) => x + (target - x) * (target > x ? Math.min(1, dt * 18) : Math.min(1, dt * 6));
      // Without the platform's levels, a speech-like stand-in by state.
      const synth = (phase: number) => Math.max(0, Math.sin(t * Math.PI * 4.3 + phase)) * (0.55 + 0.25 * Math.abs(wobble(t, 2)));
      si = k(si, still ? 0.35 : lv.available ? lv.in : st === "listening" ? 0.12 + 0.08 * Math.sin(t * 2) : 0);
      so = k(so, still ? 0.6 : lv.available ? lv.out : st === "speaking" ? synth(1.3) : 0);
      g.clearRect(0, 0, W, H);
      for (let r = 0; r < rows; r++) for (let c = 0; c < cols; c++) {
        const dx = c - cx, dy = r - cy, d = Math.hypot(dx, dy);
        let on = 0;
        if (st === "listening") {
          const rad = 1.2 + si * (maxR - 1.2);
          on = Math.abs(d - rad) < 0.6 ? 1 : d < rad - 1.4 ? 0.22 : 0;
        } else if (st === "thinking") {
          const a = Math.atan2(dy, dx), head = still ? 0 : ((now - since) / 1000 * 5) % (Math.PI * 2) - Math.PI;
          const da = Math.abs(((a - head + Math.PI * 3) % (Math.PI * 2)) - Math.PI);
          on = Math.abs(d - (maxR - 1.4)) < 0.7 && da < 1.4 ? 1 - da / 1.4 : 0;
        } else if (st === "speaking") {
          const h = Math.max(0.5, (Math.abs(wobble(still ? 0.5 : t * 1.6, c * 0.9)) * 0.8 + 0.2) * so * (cy + 0.5) * 1.15);
          on = Math.abs(dy) <= h ? 1 : 0;
        } else if (st === "muted") {
          on = dy === 0 && Math.abs(dx) <= cx - 1 ? 0.35 : 0;
        } else {
          const x = still ? cx : ((now - since) / 1000 * 9) % (cols + 4) - 2;
          on = dy === 0 ? Math.max(0, 1 - Math.abs(c - x) / 2.5) : 0;
        }
        // (elliptical distance from the middle, 0..1 at the edge)
        const edge = fade ? Math.hypot(dx / (cx + 0.5), dy / (cy + 0.5)) : 0;
        const keep = fade ? 1 - smooth(0.3, 1, edge) : 1;
        if (keep <= 0.01) continue;
        g.globalAlpha = (on ? 0.3 + 0.7 * on : dimAlpha) * keep;
        g.fillStyle = lit;
        g.beginPath();
        g.arc(c * pitch + pitch / 2, r * pitch + pitch / 2, on ? pitch * 0.36 : pitch * 0.26, 0, Math.PI * 2);
        g.fill();
      }
      g.globalAlpha = 1;
      if (!still) raf = requestAnimationFrame(draw);
    };
    raf = requestAnimationFrame(draw);
    // Reduced motion: one still picture per state.
    return () => cancelAnimationFrame(raf);
  }, [colour, cols, rows, pitch, fade, lv, redrawOn]);
  return <canvas ref={ref} className={className} style={{ width: cols * pitch, height: rows * pitch }} aria-hidden data-state={state} />;
}

/** IN / OUT meters: 8 segments each, lit as loud as you and the voice are.
 *  Shown only when the App hears the levels. */
export function VoiceMeters({ on }: { on: boolean }) {
  const lv = useVoiceLevels(on);
  const inRef = useRef<HTMLSpanElement>(null), outRef = useRef<HTMLSpanElement>(null);
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (!on) return;
    let raf = 0;
    const paint = (el: HTMLSpanElement | null, v: number) => {
      if (!el) return;
      const n = Math.round(v * 8);
      el.querySelectorAll("i").forEach((x, i) => x.classList.toggle("on", i < n));
    };
    const tick = () => {
      setShown(lv.available);
      paint(inRef.current, lv.in); paint(outRef.current, lv.out);
      raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [on, lv]);
  if (!shown) return null;
  const segs = Array.from({ length: 8 }, (_, i) => <i key={i} />);
  return <span className="vc-meters" aria-hidden><span>IN</span><span ref={inRef} className="vc-meter">{segs}</span><span>OUT</span><span ref={outRef} className="vc-meter">{segs}</span></span>;
}

/** 0 below a, 1 above b, smooth between. */
function smooth(a: number, b: number, x: number): number {
  const t = Math.max(0, Math.min(1, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
}
