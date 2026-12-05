import { useEffect, useState } from "react";
import { cn } from "@/lib/utils";
import { L, E } from "@/lib/i18n";
import type { BackgroundTask } from "@/app/run-state";

/*
 * A node at work, at the foot of a conversation: a little pixel mushroom
 * (myco is mycelium) shuffling on the spot and shedding spores, with what
 * the node says it is doing or, when it says nothing, a playful verb that
 * changes every few seconds, and how long it has been at it.
 */

// The sprite on a 12×12 grid: C cap, o spot, S stem, e eye, . empty.
const BODY = [
  "....CCCC....",
  "..CCCCCCCC..",
  ".CCoCCCCoCC.",
  "CCCCCCCCCCCC",
  "CCCCCoCCCCCC",
  ".CCCCCCCCCC.",
  "...SSSSSS...",
  "...SeSSeS...",
  "...SSSSSS...",
  "...SSSSSS...",
];
// Two frames of legs, rows 10 and 11, right under the stem: one leg is
// lifted while the other stands, then the other way round.
const FEET = [
  ["...SS..SS...", "...SS......."],
  ["...SS..SS...", ".......SS..."],
];

function cells(rows: string[], top = 0) {
  const out: { x: number; y: number; k: string }[] = [];
  rows.forEach((row, y) => [...row].forEach((k, x) => { if (k !== ".") out.push({ x, y: y + top, k }); }));
  return out;
}

const KIND: Record<string, string> = { C: "is-cap", o: "is-spot", S: "is-stem", e: "is-eye" };

/** The mushroom: standing when idle (still blinking), else shuffling. */
export function Mushroom({ idle }: { idle?: boolean }) {
  return (
    <svg className={cn("work-sprite", idle && "is-idle")} viewBox="0 -4 12 16" width="30" height="40" shapeRendering="crispEdges" aria-hidden="true">
      {/* spores drifting up off the cap */}
      <rect className="work-spore" x="2" y="1" width="1" height="1" />
      <rect className="work-spore" x="9" y="0" width="1" height="1" />
      <rect className="work-spore" x="6" y="-1" width="1" height="1" />
      <g className="work-body">
        {cells(BODY).map((c) => <rect key={`${c.x},${c.y}`} className={KIND[c.k]} x={c.x} y={c.y} width="1" height="1" />)}
      </g>
      {FEET.map((frame, i) => (
        <g key={i} className={cn("work-feet", i === 1 && "is-b")}>
          {cells(frame, 10).map((c) => <rect key={`${c.x},${c.y}`} className="is-stem" x={c.x} y={c.y} width="1" height="1" />)}
        </g>
      ))}
    </svg>
  );
}

// A magnifying glass held up beside the cap, on the same grid (from x 6,
// y 1): R rim, l lens, h handle, a its arm out of the stem.
const LENS = [
  "..........RRR.",
  ".........RlllR",
  ".........RlllR",
  ".........RlllR",
  "..........RRR.",
  "........h.....",
  "......hh......",
  "...aaa........",
];
const LENS_KIND: Record<string, string> = { R: "is-rim", l: "is-lens", h: "is-handle", a: "is-stem" };

/** The mushroom looking for something: it holds a magnifying glass up and,
 *  in `.seek-track`, paces back and forth and peers about. */
export function SeekMushroom() {
  return (
    <svg className="work-sprite seek-sprite" viewBox="0 -4 21 16" width="52" height="40" shapeRendering="crispEdges" aria-hidden="true">
      <g className="work-body">
        {cells(BODY).map((c) => <rect key={`${c.x},${c.y}`} className={KIND[c.k]} x={c.x} y={c.y} width="1" height="1" />)}
        <g className="seek-lens">
          {cells(LENS, 1).map((c) => <rect key={`l${c.x},${c.y}`} className={LENS_KIND[c.k]} x={c.x + 6} y={c.y} width="1" height="1" />)}
          {/* a glint that comes and goes on the glass */}
          <rect className="seek-glint" x="16" y="2" width="1" height="1" />
        </g>
      </g>
      {FEET.map((frame, i) => (
        <g key={i} className={cn("work-feet", i === 1 && "is-b")}>
          {cells(frame, 10).map((c) => <rect key={`${c.x},${c.y}`} className="is-stem" x={c.x} y={c.y} width="1" height="1" />)}
        </g>
      ))}
    </svg>
  );
}

