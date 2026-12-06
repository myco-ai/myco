import { useEffect, useState, type RefObject } from "react";
import { X } from "lucide-react";
import type { Attachment } from "@/api";
import { appApi } from "@/appapi";
import { Lightbox } from "@/app/lightbox";
import { L, E } from "@/lib/i18n";

/*
 * Screenshots an agent sent with its progress, kept in reach (app-ui.md
 * 6.3). While its task is still open, the pictures it showed along the
 * way float over the foot of the chat as soon as the chat has moved them
 * out of view, so newer messages do not bury them. A click opens them full
 * size; × puts them away until it shows a newer one. Nothing for the agent
 * to do: what it attaches to `myco message progress` is what floats.
 */

export type ProgressShot = { a: Attachment; msg: string; at: string };

/** Put away in this App run, by file: a newer picture floats again. */
const dismissed = new Set<string>();
const MAX = 3;

export function ProgressShots({ hubId, shots, scroller }: { hubId: string; shots: ProgressShot[]; scroller: RefObject<HTMLElement | null> }) {
  const [onScreen, setOnScreen] = useState<Set<string>>(new Set());
  const [, setTick] = useState(0);
  const [open, setOpen] = useState<number | null>(null);
  const ids = shots.map((s) => s.a.file_id).join(",");
  // Which of them the chat shows right now (any part of the picture in
  // view): those need no copy over it.
  useEffect(() => {
    const el = scroller.current;
    if (!el || !shots.length) return;
    let frame = 0;
    const measure = () => {
      frame = 0;
      const box = el.getBoundingClientRect();
      const seen = new Set<string>();
      for (const s of shots) {
        for (const img of el.querySelectorAll<HTMLElement>(`img[data-file="${CSS.escape(s.a.file_id)}"], img[data-att="${CSS.escape(s.a.file_id)}"]`)) {
          const r = (img.offsetHeight ? img : img.parentElement || img).getBoundingClientRect();
          if (r.height > 0 && r.bottom > box.top + 8 && r.top < box.bottom - 8) { seen.add(s.a.file_id); break; }
        }
      }
      setOnScreen((old) => (old.size === seen.size && [...seen].every((x) => old.has(x)) ? old : seen));
    };
    const soon = () => { if (!frame) frame = requestAnimationFrame(measure); };
    measure();
    el.addEventListener("scroll", soon, { passive: true });
    const grew = new ResizeObserver(soon);
    grew.observe(el);
    if (el.firstElementChild) grew.observe(el.firstElementChild);
    return () => { el.removeEventListener("scroll", soon); grew.disconnect(); if (frame) cancelAnimationFrame(frame); };
  }, [ids, scroller]);

  const left = shots.filter((s) => !dismissed.has(s.a.file_id) && !onScreen.has(s.a.file_id));
  if (!left.length) return null;
  const shown = left.slice(0, MAX);
  const pictures = left.map((s) => ({ name: s.a.name, src: appApi.attachmentUrl(hubId, s.a.file_id), save: () => appApi.saveAttachment(hubId, s.a.file_id) }));
  return (
    <div className="conv-floatshots" data-testid="progress-shots" role="region" aria-label={L("进度截图", "Progress screenshots")}>
      <div className="conv-floatshots-head">
        <span>{L("进度截图", "Progress screenshots")}</span>
        <button type="button" className="conv-floatshots-close" aria-label={L("收起进度截图", "Put the screenshots away")} title={L("收起，有新截图再出现", "Put away until a newer one arrives")}
          onClick={() => { for (const s of left) dismissed.add(s.a.file_id); setTick((n) => n + 1); }}><X /></button>
      </div>
      <div className="conv-floatshots-row">
        {shown.map((s, i) => (
          <button key={s.a.file_id} type="button" className="conv-floatshots-pic" onClick={() => setOpen(i)}
            title={L(E`${s.a.name} · 点一下看大图`, E`${s.a.name} · click to enlarge`)}>
            <img src={pictures[i].src} alt={s.a.name} draggable={false} />
            {i === shown.length - 1 && left.length > shown.length && <span className="conv-floatshots-more">+{left.length - shown.length}</span>}
          </button>
        ))}
      </div>
      {open !== null && pictures[open] && <Lightbox items={pictures} index={open} onIndex={setOpen} onClose={() => setOpen(null)} />}
    </div>
  );
}
