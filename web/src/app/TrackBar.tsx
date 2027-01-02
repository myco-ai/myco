import { useImeGuard } from "@/app/useImeGuard";
import { useCallback, useEffect, useRef, useState } from "react";
import { Check, ChevronDown, Ellipsis, ExternalLink, Minus, Route, X } from "lucide-react";
import { appApi, errorMessage } from "@/appapi";
import type { Track, TrackStep } from "@/api";
import { groups, inHand, waitsFor } from "@/lib/track";
import { L, E } from "@/lib/i18n";
import { localPreferences } from "@/lib/localPreferences";
import { cn } from "@/lib/utils";
import { ConfirmDialog, Modal } from "@/app/dialogs";

/*
 * 推进中 (myco track): the things an agent, usually a coordinator, pushes
 * forward at the same time, at the top of its chat. Folded: one line, how
 * many and where each stands, what waits for you first, in amber. Opened: a
 * row each (its steps as dots, what is in hand, since when); a click opens
 * the steps themselves, and where your OK is needed, 通过 and 要改. Steps
 * that go on at the same time stand in one frame, each with its own tick.
 * One that ended stays a day, or until you close it. One still going can be
 * put away too (×): it carries on, and shows again when it needs your OK.
 */

const POLL_MS = 5000;
const OPEN_KEY = "myco-track-bar-open";
const HIDDEN_KEY = "myco-track-bar-hidden";
const AWAY_KEY = "myco-track-bar-away";
const KEEP_MS = 24 * 3600_000;

/** An agent's tracks (going and just ended), read every few seconds while
 *  its chat is open. Older hubs: nothing. */
export function useTracks(hubId: string, agent: string, project?: string) {
  const [list, setList] = useState<Track[]>([]);
  const [none, setNone] = useState(false);
  const live = useRef(0);
  const load = useCallback(async () => {
    const turn = live.current;
    try {
      const r = await appApi.tracks(hubId, { agent, state: "recent" });
      if (turn !== live.current) return;
      // A project's chat shows that project's; the agent's own chat all.
      setList((r.tracks || []).filter((t) => !project || !t.project || t.project === project));
    } catch (e) {
      if (turn === live.current && ((e as { code?: string })?.code === "not_found" || (e as { status?: number })?.status === 404)) setNone(true);
    }
  }, [hubId, agent, project]);
  useEffect(() => {
    live.current += 1;
    setList([]); setNone(false);
    void load();
    return () => { live.current += 1; };
  }, [load]);
  useEffect(() => {
    if (none) return;
    const t = window.setInterval(() => void load(), POLL_MS);
    return () => window.clearInterval(t);
  }, [load, none]);
  /** one changed here: shown at once, a read still under way dropped */
  const put = (t: Track) => {
    live.current += 1;
    setList((xs) => xs.map((x) => (x.id === t.id ? t : x)));
  };
  return { list, put, reload: load };
}

function readHidden(): string[] {
  try { return JSON.parse(localPreferences.getItem(HIDDEN_KEY) || "[]") as string[]; } catch { return []; }
}

/** Those still going that you put away: their id, and what each waited for
 *  you with then ("" nothing), so that a new one brings it back. */
type Away = Record<string, string>;
function readAway(): Away {
  try {
    const v = JSON.parse(localPreferences.getItem(AWAY_KEY) || "{}") as Away;
    return v && typeof v === "object" && !Array.isArray(v) ? v : {};
  } catch { return {}; }
}

function since(iso: string | undefined, now: number): string {
  const s = iso ? Math.round((now - Date.parse(iso)) / 1000) : NaN;
  if (Number.isNaN(s)) return "";
  if (s < 60) return L("刚刚", "just now");
  const m = Math.floor(s / 60);
  if (m < 60) return L(E`${m} 分钟`, E`${m} min`);
  const h = Math.floor(m / 60);
  if (h < 24) return L(E`${h} 小时`, E`${h} h`);
  const d = Math.floor(h / 24);
  return L(E`${d} 天`, E`${d} d`);
}
const when = (iso?: string) => {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hour12: false });
  return d.toDateString() === new Date().toDateString() ? time
    : `${d.toLocaleDateString(undefined, { month: "numeric", day: "numeric" })} ${time}`;
};

