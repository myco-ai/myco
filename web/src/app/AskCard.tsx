import { useImeGuard } from "@/app/useImeGuard";
import { useRef, useState } from "react";
import { Check, CircleHelp, CornerDownLeft } from "lucide-react";
import type { Message } from "@/api";
import { MessageContent } from "@/app/Markdown";
import { MessageAttachments } from "@/app/attachments";
import { queuedId } from "@/app/queued";
import { L, locale, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/*
 * A question an agent asked the task's sender (myco message ask): the
 * question, its choices to click, and a line to answer in words. The task
 * waits until it is answered; the answer (a steer) resumes the same
 * session. Answered, the card keeps what was chosen. Someone watching
 * another's task sees it without the buttons.
 *
 * An agent may finish the task, or ask something else, without waiting: the
 * question is no longer waited on, but its choices still work. One chosen
 * then goes as a new message that quotes the question (lateAnswer).
 */

/** The question and its choices: the text before the trailing numbered
 *  list, and the list's items ("label — detail"). */
export function parseAsk(body: string): { question: string; options: { label: string; detail: string }[] } {
  const lines = body.replace(/\s+$/, "").split("\n");
  let start = lines.length;
  while (start > 0 && /^\s*\d+\.\s/.test(lines[start - 1])) start--;
  const options = lines.slice(start).map((l) => {
    const text = l.replace(/^\s*\d+\.\s+/, "").trim();
    const i = text.indexOf(" — ");
    return i > 0 ? { label: text.slice(0, i).trim(), detail: text.slice(i + 3).trim() } : { label: text, detail: "" };
  });
  return { question: lines.slice(0, start).join("\n").trim(), options };
}

/** The question as a late answer quotes it: on one line, cut. */
const quoted = (ask: Message): string => {
  const line = parseAsk(ask.body).question.replace(/\s+/g, " ").trim();
  return line.length > 160 ? `${line.slice(0, 160)}…` : line;
};

/** The new message a choice becomes once nothing waits on the question. */
export function lateAnswer(ask: Message, choice: string): string {
  return `${choice}\n\n> ${L("回答你之前问的：", "To your earlier question: ")}${quoted(ask)}`;
}

/** Whether a message is such an answer to this question (in any language). */
export function isLateAnswer(ask: Message, m: Message): boolean {
  if (m.type !== "task" || m.to !== ask.from || m.created_at <= ask.created_at) return false;
  const at = m.body.lastIndexOf("\n\n> ");
  const q = quoted(ask);
  return at > 0 && !!q && m.body.trimEnd().endsWith(q) && parseAsk(ask.body).options.some((o) => o.label === m.body.slice(0, at));
}

/** A command's permission, asked by its running step: once that has moved
 *  on, a yes approves nothing, so it cannot be given late. */
const isNativeApproval = (ask: Message): boolean => /^Approve this native operation once\?/.test(ask.body.trimStart());

function clock(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", hour12: false });
}

export function AskCard({ hubId, ask, answer, open, canAnswer, onAnswer, onLate, blocked = false }: {
  hubId: string;
  ask: Message;
  /** the steer that answered it, once there is one */
  answer?: Message;
  /** the task still waits on this question */
  open: boolean;
  /** you sent the task (or it is the agent's own wakeup): you may answer */
  canAnswer: boolean;
  /** Keep a visible draft when a project poll reports a newer question. */
  blocked?: boolean;
  onAnswer?: (text: string, idempotencyKey: string) => Promise<void>;
  /** nothing waits on it any more, or it cannot be answered in place (no
   *  onAnswer): sends the choice as a new message */
  onLate?: (text: string, idempotencyKey: string) => Promise<void>;
}) {
  const { question, options } = parseAsk(ask.body);
  const [text, setText] = useState("");
  const [sending, setSending] = useState<string | null>(null);
  const [error, setError] = useState("");
  const locked = useRef(false);
  const { ignoreKeyDown, ...imeHandlers } = useImeGuard();
  const submission = useRef<{ question: string; text: string; key: string }>();
  const live = open && canAnswer && !answer && !!onAnswer;
  const late = (!open || !onAnswer) && canAnswer && !answer && !!onLate && options.length > 0 && !isNativeApproval(ask);
  const chosen = answer ? options.findIndex((o) => answer.body.trim() === o.label || answer.body.trim().startsWith(`${o.label}\n`)) : -1;

  const send = async (value: string) => {
    if (!(live || late) || !value.trim() || sending || locked.current || blocked) return;
    locked.current = true;
    setSending(value);
    setError("");
    const text = value.trim();
    try {
      if (submission.current?.question !== ask.id || submission.current.text !== text)
        submission.current = { question: ask.id, text, key: queuedId() };
      await (late ? onLate! : onAnswer!)(text, submission.current.key);
      submission.current = undefined;
      setText("");
    } catch (e) {
      setError((e as Error)?.message || L("没发出去", "Not sent"));
    } finally {
      locked.current = false;
      setSending(null);
    }
  };

  return (
    <div className={cn("ask", live && "is-live", answer && "is-answered")} data-ask={ask.id} aria-busy={!!sending}>
      <div className="ask-head">
        <CircleHelp className="ask-icon" />
        <span className="ask-title">
          {answer ? L("问过你", "Asked you") : open ? (canAnswer ? L("需要你决定", "Needs your decision") : L("在等对方决定", "Waiting for a decision")) : L("问过", "Asked")}
        </span>
        <time className="ask-time" dateTime={ask.created_at}>{clock(ask.created_at)}</time>
      </div>
      <div className="ask-question"><MessageContent body={question || ask.body} /></div>
      {ask.attachments && ask.attachments.length > 0 && <MessageAttachments hubId={hubId} items={ask.attachments} />}
      {options.length > 0 && (
        <div className="ask-options" role="group" aria-label={L("选一个", "Choose one")}>
          {options.map((o, i) => (
            <button key={i} type="button" className={cn("ask-option", chosen === i && "is-chosen")} disabled={!(live || late) || !!sending || blocked}
              onClick={() => void send(o.label)}>
              <span className="ask-option-n">{chosen === i ? <Check /> : i + 1}</span>
              <span className="ask-option-text">
                <span className="ask-option-label">{o.label}</span>
                {o.detail && <span className="ask-option-detail">{o.detail}</span>}
              </span>
            </button>
          ))}
        </div>
      )}
      {late && !sending && <div className="ask-late">{open
        ? L("选一个，会作为新消息发给它。", "Choosing one sends it as a new message.")
        : L("它已经没在等这个回答了。现在选，会作为新消息发给它。", "It is no longer waiting on this. Choosing now sends it as a new message.")}</div>}
      {live && (
        <form className="ask-say" onSubmit={(e) => { e.preventDefault(); void send(text); }}>
          <input {...imeHandlers} onKeyDown={(e) => { ignoreKeyDown(e); }} className="ask-say-input" value={text} onChange={(e) => setText(e.target.value)} disabled={!!sending} readOnly={blocked}
            placeholder={options.length ? L("或者直接说…", "Or say it in words…") : L("写下你的回答…", "Write your answer…")} />
          <button type="submit" className="ask-say-send" disabled={!text.trim() || !!sending || blocked} aria-label={L("发送", "Send")} title={L("发送", "Send")}>
            <CornerDownLeft />
          </button>
        </form>
      )}
      {answer && (
        <div className="ask-answer">
          <Check />
          <span className="ask-answer-text">
            {chosen >= 0 ? L(E`你选了：${options[chosen].label}`, E`You chose: ${options[chosen].label}`) : L(E`你回答：${answer.body.trim()}`, E`You answered: ${answer.body.trim()}`)}
          </span>
          <time className="ask-time" dateTime={answer.created_at}>{clock(answer.created_at)}</time>
        </div>
      )}
      {sending && <div className="secret-status" role="status"><span className="app-spinner" />{L("正在发送…", "Sending…")}</div>}
      {error && <div className="ask-error" role="alert">{error}</div>}
    </div>
  );
}
