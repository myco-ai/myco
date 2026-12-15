import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { AudioLines, Maximize2, Mic, MicOff, Minimize2, PhoneOff } from "lucide-react";
import { appApi, type VoiceLine, type VoiceState } from "@/appapi";
import { ErrorText } from "@/app/dialogs";
import { L, lang, isChinese, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import type { Agent } from "@/api";
import { Avatar } from "@/app/persona";
import { VoiceMatrix, VoiceMeters, type MatrixState } from "@/app/VoiceMatrix";

/*
 * Talking with an agent out loud, in your chat with it (voice.go), as voice
 * is in ChatGPT and Claude: with nothing typed, the box's round button
 * starts it; the call opens full screen over the chat (VoiceFull) and folds
 * into a bar docked above the box. What you ask for goes
 * to the agent as if typed (a new task, or an addition to the one at work)
 * and shows in the chat marked as said by voice; the agent's answers are
 * in the chat as always. Both keep the talk itself: what you said and what
 * the voice said back, all of this call's lines. The call goes on when
 * you go elsewhere in the App (VoiceChip).
 */

/** Opens Settings › Voice (AppMode listens). */
export function openVoiceSettings() {
  window.dispatchEvent(new CustomEvent("myco-open-settings", { detail: { section: "voice" } }));
}

let known: { available: boolean; ready: boolean } | null = null;

/** Whether this App can call (the Mac app) and voice is set up: the way in
 *  shows only then (Settings › 语音 is where it is set up). */
export function useVoiceReady(): { available: boolean; ready: boolean } | null {
  const [v, setV] = useState(known);
  useEffect(() => {
    let off = false;
    const load = () => appApi.voice().then((r) => {
      known = { available: r.available, ready: r.ready ?? (r.available && r.has_llm_key && r.has_tts_key && !!r.config.llm_base_url && !!r.config.llm_model) };
      if (!off) setV(known);
    }, () => undefined);
    void load();
    // Set up (or taken away) in Settings › 语音: the button follows.
    window.addEventListener("myco-voice-changed", load);
    return () => { off = true; window.removeEventListener("myco-voice-changed", load); };
  }, []);
  return v;
}

/** A call asked for from elsewhere (the project box): the chat with that
 *  agent starts it when it opens. */
let pendingCall: { hubId: string; agent: string; at: number } | null = null;
export function callWhenOpened(hubId: string, agent: string) { pendingCall = { hubId, agent, at: Date.now() }; }
export function takePendingCall(hubId: string, agent: string): boolean {
  const p = pendingCall;
  if (!p || p.hubId !== hubId || p.agent !== agent || Date.now() - p.at > 10_000) return false;
  pendingCall = null;
  return true;
}

/*
 * The call itself lives here, not in a chat: it goes on while you look at
 * another chat or page (VoiceChip, in the top bar, is it there), and ends
 * only when hung up. There is one at a time (the Mac app has one
 * microphone and one voice session): calling someone else hangs up the
 * call before. Starts and stops go to the backend one after another.
 */
export type VoiceCall = { resume?: boolean; taskId?: string; incomingId?: string; key: number; hubId: string; agent: string; peer?: string; agentName: string; startedAt: number };
type Live = { lines: VoiceLine[]; state: VoiceState; muted: boolean; on: boolean; error: unknown; needsSetup: boolean };
const quiet: Live = { lines: [], state: "idle", muted: false, on: false, error: null, needsSetup: false };
let call: VoiceCall | null = null;
let live: Live = quiet;
let barsShown = 0; // chats showing the call's bar now
let expanded = true; // full screen over its chat, or folded into the bar
let snap: { call: VoiceCall | null; live: Live; barsShown: number; expanded: boolean } = { call, live, barsShown, expanded };
const subs = new Set<() => void>();
const emit = () => { snap = { call, live, barsShown, expanded }; subs.forEach((f) => f()); };

/** Full screen over the chat, or the bar above its box. */
export function setCallExpanded(on: boolean) { expanded = on; emit(); }
let ops: Promise<unknown> = Promise.resolve();
const inTurn = <T,>(f: () => Promise<T>): Promise<T> => {
  const p = ops.then(f, f);
  ops = p.catch(() => undefined);
  return p;
};

/** The call now (if any), how it is going, and whether a chat shows it. */
export function useVoiceCall() {
  return useSyncExternalStore((f) => { subs.add(f); return () => { subs.delete(f); }; }, () => snap);
}

/** Calls this agent; a call with anyone else is hung up first. */
export function startCall(c: { hubId: string; agent: string; peer?: string; agentName: string; incomingId?: string; taskId?: string; resume?: boolean; startedAt?: number }) {
  if (c.incomingId) pendingCall = null;
  if (call && call.hubId === c.hubId && call.agent === c.agent && call.peer === c.peer && call.incomingId === c.incomingId) return;
  if (call) { const previous = call; void inTurn(() => appApi.voiceStop(previous.incomingId)).catch(() => undefined); }
  call = { ...c, key: (call?.key || 0) + 1, startedAt: c.startedAt || Date.now() };
  live = quiet;
  expanded = true; // a call starts full screen, as in ChatGPT
  emit();
  void follow(call);
}

/** Hangs up. */
export function endCall() {
  if (!call) return;
  const previous = call;
  call = null;
  live = quiet;
  emit();
  void inTurn(() => appApi.voiceStop(previous.incomingId)).catch(() => undefined);
}

export function setCallMuted(muted: boolean) {
  const c = call;
  appApi.voiceMute(muted, c?.incomingId).then((v) => { if (call === c) { live = { ...live, muted: v.session.muted }; emit(); } },
    (e) => { if (call === c) { live = { ...live, error: e }; emit(); } });
}

async function follow(c: VoiceCall) {
  const mine = () => call === c;
  const set = (patch: Partial<Live> | ((l: Live) => Partial<Live>)) => {
    if (!mine()) return;
    live = { ...live, ...(typeof patch === "function" ? patch(live) : patch) };
    emit();
  };
  const merge = (evs: VoiceLine[]) => set((l) => {
    const byId = new Map(l.lines.map((x) => [x.id, x]));
    for (const e of evs) {
      if (new Date(e.at).getTime() < c.startedAt - 2000) continue; // earlier calls
      byId.set(e.id, e);
    }
    let out = [...byId.values()].sort((a, b) => a.id - b.id);
    // A partial hearing gives way to what followed it.
    out = out.filter((x, i) => x.kind !== "hearing" || i === out.length - 1);
    return { lines: out.slice(-40) };
  });
  let after = 0;
  try {
    if (c.resume) {
      const info = await appApi.voice();
      if (!info.session.on || info.session.call_id !== c.incomingId || info.session.hub_id !== c.hubId || info.session.agent !== c.agent) throw new Error("The incoming voice session has ended");
    }
    const first = await appApi.voiceEvents(-1);
    after = first.seq;
    await inTurn(async () => { if (mine() && !c.resume) await appApi.voiceStart(c.hubId, c.agent, c.peer, isChinese(lang()) ? "zh-CN" : "en-US", c.incomingId); });
    if (!mine()) return;
    if (c.resume) merge(first.events);
    set({ on: true, state: c.resume ? first.state : "listening" });
  } catch (e) {
    set({ error: e, needsSetup: (e as { code?: string }).code === "not_configured" });
    if (c.incomingId) { await appApi.callAction(c.hubId,c.incomingId,"fail").catch(() => undefined); if (mine()) endCall(); }
    return;
  }
  while (mine()) {
    try {
      const r = await appApi.voiceEvents(after);
      if (!mine()) return;
      after = r.seq;
      set({ state: r.state, on: r.on, ...(typeof r.muted === "boolean" ? { muted: r.muted } : {}) });
      merge(r.events);
      if (!r.on) await new Promise((res) => setTimeout(res, 1000));
    } catch (e) {
      if (!mine()) return;
      set({ error: e });
      await new Promise((res) => setTimeout(res, 2000));
    }
  }
}

/** What the call's picture shows. */
function matrixState(l: Live): MatrixState {
  if (!l.on || l.state === "idle") return "connecting";
  return l.muted && l.state === "listening" ? "muted" : l.state;
}

/** How long the call has been on, as 00:42 (ticks each second). */
function CallClock({ since }: { since: number }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => { const t = window.setInterval(() => setNow(Date.now()), 1000); return () => window.clearInterval(t); }, []);
  const s = Math.max(0, Math.floor((now - since) / 1000));
  const mm = Math.floor(s / 60), ss = s % 60;
  return <span className="vc-clock" aria-hidden>{mm >= 60 ? `${Math.floor(mm / 60)}:${String(mm % 60).padStart(2, "0")}` : String(mm).padStart(2, "0")}:{String(ss).padStart(2, "0")}</span>;
}