/** How many of a group's dots stand one above the other. */
const down = (g: TrackStep[]) => (g.length === 4 ? 2 : Math.min(g.length, 3));
/** More steps than the row has room for as dots (.track-dots, 104px): they
 *  are drawn as one bar of that width instead, a piece each. */
const crowded = (steps: TrackStep[]) => {
  const all = groups(steps);
  return all.reduce((w, g) => w + (g.length === 1 ? 7 : Math.ceil(g.length / down(g)) * 7 - 2), 0) + (all.length - 1) * 3.75 > 104;
};
const names = (steps: TrackStep[]) => steps.map((s) => s.title).join(L("、", ", "));
const over = (s: TrackStep) => s.state === "done" || s.state === "skipped";
/** The one version of a step a person is asked about. */
const version = (s: TrackStep) => `${s.id}:${s.round || 0}`;
/** Since when these steps in hand stand as they do (the longest). */
const stands = (t: Track, steps: TrackStep[]) => (t.state === "active"
  ? steps.map((s) => s.returned?.at || s.started_at || "").filter(Boolean).sort((a, b) => Date.parse(a) - Date.parse(b))[0] || t.updated_at
  : t.ended_at);

export function TrackBar({ hubId, tracks, nameOf, isMe, mayEnd, onChanged, onReload, onLink }: {
  hubId: string;
  tracks: Track[];
  nameOf: (who: string) => string;
  isMe: (who: string) => boolean;
  /** you may stop them (the agent is yours, or you run the workspace) */
  mayEnd: boolean;
  onChanged: (t: Track) => void;
  onReload: () => void;
  /** opens what a step points at: an address, or a message here */
  onLink: (link: string) => void;
}) {
  const [open, setOpen] = useState(() => { try { return localPreferences.getItem(OPEN_KEY) === "1"; } catch { return false; } });
  // Which one's steps are open: "" none, null not chosen yet (the one that
  // waits for you, or the only one).
  const [picked, setPicked] = useState<string | null>(null);
  const [hidden, setHidden] = useState<string[]>(readHidden);
  const [away, setAway] = useState<Away>(readAway);
  // The one whose × was clicked: put away, or stopped?
  const [closing, setClosing] = useState<Track | null>(null);
  const [stopping, setStopping] = useState(false);
  const [error, setError] = useState("");
  const [, tick] = useState(0);
  useEffect(() => {
    if (!tracks.length) return;
    const t = window.setInterval(() => tick((n) => n + 1), 30_000);
    return () => window.clearInterval(t);
  }, [tracks.length]);
  const now = Date.now();
  /** the steps that wait for you */
  const mine = (t: Track) => inHand(t).filter((s) => { const who = waitsFor(t, s); return !!who && isMe(who); });
  const yours = (t: Track) => mine(t).length > 0;
  const asked = (t: Track) => mine(t).map(version);
  const isAway = (t: Track) => t.id in away && (t.state !== "active" || asked(t).every((v) => away[t.id].split(",").includes(v)));
  const here = tracks.filter((t) => !hidden.includes(t.id) && (t.state === "active" || now - Date.parse(t.ended_at || "") < KEEP_MS));
  const shown = here.filter((t) => !isAway(t));
  const put = here.filter((t) => t.state === "active" && isAway(t));
  const keepAway = (next: Away) => {
    const kept = Object.fromEntries(Object.entries(next).slice(-200));
    try { localPreferences.setItem(AWAY_KEY, JSON.stringify(kept)); } catch { /* not kept */ }
    setAway(kept);
  };
  // Back because it needs your OK: it stays (your answer does not make it
  // vanish again).
  const back = here.filter((t) => t.state === "active" && t.id in away && !isAway(t)).map((t) => t.id).join();
  useEffect(() => { if (back) keepAway(Object.fromEntries(Object.entries(away).filter(([id]) => !back.split(",").includes(id)))); }, [back]); // eslint-disable-line react-hooks/exhaustive-deps
  // What waits for you first, then in the order they were started (rows
  // that move about as things change are hard to read); ended ones last.
  const rank = (t: Track) => (yours(t) ? 0 : t.state === "active" ? 1 : 2);
  const rows = [...shown].sort((a, b) => rank(a) - rank(b) || Date.parse(a.created_at) - Date.parse(b.created_at) || a.id.localeCompare(b.id));
  if (!rows.length) return null;
  const going = rows.filter((t) => t.state === "active");
  const chosen = picked ?? (rows.length === 1 || yours(rows[0]) ? rows[0].id : "");

  const toggle = () => {
    setPicked(null);
    setOpen((o) => {
      try { localPreferences.setItem(OPEN_KEY, o ? "0" : "1"); } catch { /* not kept */ }
      return !o;
    });
  };
  const hide = (ids: string[]) => {
    const next = [...hidden.filter((x) => !ids.includes(x)), ...ids].slice(-200);
    try { localPreferences.setItem(HIDDEN_KEY, JSON.stringify(next)); } catch { /* not kept */ }
    setHidden(next);
  };

  const putAway = (t: Track) => {
    const { [t.id]: _, ...rest } = away;
    keepAway({ ...rest, [t.id]: asked(t).join() });
    setClosing(null);
  };
  /** × on one: an ended one goes; one still going, you say which you mean
   *  (when it is not yours to stop, it can only be put away) */
  const close = (t: Track) => {
    if (t.state !== "active") hide([t.id]);
    else if (mayEnd) { setError(""); setClosing(t); } else putAway(t);
  };
  const stop = async (t: Track) => {
    setStopping(true); setError("");
    try {
      onChanged(await appApi.dropTrack(hubId, t.id, stopWords(t)));
      hide([t.id]); setClosing(null);
    } catch (e) { setError(errorMessage(e)); onReload(); } finally { setStopping(false); }
  };

  /** where it stands, in a few words */
  const where = (t: Track): string => {
    const cur = inHand(t), s = cur[0];
    if (t.state === "done") return L("完成了", "Done");
    if (t.state === "dropped") return t.outcome ? L(E`不做了：${t.outcome}`, E`Given up: ${t.outcome}`) : L("不做了", "Given up");
    if (!s) return "";
    if (yours(t)) return L(E`等你审批：${names(mine(t))}`, E`Needs your OK: ${names(mine(t))}`);
    if (cur.length > 1) return L(E`${cur.length} 步同时进行：${names(cur)}`, E`${cur.length} steps at the same time: ${names(cur)}`);
    if (waitsFor(t, s)) return L(E`等${nameOf(waitsFor(t, s))}审批：${s.title}`, E`Waiting for ${nameOf(waitsFor(t, s))}: ${s.title}`);
    if (s.returned) return L(E`在改：${s.title}`, E`Making changes: ${s.title}`);
    return s.who ? `${s.title} · ${nameOf(s.who)}` : s.title;
  };

  const dot = (t: Track, s: TrackStep) => <i key={s.id} className={cn(`is-${s.state}`, mine(t).includes(s) && "is-you")} />;
  /** the word on the one step in hand, beside it */
  const noteOf = (t: Track) => {
    const [s, more] = inHand(t);
    return t.state === "active" && s && !more && !waitsFor(t, s) && !s.returned ? s.note : "";
  };

  return (
    <div className={cn("track-bar", open && "is-open")} data-testid="track-bar">
      <div className="plan-bar-line">
        <button type="button" className="plan-bar-toggle track-toggle" onClick={toggle} aria-expanded={open}
          title={open ? L("收起", "Fold") : L("看每件事到哪了", "See where each stands")}>
          <Route className="plan-bar-icon" />
          <span className="plan-bar-count">{going.length
            ? L(E`推进中 ${going.length} 件`, E`${going.length} in progress`)
            : L("都做完了", "All finished")}</span>
          <span className="track-sum">
            {!open && (going.length ? going : rows).map((t) => (
              <span key={t.id} className={cn(yours(t) && "is-you")}><b>{t.title}</b> · {where(t)}</span>
            ))}
          </span>
          <ChevronDown className="plan-bar-chev" />
        </button>
        {!!going.length && rows.length === 1 && !open && (
          <button type="button" className="plan-bar-close" onClick={() => close(rows[0])}
            title={L("关掉", "Close")} aria-label={L("关掉", "Close")}><X /></button>
        )}
        {!going.length && (
          <button type="button" className="plan-bar-close" onClick={() => hide(rows.map((t) => t.id))}
            title={L("收走", "Put away")} aria-label={L("收走", "Put away")}><X /></button>
        )}
      </div>
      {open && (
        <ul className="track-list">
          {rows.map((t) => (
            <li key={t.id} data-track={t.id}>
              <div className={cn("track-row", chosen === t.id && "is-open", yours(t) && "is-you", t.state !== "active" && "is-ended")}>
                <button type="button" className="track-row-main" aria-expanded={chosen === t.id} onClick={() => setPicked(chosen === t.id ? "" : t.id)}>
                  <span className="track-title">{t.title}</span>
                  <span className={cn("track-dots", crowded(t.steps) && "is-many")} role="img" aria-label={L(E`${t.steps.filter(over).length}/${t.steps.length} 步`, E`${t.steps.filter(over).length} of ${t.steps.length} steps`)}>
                    {crowded(t.steps) ? t.steps.map((s) => dot(t, s)) : groups(t.steps).map((g) => (g.length === 1 ? dot(t, g[0])
                      : <span key={g[0].id} style={{ gridTemplateRows: `repeat(${down(g)}, auto)` }}>{g.map((s) => dot(t, s))}</span>))}
                  </span>
                  <span className="track-where">{where(t)}{noteOf(t) && <small>{noteOf(t)}</small>}</span>
                  <span className="track-since">{since(stands(t, yours(t) ? mine(t) : inHand(t)), now)}</span>
                  <ChevronDown className="plan-bar-chev track-chev" />
                </button>
                {!!going.length && (
                  <button type="button" className="plan-bar-close" onClick={() => close(t)}
                    title={t.state === "active" ? L("关掉", "Close") : L("收走", "Put away")} aria-label={t.state === "active" ? L("关掉", "Close") : L("收走", "Put away")}><X /></button>
                )}
              </div>
              {chosen === t.id && (
                <TrackFlow hubId={hubId} t={t} isMe={isMe} nameOf={nameOf} mayEnd={mayEnd} now={now}
                  onChanged={onChanged} onReload={onReload} onLink={onLink} onEnded={() => hide([t.id])} />
              )}
            </li>
          ))}
          {!!put.length && (
            <li className="track-away">
              <span>{L(E`收走了 ${put.length} 件，还在推进`, E`${put.length} put away, still going`)}</span>
              <button type="button" className="track-end" onClick={() => keepAway(Object.fromEntries(Object.entries(away).filter(([id]) => !put.some((t) => t.id === id))))}>{L("放回来", "Put back")}</button>
            </li>
          )}
        </ul>
      )}
      <Modal open={!!closing} onOpenChange={(o) => { if (!o && !stopping) setClosing(null); }} className="app-confirm"
        title={L(E`关掉「${closing?.title || ""}」？`, E`Close “${closing?.title || ""}”?`)}
        description={closing ? <>
          <span className="track-choice">{L(E`只收走：${nameOf(closing.agent)} 照常推进，下次要你审批时再出现。`, E`Put away: ${nameOf(closing.agent)} carries on, and this shows again the next time it needs your OK.`)}</span>
          <span className="track-choice">{L("不推进了：给它发一条消息，做到哪算哪。", "Stop this: it gets a message, and what is done stays done.")}</span>
        </> : undefined}>
        {error && <div className="app-error-text">{error}</div>}
        <div className="app-modal-actions">
          <button type="button" className="app-btn" disabled={stopping} onClick={() => setClosing(null)}>{L("取消", "Cancel")}</button>
          <button type="button" className="app-btn app-btn-danger" disabled={stopping} onClick={() => { if (closing) void stop(closing); }}>
            {stopping ? L("处理中…", "Working…") : L("不推进了", "Stop this")}</button>
          <button type="button" className="app-btn app-btn-primary" disabled={stopping} onClick={() => { if (closing) putAway(closing); }}>{L("只收走", "Put away")}</button>
        </div>
      </Modal>
    </div>
  );
}