const VERBS: [string, string][] = [
  ["埋头干活", "Heads down"],
  ["琢磨中", "Mulling it over"],
  ["理一理头绪", "Untangling threads"],
  ["长菌丝中", "Growing mycelium"],
  ["推敲细节", "Weighing details"],
  ["捣鼓中", "Tinkering"],
  ["翻一翻资料", "Leafing through notes"],
  ["酝酿中", "Brewing"],
  ["一点点拼起来", "Piecing it together"],
  ["啃硬骨头", "Chewing on it"],
  ["散播孢子", "Spreading spores"],
  ["盘一盘", "Sorting it out"],
];

const TURN_MS = 3600;

function elapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return L(E`${s} 秒`, E`${s}s`);
  const m = Math.floor(s / 60);
  if (m < 60) return L(E`${m} 分 ${s % 60} 秒`, E`${m}m ${s % 60}s`);
  return L(E`${Math.floor(m / 60)} 小时 ${m % 60} 分`, E`${Math.floor(m / 60)}h ${m % 60}m`);
}

/** A playful verb for a node that says nothing about what it is doing,
 * changing every few seconds (off: a fixed one is not needed). */
export function useVerb(on = true): string {
  // A random one to start with, so two conversations do not say the same.
  const [turn, setTurn] = useState(() => Math.floor(Math.random() * VERBS.length));
  useEffect(() => {
    if (!on) return;
    const t = window.setInterval(() => setTurn((v) => (v + 1 + Math.floor(Math.random() * (VERBS.length - 1))) % VERBS.length), TURN_MS);
    return () => window.clearInterval(t);
  }, [on]);
  const [zh, en] = VERBS[turn];
  return L(zh, en);
}

/** What a run waits for, in a line: its helpers (agents it started in the
 *  background) or commands it left running. While they work the agent may
 *  say nothing for minutes; this says why instead of a playful verb.
 *  Undefined when it waits for nothing. */
export function waitingLine(tasks: BackgroundTask[]): string | undefined {
  if (!tasks.length) return undefined;
  const helpers = tasks.filter((t) => t.helper);
  const of = helpers.length ? helpers : tasks;
  const n = of.length;
  const names = of.map((t) => t.what.trim()).filter(Boolean);
  const shown = names.slice(0, 3).join(L("、", ", "));
  const list = !shown ? "" : names.length > 3 ? L(E`${shown} 等`, E`${shown}, …`) : shown;
  if (helpers.length) {
    if (n === 1) return list ? L(E`在等助手做完：${list}`, E`Waiting for a helper: ${list}`) : L("在等助手做完", "Waiting for a helper");
    return list ? L(E`在等 ${n} 个助手做完：${list}`, E`Waiting for ${n} helpers: ${list}`) : L(E`在等 ${n} 个助手做完`, E`Waiting for ${n} helpers`);
  }
  if (n === 1) return list ? L(E`在等后台命令跑完：${list}`, E`Waiting for a background command: ${list}`) : L("在等后台命令跑完", "Waiting for a background command");
  return list ? L(E`在等 ${n} 个后台命令跑完：${list}`, E`Waiting for ${n} background commands: ${list}`) : L(E`在等 ${n} 个后台命令跑完`, E`Waiting for ${n} background commands`);
}

/** How long since then, ticking every second. */
export function Elapsed({ since, className }: { since: string; className?: string }) {
  const start = new Date(since).getTime();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, []);
  if (Number.isNaN(start)) return null;
  return <span className={className}>{elapsed(now - start)}</span>;
}

export function WorkingLine({ name, since, status, startup, side, behind = 0, idle = false }: {
  /** who is working */
  name: string;
  /** when it took the task (for the clock) */
  since: string;
  /** what the node says it is doing, when it says */
  status?: string;
  startup?: string;
  /** the side of the conversation its messages are on */
  side: "left" | "right";
  /** more tasks for it waiting behind this one */
  behind?: number;
  /** not at work as far as can be seen (back waiting for messages): the
   *  mushroom stands */
  idle?: boolean;
}) {
  const verb = useVerb(!status && !startup);
  const text = startup || status || verb;
  return (
    <div className={cn("work-line", side === "right" && "is-right", idle && "is-idle")} role="status" aria-live="off">
      <Mushroom idle={idle} />
      <div className="work-text">
        <span className="work-name">{name}</span>
        {/* keyed, so a new verb fades in */}
        <span key={text} className="work-verb" title={startup || status} data-testid={startup ? "run-startup" : undefined}>{text}</span>
        <Elapsed since={since} className="work-time" />
        {behind > 0 && <span className="work-time">{L(E`后面还有 ${behind} 个任务`, E`${behind} more queued`)}</span>}
      </div>
    </div>
  );
}