const GLYPHS = "░▒▓/\\|<>_=+*#01";
/** The voice's newest line comes in a few characters at a time, the last
 *  two shown as passing glyphs before they settle (a readout decoding).
 *  Older lines, and everything with reduced motion, show as they are. */
function Decoding({ text, live }: { text: string; live: boolean }) {
  const [n, setN] = useState(() => (live ? 0 : text.length));
  const textRef = useRef(text);
  textRef.current = text;
  useEffect(() => {
    if (!live || window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) { setN(textRef.current.length + 2); return; }
    let raf = 0, last = performance.now();
    const step = (now: number) => {
      const dt = (now - last) / 1000;
      last = now;
      setN((x) => Math.min(textRef.current.length + 2, x + dt * 26));
      raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, [live]);
  const shown = Math.floor(n);
  // Not being spoken any more (done, cut off, or it grew after): all of it.
  if (!live || shown >= text.length + 2) return <>{text}</>;
  const settled = Math.max(0, Math.min(text.length, shown - 2));
  const passing = text.slice(settled, Math.min(text.length, shown)).split("").map((ch, i) => /\s/.test(ch) ? ch : GLYPHS[(shown * 7 + i * 5) % GLYPHS.length]).join("");
  return <>{text.slice(0, settled)}<span className="vc-decode" aria-hidden>{passing}</span><span className="app-sr-only">{text.slice(settled)}</span></>;
}

function stateText(l: Live): string {
  if (!l.on) return L("正在接通…", "Connecting…");
  return { idle: L("正在接通…", "Connecting…"), listening: l.muted ? L("已静音", "Muted") : L("在听", "Listening"), thinking: L("在想", "Thinking"), speaking: L("在说", "Speaking") }[l.state];
}

/** A line worth showing: not an empty one (a voice line that has not got
 *  its words yet, a hearing of nothing) and, of notices, only the newest. */
function talkOf(lines: VoiceLine[]): VoiceLine[] {
  const last = lines[lines.length - 1];
  return lines.filter((x) => (x.kind !== "notice" || x === last) && /[^\s.…。]/.test(x.text || ""));
}

/** Keeps a scrolled list at its end as lines come, unless you scrolled up
 *  to read what was said before. */
function useStickToEnd(dep: unknown) {
  const ref = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  useLayoutEffect(() => {
    const el = ref.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [dep]);
  // A line typing itself out grows without a new render of the list; the
  // list itself changes when the call goes full screen or back.
  const watched = useRef<{ el: HTMLElement; mo: MutationObserver } | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (watched.current?.el === el) return;
    watched.current?.mo.disconnect();
    watched.current = null;
    if (!el || typeof MutationObserver === "undefined") return;
    const mo = new MutationObserver(() => { if (stick.current) el.scrollTop = el.scrollHeight; });
    mo.observe(el, { childList: true, subtree: true, characterData: true });
    watched.current = { el, mo };
    stick.current = true;
    el.scrollTop = el.scrollHeight;
  });
  useEffect(() => () => watched.current?.mo.disconnect(), []);
  const onScroll = () => {
    const el = ref.current;
    if (el) stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
  };
  return { ref, onScroll };
}

/** The call, in the chat with whom it is with (the chat says when it is:
 *  hubId and agent match): full screen over the chat, or folded into a bar
 *  above its box. The voice is that agent: its lines carry its face, not a
 *  "Voice" label. */
export function VoiceBar({ agent }: { agent?: Agent }) {
  const { call: c, live: l, expanded: full } = useVoiceCall();
  // Lines whose corrected names were undone, shown as heard.
  const [heardAsIs, setHeardAsIs] = useState<Set<number>>(() => new Set());
  const anchor = useRef<HTMLSpanElement>(null);
  const [host, setHost] = useState<HTMLElement | null>(null);
  useEffect(() => {
    barsShown++;
    emit();
    return () => { barsShown--; emit(); };
  }, []);
  useLayoutEffect(() => { setHost(anchor.current?.closest<HTMLElement>(".conv-detail") || null); }, [c, full]);
  const talk = talkOf(l.lines);
  // Full screen, the line being said now is the big one under the matrix;
  // the ones before it go under it, newest first.
  const nowLine = [...talk].reverse().find((x) => x.kind === "user" || x.kind === "assistant" || x.kind === "hearing");
  const before = talk.filter((x) => x !== nowLine).reverse();
  const tick = talk.length + (talk[talk.length - 1]?.text.length || 0) + (full ? 0.5 : 0);
  const list = useStickToEnd(tick);
  const now = useStickToEnd(`${nowLine?.id}:${nowLine?.text.length}:${full}`);
  if (!c) return null;
  const toggleHeard = (id: number) => setHeardAsIs((s) => { const n = new Set(s); if (n.has(id)) n.delete(id); else n.add(id); return n; });
  const talkProps = { l, c, agent, heardAsIs, toggleHeard, newest: [...talk].reverse().find((x) => x.kind === "assistant") };
  const lines = <Talk talk={talk} {...talkProps} />;
  const readout = (
    <>
      <span className={cn("vc-led", `is-${matrixState(l)}`)} aria-hidden />
      <span className="vc-bar-state" aria-live="polite">{stateText(l)}</span>
      <CallClock since={c.startedAt} />
      <VoiceMeters on={l.on} />
    </>
  );
  const label = L(E`和 ${c.agentName} 语音聊天`, E`Voice chat with ${c.agentName}`);
  if (full) {
    const overlay = (
      <div className="vc-full" role="dialog" aria-label={label}
        onKeyDown={(e) => { if (e.key === "Escape") { e.stopPropagation(); setCallExpanded(false); } }}>
        <div className="vc-full-top">
          <span className="vc-full-who">
            {agent && <Avatar agent={agent} size={20} badge={false} />}
            <span>{label}</span>
          </span>
          <button type="button" className="vc-bar-btn vc-fold" onClick={() => setCallExpanded(false)}
            aria-label={L("缩小", "Minimize")} title={L("缩小到输入框上方（Esc）", "Minimize above the box (Esc)")} autoFocus>
            <Minimize2 />
          </button>
        </div>
        <div className="vc-full-stage">
          <VoiceMatrix state={matrixState(l)} on={l.on} cols={31} rows={19} pitch={12} fade className="vc-matrix vc-full-matrix" />
          <div className="vc-full-readout">{readout}</div>
        </div>
        <div className="vc-full-now" ref={now.ref} onScroll={now.onScroll} aria-live="polite">
          <div className="vc-full-col">
            {nowLine ? <Talk talk={[nowLine]} {...talkProps} /> : <Talk talk={[]} {...talkProps} />}
          </div>
        </div>
        <div className="vc-full-lines">
          <div className="vc-full-col">{before.length > 0 && <Talk talk={before} {...talkProps} quiet />}</div>
        </div>
        <div className="vc-full-controls">
          <CallButtons l={l} big />
        </div>
      </div>
    );
    return <span ref={anchor} hidden>{host && createPortal(overlay, host)}</span>;
  }
  return (
    <div className="vc-bar" role="region" aria-label={label}
      onKeyDown={(e) => { if (e.key === "Escape") endCall(); }}>
      <span ref={anchor} hidden />
      {/* (no matrix here: folded, the room goes to the talk; the LED in
          the readout says the state) */}
      <div className="vc-bar-main" data-state={matrixState(l)}>
      <div className="vc-bar-head">
        {readout}
        <span className="vc-bar-who">{label}</span>
        <button type="button" className="vc-bar-btn vc-unfold" onClick={() => setCallExpanded(true)}
          aria-label={L("全屏", "Full screen")} title={L("全屏", "Full screen")}>
          <Maximize2 />
        </button>
        <CallButtons l={l} />
      </div>
      <div className="vc-bar-lines" ref={list.ref} onScroll={list.onScroll}>{lines}</div>
      </div>
    </div>
  );
}

/** The talk so far: what you said, what it said, what it did (`quiet`:
 *  the lines before the one being said, without the hint and errors). */
function Talk({ talk, l, c, agent, heardAsIs, toggleHeard, newest, quiet }: {
  talk: VoiceLine[]; l: Live; c: VoiceCall; agent?: Agent; heardAsIs: Set<number>; toggleHeard: (id: number) => void;
  newest?: VoiceLine; quiet?: boolean;
}) {
  return (
    <>
      {talk.length === 0 && !l.error && !quiet && (
        <p className="vc-hint">{L(`说吧，比如「把登录那个 bug 修了」「做到哪了」。它说话时你随时可以打断。切到别的页面也不会挂断。`,
          "Go ahead, e.g. “fix the login bug” or “how far along is it?”. Cut in any time. Going to another page does not hang up.")}</p>
      )}
      {talk.map((x) => x.kind === "action" ? (
        <div key={x.id} className="vc-action">{x.text}</div>
      ) : x.kind === "notice" ? (
        <div key={x.id} className="vc-notice" title={x.text}>{shortNotice(x.text)}</div>
      ) : (
        <div key={x.id} className={cn("vc-line", x.kind === "assistant" ? "is-them" : "is-me", x.kind === "hearing" && "is-hearing", x.interrupted && "is-cut")}>
          {x.kind === "assistant" && agent ? (
            <span className="vc-line-who is-face" title={c.agentName}>
              <Avatar agent={agent} size={16} badge={false} />
              <span className="app-sr-only">{c.agentName}</span>
            </span>
          ) : (
            <span className="vc-line-who">{x.kind === "assistant" ? c.agentName : L("你", "You")}</span>
          )}
          <span>{x.kind === "assistant" ? <Decoding key={x.id} text={x.text} live={x === newest && l.state === "speaking"} /> : x.corrected && heardAsIs.has(x.id) ? x.corrected : x.text}
          {x.kind === "hearing" && <span className="vc-caret" aria-hidden />}
          {x.corrected && (
            <button type="button" className={cn("vc-fixed", heardAsIs.has(x.id) && "is-off")}
              title={heardAsIs.has(x.id) ? L("显示纠正后的", "Show the corrected line") : L(E`听到的是：${x.corrected}`, E`Heard as: ${x.corrected}`)}
              onClick={() => toggleHeard(x.id)}>
              {heardAsIs.has(x.id) ? L("原话", "As heard") : L("已纠正", "Corrected")}
            </button>
          )}</span>
        </div>
      ))}
      {!quiet && <ErrorText error={l.error} />}
      {!quiet && l.needsSetup && (
        <button type="button" className="app-btn" onClick={openVoiceSettings}>{L("去填写语音设置", "Open voice settings")}</button>
      )}
    </>
  );
}

function CallButtons({ l, big }: { l: Live; big?: boolean }) {
  return (
    <>
      <button type="button" className={cn("vc-bar-btn", big && "is-big", l.muted && "is-on")} onClick={(e) => { e.stopPropagation(); setCallMuted(!l.muted); }} disabled={!l.on}
        aria-label={l.muted ? L("取消静音", "Unmute") : L("静音", "Mute")} title={l.muted ? L("取消静音", "Unmute") : L("静音", "Mute")}>
        {l.muted ? <MicOff /> : <Mic />}
      </button>
      <button type="button" className={cn("vc-bar-btn vc-hangup", big && "is-big")} onClick={(e) => { e.stopPropagation(); endCall(); }} aria-label={L("挂断", "Hang up")} title={L("挂断", "Hang up")}>
        <PhoneOff />
      </button>
    </>
  );
}

/** The call, in the top bar, while no chat shows it: how it goes, mute and
 *  hang up, and back to its chat (AppMode listens for myco-voice-open). */
export function VoiceChip() {
  const { call: c, live: l, barsShown: shown } = useVoiceCall();
  if (!c || shown > 0) return null;
  const back = L(E`回到和 ${c.agentName} 的对话`, E`Back to the chat with ${c.agentName}`);
  return (
    <div className="vc-chip" role="region" aria-label={L(E`和 ${c.agentName} 语音聊天`, E`Voice chat with ${c.agentName}`)}>
      <button type="button" className="vc-chip-main" title={back} aria-label={back}
        onClick={() => window.dispatchEvent(new CustomEvent("myco-voice-open", { detail: { hubId: c.hubId, agent: c.agent, taskId: c.taskId } }))}>
        <VoiceMatrix state={matrixState(l)} on={l.on} cols={7} rows={5} pitch={3} className="vc-chip-matrix" />
        <span className="vc-chip-who">{c.agentName}</span>
        <span className="vc-chip-state" aria-live="polite">{l.error ? L("出错了", "Trouble") : stateText(l)}</span>
      </button>
      <CallButtons l={l} />
    </div>
  );
}

/** A notice in words: a service's raw answer ("model HTTP 400: {json}")
 *  shortened to its message; all of it on hover. */
export function shortNotice(text: string): string {
  const m = /^([\s\S]*?)\{[\s\S]*\}\s*$/.exec(text);
  if (!m) return text;
  let said = "";
  try {
    const j = JSON.parse(text.slice(m[1].length)) as { message?: string; error?: { message?: string } | string };
    said = (typeof j.error === "object" ? j.error?.message : typeof j.error === "string" ? j.error : "") || j.message || "";
  } catch { /* not JSON after all */ }
  const head = m[1].replace(/[:：]\s*$/, "");
  return said ? `${head}：${said.length > 140 ? said.slice(0, 140) + "…" : said}` : head;
}

/** What the voice passed on ends with "——\n（经语音转述。原话：…）"
 *  (voice_hub.go): the chat shows the text with a small mark instead,
 *  the words as heard on hover. */
export function viaVoice(body: string): { text: string; heard: string } | null {
  const m = /\n*——\n（经语音转述(?:。原话：([\s\S]*))?）\s*$/.exec(body);
  if (!m) return null;
  return { text: body.slice(0, m.index).trimEnd(), heard: (m[1] || "").trim() };
}

export function VoiceMark({ heard }: { heard: string }) {
  return (
    <span className="conv-tag neutral conv-voice-tag" title={heard ? L(E`经语音转述。原话：${heard}`, E`Passed on by voice. As said: ${heard}`) : L("经语音转述", "Passed on by voice")}>
      <AudioLines size={11} />{L("经语音", "By voice")}
    </span>
  );
}
