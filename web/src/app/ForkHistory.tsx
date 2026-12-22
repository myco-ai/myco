import { importedCopyHint, subscribeImportedCopies } from "@/lib/imported-copy-hints";
import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import type { ForkHistory } from "@/lib/fork-history";
import { mergeForkHistory } from "@/lib/fork-history-pages";
import { ApiError, appApi } from "@/appapi";
import { Markdown, filesBelow, filesFor } from "@/app/Markdown";
import { MessageAttachments } from "@/app/attachments";
import { ErrorText } from "@/app/dialogs";
import { Busy } from "@/app/Skeleton";
import { E, L, locale } from "@/lib/i18n";

type HistoryState = { key: string; data: ForkHistory | null; error: unknown; loading: boolean; older: boolean };

/** Kept only in this mounted, viewer-bound view. Recheck access on focus and
 * periodically; an old reply may never populate a different viewer's chat. */
export function useForkHistory(hubId: string, agent: string, identity: string, enabled: boolean) {
  const key = enabled ? `${hubId}\0${agent}\0${identity}` : "";
  const active = useRef(key);
  active.current = key;
  const stateRef = useRef<HistoryState>({ key: "", data: null, error: null, loading: false, older: false });
  const [state, setState] = useState(stateRef.current);
  const busy = useRef(false);
  const generation = useRef(0);
  const unsupported = useRef(false);
  const update = useCallback((next: HistoryState) => { stateRef.current = next; setState(next); }, []);
  const load = useCallback(async (older = false) => {
    if (!key || active.current !== key || busy.current || unsupported.current) return;
    const current = stateRef.current.key === key ? stateRef.current.data : null;
    if (older && (!current?.more || !current.next_cursor)) return;
    const serial = generation.current;
    busy.current = true;
    update({ key, data: current, error: null, loading: !current, older });
    try {
      const page = await appApi.forkHistory(hubId, agent, older ? current?.next_cursor : undefined);
      if (serial !== generation.current || active.current !== key) return;
      update({ key, data: mergeForkHistory(current, page, older), error: null, loading: false, older: false });
    } catch (error) {
      if (serial !== generation.current || active.current !== key) return;
      const missing = error instanceof ApiError && [404, 405, 501].includes(error.status);
      unsupported.current = missing;
      // Do not leave previously readable source messages on a failed access check.
      update({ key, data: null, error: missing ? null : error, loading: false, older: false });
    } finally {
      if (serial === generation.current) busy.current = false;
    }
  }, [key, hubId, agent, update]);
  useEffect(() => {
    generation.current++;
    busy.current = false;
    unsupported.current = false;
    update({ key, data: null, error: null, loading: !!key, older: false });
    void load();
    const refresh = () => { if (document.visibilityState !== "hidden") void load(); };
    const timer = key ? window.setInterval(refresh, 30_000) : undefined;
    window.addEventListener("focus", refresh);
    return () => { generation.current++; if (timer) window.clearInterval(timer); window.removeEventListener("focus", refresh); };
  }, [key, load, update]);
  const view = state.key === key ? state : { key, data: null, error: null, loading: !!key, older: false };
  return { ...view, refresh: () => load(), loadOlder: () => load(true) };
}

export function useImportedCopyHint(hubId: string, agentId: string) {
  return useSyncExternalStore(subscribeImportedCopies, () => importedCopyHint(hubId, agentId), () => false);
}

export function ForkIntro({ source }: { source?: string }) {
  return <div className="conv-empty conv-copy-intro" data-testid="fork-copy-intro">
    <h3>{source ? L(E`这是「${source}」的副本`, E`This is a copy of “${source}”`) : L("这是一个会话副本", "This is a conversation copy")}</h3>
    <p>{L("从原会话复制而来，可以接着说。", "Copied from the original conversation. You can continue here.")}</p>
  </div>;
}

export function ForkHistoryBlock({ history, hubId, isMe, hidden, scroller, onOlder }: {
  history: ReturnType<typeof useForkHistory>; hubId: string;
  isMe: (name: string) => boolean; hidden: ReadonlySet<string>;
  scroller: React.RefObject<HTMLDivElement>; onOlder: () => void;
}) {
  const restore = useRef<{ height: number; top: number } | null>(null);
  useLayoutEffect(() => {
    const el = scroller.current;
    if (!history.older && restore.current && el) {
      el.scrollTop = restore.current.top + el.scrollHeight - restore.current.height;
      restore.current = null;
    }
  }, [history.data, history.older, scroller]);
  const { data } = history;
  if (history.error) return <div className="conv-fork-note" role="status">
    <span>{L("暂时无法读取原会话的历史。", "The original conversation history could not be loaded.")}</span>
    <ErrorText error={history.error} />
    <button type="button" className="app-btn app-btn-small" onClick={() => void history.refresh()}>{L("重试", "Retry")}</button>
  </div>;
  if (history.loading) return <div className="conv-fork-note" role="status">{L("正在读取会话来源…", "Loading conversation source…")}</div>;
  if (!data?.is_copy) return null;
  const name = data.source?.display_name || data.source?.name;
  const messages = data.messages.filter((m) => !hidden.has(m.id) && !(m.reply_to && hidden.has(m.reply_to)));
  return <section className="conv-fork-history" aria-label={L("原会话历史（只读）", "Original conversation history (read-only)")}>
    {name && <div className="conv-fork-caption">
      <span>{L(E`来自「${name}」的历史 · 只读`, E`History from “${name}” · Read-only`)}</span>
      {data.copied_at && <time dateTime={data.copied_at}>{L("截止 ", "Through ")}{new Date(data.copied_at).toLocaleString(locale(), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })}</time>}
    </div>}
    {data.more && <div className="conv-older"><button type="button" className="app-btn app-btn-small" disabled={history.older} onClick={() => {
      const el = scroller.current;
      if (el) restore.current = { top: el.scrollTop, height: el.scrollHeight };
      onOlder();
      void history.loadOlder();
    }}><Busy busy={history.older}>{L("加载原会话更早的消息", "Load earlier source messages")}</Busy></button></div>}
    {messages.map((m) => {
      const files = filesFor(hubId, m.attachments);
      const rest = m.unreadable ? m.attachments || [] : filesBelow(m.body, files);
      return <article key={m.id} data-fork-history-msg={m.id} className={`conv-msg ${isMe(m.from) ? "is-me" : "is-agent"}`}>
        <div className="conv-bubble">
          {/* Plain Markdown deliberately leaves UI payloads as code. No source
              AskCard, approvals, task controls, or executable rich UI. */}
          {m.unreadable ? <p className="app-small-note">{L("这条消息暂时无法读取。", "This message cannot be read right now.")}</p> : <Markdown text={m.body} files={files} />}
          {rest.length > 0 && <MessageAttachments hubId={hubId} items={rest} />}
        </div>
        <time className="conv-fork-time" dateTime={m.created_at}>{new Date(m.created_at).toLocaleString(locale(), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })}</time>
      </article>;
    })}
    <div className="conv-fork-divider" data-testid="fork-history-divider"><span>{name
      ? L(E`以上来自「${name}」，从这里开始是副本`, E`Above: “${name}”. The copy starts here.`)
      : L("从这里开始是副本", "The copy starts here")}</span></div>
  </section>;
}