/** What the agent is told when you stop one. */
const stopWords = (t: Track) => L(E`「${t.title}」不用再推进了。`, E`No need to push “${t.title}” forward any more.`);

/** One's steps in order, and under them the one picked (by default the one
 *  that waits for you, or else the one in hand). */
function TrackFlow({ hubId, t, isMe, nameOf, mayEnd, now, onChanged, onReload, onLink, onEnded }: {
  hubId: string; t: Track; isMe: (who: string) => boolean; nameOf: (who: string) => string; mayEnd: boolean; now: number;
  onChanged: (t: Track) => void; onReload: () => void; onLink: (link: string) => void; onEnded: () => void;
}) {
  const current = inHand(t);
  const yours = (s?: TrackStep) => { const who = s ? waitsFor(t, s) : ""; return !!who && isMe(who); };
  const [picked, setPicked] = useState("");
  const [all, setAll] = useState(false);
  // What to change, written for one version of one step: the others going on
  // meanwhile leave it alone.
  const [draft, setDraft] = useState({ of: "", open: false, text: "" });
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [ending, setEnding] = useState(false);
  const { ignoreKeyDown, ...imeHandlers } = useImeGuard();
  // It moved on (you answered, or a new version came): back to the step in hand, unless
  // the one you look at still waits for you.
  const at = current.map((s) => `${version(s)}${s.returned ? "r" : ""}`).join();
  useEffect(() => { setPicked((p) => (yours(t.steps.find((s) => s.id === p)) ? p : "")); setError(""); }, [at]); // eslint-disable-line react-hooks/exhaustive-deps
  const step = t.steps.find((s) => s.id === picked) || current.find(yours) || current[0] || t.steps[t.steps.length - 1];
  const asks = yours(step);
  const written = !!step && draft.of === version(step);
  const changing = written && draft.open, note = written ? draft.text : "";
  const write = (s: TrackStep, open: boolean, text = note) => { setPicked(s.id); setDraft({ of: version(s), open, text }); };
  const doer = (s: TrackStep) => nameOf(s.who || t.agent);

  const run = async (what: string, f: () => Promise<Track>) => {
    setBusy(what); setError("");
    try { onChanged(await f()); return true; } catch (e) { setError(errorMessage(e)); onReload(); return false; } finally { setBusy(""); }
  };
  const decide = (approve: boolean) => {
    if (!step) return;
    const cur = step, n = note.trim();
    void run(approve ? "ok" : "no", () => appApi.decideTrack(hubId, t.id, {
      step: cur.id, round: cur.round, approve, ...(approve ? {} : { note: n }),
      body: approve ? L(E`「${cur.title}」通过了，继续推进「${t.title}」。`, E`“${cur.title}” is approved. Carry on with “${t.title}”.`)
        : L(E`「${cur.title}」要改（${t.title}）：${n}`, E`“${cur.title}” needs changes (${t.title}): ${n}`),
    })).then((ok) => { if (ok) setDraft({ of: "", open: false, text: "" }); });
  };
  const small = (s: TrackStep): string => {
    if (s.state === "done") return s.approved ? L(E`${nameOf(s.by || "")}通过 · ${when(s.done_at)}`, E`${nameOf(s.by || "")} approved · ${when(s.done_at)}`) : `${doer(s)} · ${when(s.done_at)}`;
    if (s.state === "skipped") return L("跳过", "Skipped");
    if (s.state === "todo") return doer(s);
    if (s.returned) return L(E`${doer({ ...s, who: "" })}在改 · ${since(s.returned.at, now)}`, E`${doer({ ...s, who: "" })} is on it · ${since(s.returned.at, now)}`);
    return `${waitsFor(t, s) ? (yours(s) ? L("等你审批", "Needs your OK") : L(E`等${doer(s)}审批`, E`Waiting for ${doer(s)}`)) : doer(s)} · ${since(s.started_at, now)}`;
  };
  const row = (s: TrackStep) => (
    <li key={s.id} className={cn(`is-${s.state}`, yours(s) && "is-you", s.id === step?.id && "is-picked")}>
      <button type="button" onClick={() => setPicked(s.id)} aria-current={s.state === "doing" ? "step" : undefined}>
        <span className="track-mark" aria-hidden>{s.state === "done" ? <Check /> : s.state === "skipped" ? <Minus /> : null}</span>
        <b>{s.title}</b>
        <small>{small(s)}</small>
      </button>
    </li>
  );
  const flow = groups(t.steps);
  // A group takes the room of two.
  const wide = flow.reduce((n, g) => n + (g.length > 1 ? 2 : 1), 0);
  // Many steps: those about the one in hand (two before it, three after), so
  // that what it asks of you, under them, stays in sight; the rest on a click.
  const at0 = flow.findIndex((g) => !g.every(over)), now0 = at0 < 0 ? flow.length : at0;
  const some = wide > 6 && t.steps.length > 10 && !all;
  const from = some ? Math.max(0, now0 - 2) : 0, to = some ? Math.min(flow.length, now0 + 4) : flow.length;
  const fold = (gs: TrackStep[][], words: (n: number) => string) => !!gs.length && (
    <li className="track-fold">
      <button type="button" onClick={() => setAll(true)}>
        <span className="track-mark" aria-hidden><Ellipsis /></span>
        <b>{words(gs.flat().length)}</b>
      </button>
    </li>
  );
  return (
    <div className={cn("track-flow", wide > 6 && "is-long")} data-testid="track-flow">
      <ol className="track-steps">
        {fold(flow.slice(0, from), (n) => L(E`前面还有 ${n} 步`, E`${n} earlier steps`))}
        {flow.slice(from, to).map((g) => (g.length === 1 ? row(g[0]) : (
          <li key={g[0].id} className={cn("track-group", g.every(over) && "is-done")}>
            <span className="track-group-head">{L(E`同时进行 ${g.filter(over).length}/${g.length}`, E`At the same time ${g.filter(over).length}/${g.length}`)}</span>
            <ol>{g.map(row)}</ol>
          </li>
        )))}
        {fold(flow.slice(to), (n) => L(E`后面还有 ${n} 步`, E`${n} later steps`))}
      </ol>
      {step && (asks || step.note || step.link || step.returned) && (
        <div className="track-panel">
          <div className="track-panel-line">
            <span className="track-note">
              {current.length > 1 && <b>{step.title}</b>}
              {step.returned && <em>{L(E`${nameOf(step.returned.by)}要改：${step.returned.note}`, E`${nameOf(step.returned.by)} wants changes: ${step.returned.note}`)}</em>}
              {step.note || (step.returned ? "" : asks ? L("看过没问题就通过，要改就写一句改什么。", "Approve it if it looks right, or say what to change.") : "")}
            </span>
            {step.link && <button type="button" className="app-btn app-btn-small" onClick={() => onLink(step.link!)}><ExternalLink />{L("看内容", "Look at it")}</button>}
            {asks && !changing && (
              <>
                <button type="button" className="app-btn app-btn-small" disabled={!!busy} onClick={() => write(step, true)}>{L("要改", "Ask for changes")}</button>
                <button type="button" className="app-btn app-btn-primary app-btn-small" disabled={!!busy} onClick={() => decide(true)}>
                  {busy === "ok" && <span className="app-spinner" />}{L("通过", "Approve")}</button>
              </>
            )}
          </div>
          {asks && changing && (
            <form className="track-change" onSubmit={(e) => { e.preventDefault(); if (note.trim()) decide(false); }}>
              <input {...imeHandlers} className="app-input" autoFocus maxLength={500} value={note} onChange={(e) => write(step, true, e.target.value)}
                onKeyDown={(e) => { if (ignoreKeyDown(e)) return; if (e.key === "Escape") { e.stopPropagation(); write(step, false); } }}
                placeholder={L("改什么", "What to change")} aria-label={L("改什么", "What to change")} />
              <button type="button" className="app-btn app-btn-small" disabled={!!busy} onClick={() => write(step, false)}>{L("取消", "Cancel")}</button>
              <button type="submit" className="app-btn app-btn-primary app-btn-small" disabled={!!busy || !note.trim()}>
                {busy === "no" && <span className="app-spinner" />}{L("发给它", "Send")}</button>
            </form>
          )}
        </div>
      )}
      {error && <div className="app-error-text track-error">{error}</div>}
      {mayEnd && t.state === "active" && (
        <button type="button" className="track-end" onClick={() => { setError(""); setEnding(true); }}>{L("不推进了", "Stop this")}</button>
      )}
      <ConfirmDialog open={ending} onOpenChange={(o) => { if (!o) setEnding(false); }}
        title={L("不推进这件事了？", "Stop pushing this forward?")}
        description={L(E`「${t.title}」从这里收走，${nameOf(t.agent)} 会收到一条消息，做到哪算哪。`, E`“${t.title}” goes away here, and ${nameOf(t.agent)} gets a message. What is done stays done.`)}
        confirmLabel={L("不推进了", "Stop this")} busy={busy === "end"} error={ending ? error : undefined}
        onConfirm={() => void run("end", () => appApi.dropTrack(hubId, t.id, stopWords(t)))
          .then((ok) => { if (ok) { setEnding(false); onEnded(); } })} />
    </div>
  );
}
