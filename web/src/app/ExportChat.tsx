import { useEffect, useRef, useState } from "react";
import { Check } from "lucide-react";
import type { Message } from "@/api";
import { ApiError, appApi } from "@/appapi";
import { eachOf, Stopped } from "@/app/chatAll";
import { ErrorText, Modal } from "@/app/dialogs";
import { exportName, stepsOf, toJsonl, toMarkdown, type ExportFormat, type ExportStep } from "@/app/chatExport";
import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/**
 * Exporting a conversation: Markdown (to read and share) or JSON Lines (for
 * programs), with or without the agents' work steps; saved to Downloads.
 * The whole conversation is read for it, not only what is on screen, and
 * exported as the App shows it, decrypted: an end-to-end encrypted chat
 * says that the file is not.
 */
export function ExportChat({ open, onClose, hubId, withWhom, messages, more, readAll, nameOf }: {
  open: boolean;
  onClose: () => void;
  hubId: string;
  /** whom the conversation is with (its title and the file's name) */
  withWhom: string;
  /** those on screen; with more, there are older ones */
  messages: Message[];
  more: boolean;
  /** reads every one there is; Stopped when called off */
  readAll: (onCount: (n: number) => void, stopped: () => boolean) => Promise<Message[]>;
  nameOf: (n: string) => string;
}) {
  const [format, setFormat] = useState<ExportFormat>("md");
  const [steps, setSteps] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  // Where it is: how many messages are read, then how many tasks' steps.
  const [progress, setProgress] = useState("");
  const [saved, setSaved] = useState<{ path: string; count: number; missed: number } | null>(null);
  const [sealed, setSealed] = useState(false);
  // The export under way; another number calls it off.
  const turn = useRef(0);
  // While its file is being saved: the id to call that off by.
  const saving = useRef("");
  const [canceling, setCanceling] = useState(false);
  // Canceled too late: the file is there.
  const [late, setLate] = useState(false);
  useEffect(() => {
    if (open) { setError(null); setSaved(null); setBusy(false); setProgress(""); setSealed(false); setCanceling(false); setLate(false); }
    return () => {
      turn.current += 1;
      // (the chat was left meanwhile)
      if (saving.current) void appApi.cancelExport(saving.current).catch(() => undefined);
      saving.current = "";
    };
  }, [open]);

  const cancel = async () => {
    const id = saving.current;
    if (!busy || !id) { onClose(); return; }
    // The file may be there already: closed only once it is known that none is.
    setCanceling(true);
    setProgress(L("正在取消…", "Canceling…"));
    const r = await appApi.cancelExport(id).catch(() => null);
    if (r && !r.path) { saving.current = ""; onClose(); return; }
    // Saved, or no answer: the saving itself says how it ended (go).
    setLate(true);
  };
  const encrypted = sealed || messages.some((m) => m.e2e);

  const go = async () => {
    const mine = turn.current += 1;
    const stopped = () => turn.current !== mine;
    setBusy(true);
    setError(null);
    setSaved(null);
    setCanceling(false);
    setLate(false);
    try {
      const reading = (n: number) => { if (!stopped()) setProgress(L(E`正在读取消息… ${n} 条`, E`Reading messages… ${n}`)); };
      reading(0);
      const all = await readAll(reading, stopped);
      if (stopped()) return;
      if (all.some((m) => m.e2e)) setSealed(true);
      let missed = 0;
      let byTask: Map<string, ExportStep[]> | undefined;
      if (steps) {
        const found = byTask = new Map();
        const tasks = all.filter((m) => m.type === "task");
        let read = 0;
        await eachOf(tasks, 4, async (t) => {
          if (stopped()) return;
          // A task without a run (or a hub without traces) has no steps.
          const tr = await appApi.trace(hubId, t.id).catch((e) => {
            if (!(e instanceof ApiError && (e.status === 404 || e.status === 403))) missed += 1;
            return null;
          });
          const ls = tr ? stepsOf(tr.events || []) : [];
          if (ls.length) found.set(t.id, ls);
          read += 1;
          if (!stopped()) setProgress(L(E`正在读取过程… ${read}/${tasks.length}`, E`Reading work steps… ${read}/${tasks.length}`));
        });
        if (stopped()) return;
      }
      setProgress(L("正在保存…", "Saving…"));
      const content = format === "md"
        ? toMarkdown(all, { title: L(E`和 ${withWhom} 的对话`, E`Conversation with ${withWhom}`), nameOf, steps: byTask })
        : toJsonl(all, byTask);
      saving.current = crypto.randomUUID?.() || `${Date.now()}-${Math.random()}`;
      const r = await appApi.saveExport(saving.current, exportName(withWhom, format), content);
      if (!stopped() && r.path) setSaved({ path: r.path, count: all.length, missed });
    } catch (e) {
      if (!stopped() && !(e instanceof Stopped)) setError(e);
    } finally {
      if (!stopped()) { saving.current = ""; setBusy(false); setCanceling(false); setProgress(""); }
    }
  };

  return (
    <Modal open={open} onOpenChange={(o) => !o && !busy && onClose()} title={L("导出对话", "Export the conversation")}
      description={L(E`和 ${withWhom} 的全部消息，存到「下载」文件夹。`, E`All messages with ${withWhom}, saved to Downloads.`)}>
      <div data-testid="export-chat">
        <div className="app-field">
          <span className="app-field-label">{L("格式", "Format")}</span>
          <div className="seg" role="tablist" aria-label={L("格式", "Format")}>
            <button type="button" role="tab" aria-selected={format === "md"} className={cn("seg-btn", format === "md" && "active")} onClick={() => setFormat("md")} disabled={busy}>Markdown</button>
            <button type="button" role="tab" aria-selected={format === "jsonl"} className={cn("seg-btn", format === "jsonl" && "active")} onClick={() => setFormat("jsonl")} disabled={busy}>JSONL</button>
          </div>
          <div className="app-small-note">{format === "md"
            ? L("给人看：发给别人、存档。按时间排，写着谁说的、什么时候、附件名。", "For people: to share or keep. In time order, with who said it, when, and attachment names.")
            : L("给程序用：一行一条消息，myco 自己的字段（和 myco thread export 一样）。", "For programs: one message per line, myco's own fields (as myco thread export writes).")}</div>
        </div>
        <label className="app-check-line">
          <input type="checkbox" checked={steps} onChange={(e) => setSteps(e.target.checked)} disabled={busy || (!more && !messages.some((m) => m.type === "task"))} />
          <span>{L("带上 agent 干活的过程", "Include the agents' work steps")}
            <small>{L("每个任务下面列出它用了哪些工具：读了什么、跑了什么命令。", "Under each task: the tools it used, what it read, which commands it ran.")}</small></span>
        </label>
        {encrypted && <div className="app-small-note" data-testid="export-plain">{L("这段对话是端到端加密的，导出的文件是解密后的明文，注意保管。", "This conversation is end-to-end encrypted; the exported file is decrypted plain text. Keep it safe.")}</div>}
        <ErrorText error={error} />
        {busy && progress && <div className="app-small-note" role="status" data-testid="export-progress">{progress}</div>}
        {saved && <div className="ws-command-done" data-testid="export-saved"><Check /><span>{L(E`${saved.count} 条消息，已存到：`, E`${saved.count} messages, saved to: `)}<span className="mono">{saved.path}</span></span></div>}
        {saved && late && <div className="app-small-note" data-testid="export-late">{L("取消晚了一步，文件已经存好了；不需要的话自己删掉。", "Canceled too late: the file was already saved. Delete it if you do not need it.")}</div>}
        {!!saved?.missed && <div className="app-small-note" data-testid="export-missed">{L(E`有 ${saved.missed} 个任务的过程没读到，文件里没有；消息是全的。`, E`The work steps of ${saved.missed} tasks could not be read and are not in the file; the messages are complete.`)}</div>}
        <div className="app-modal-actions">
          <button type="button" className="app-btn" onClick={() => void cancel()} disabled={canceling}>{saved ? L("好", "OK") : L("取消", "Cancel")}</button>
          <button type="button" className="app-btn app-btn-primary" onClick={() => void go()} disabled={busy || messages.length === 0}>
            {busy ? L("正在导出…", "Exporting…") : L("导出", "Export")}
          </button>
        </div>
      </div>
    </Modal>
  );
}
