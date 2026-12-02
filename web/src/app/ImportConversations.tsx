import { useEffect, useRef, useState } from "react";
import { Check } from "lucide-react";
import { appApi, type ImportConversation } from "@/appapi";
import { L, E } from "@/lib/i18n";
import { ErrorText } from "@/app/dialogs";
import { cn, timeAgo } from "@/lib/utils";

export function ImportConversations({ source, hubId, onAdded, onBusy }: { source: string; hubId: string; onBusy: (busy: boolean) => void; onAdded: (agent: string, sessionId: string) => Promise<void> }) {
  const [rows, setRows] = useState<ImportConversation[] | null>(null);
  const [selected, setSelected] = useState(new Set<string>());
  const [done, setDone] = useState(new Set<string>());
  const [copy, setCopy] = useState(true);
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  const [error, setError] = useState<unknown>(null);
  const [query, setQuery] = useState("");
  useEffect(() => {
    let off = false;
    setRows(null); setSelected(new Set()); setDone(new Set()); setError(null); setQuery(""); setCopy(true);
    appApi.importSessions(source).then((r) => { if (!off) setRows(r.conversations); }).catch((e) => { if (!off) setError(e); });
    return () => { off = true; };
  }, [source]);
  useEffect(() => { onBusy(busy); return () => onBusy(false); }, [busy, onBusy]);
  const toggle = (id: string) => setSelected((old) => { const next = new Set(old); if (next.has(id)) next.delete(id); else next.add(id); return next; });
  const importing = async () => {
    if (running.current) return;
    running.current = true;
    setBusy(true); setError(null);
    try {
      for (const row of rows || []) {
        if (!selected.has(row.id) || done.has(row.id)) continue;
        const result = await appApi.localJoin(hubId, { import_source: source, import_id: row.id, fork: copy, cli: row.harness || "", session_id: row.session_id || "", workdir: row.workdir || "" });
        setDone((old) => new Set(old).add(row.id));
        setSelected((old) => { const next = new Set(old); next.delete(row.id); return next; });
        await onAdded(result.agent, row.session_id || "");
      }
    } catch (e) { setError(e); } finally { running.current = false; setBusy(false); }
  };
  const visible = (rows || []).filter((r) => [r.title, r.provider, r.workdir].join(" ").toLowerCase().includes(query.toLowerCase()));
  return <div className="add-pane import-conversations" data-testid="import-conversations">
    <div className="add-note">{L(E`请先在 ${source} 中关闭这些会话，或导入副本，避免同时使用同一会话。`, E`Close these conversations in ${source} first, or import copies to avoid using the same session at once.`)}</div>
    <input className="app-input add-search" aria-label={L("搜索导入会话", "Search conversations to import")} placeholder={L("找一个会话：标题、文件夹", "Find a session: title, folder")} value={query} onChange={(e) => setQuery(e.target.value)} disabled={busy} />
    {rows === null && !error && <div className="add-note" role="status">{L("正在读取会话列表…", "Reading conversations…")}</div>}
    {rows?.length === 0 && <div className="app-empty-note">{L("没有可显示的会话。", "No conversations to show.")}</div>}
    {rows && rows.length > 0 && visible.length === 0 && <div className="app-empty-note">{L("没找到。", "Nothing matches.")}</div>}
    <div className="add-sessions">
      {visible.map((r) => {
        const checked = selected.has(r.id); const imported = done.has(r.id);
        return <label key={r.id} className={cn("import-row", checked && "is-on", (r.unsupported || imported) && "is-unavailable")}>
          <input type="checkbox" checked={checked} disabled={busy || !!r.unsupported || imported || (copy && !r.forkable)} onChange={() => toggle(r.id)} />
          <span className="import-check" aria-hidden>{(checked || imported) && <Check />}</span>
          <span className="import-details"><b>{r.title || L("未命名会话", "Untitled conversation")}</b>
            <small>{r.provider} · {r.last_active && timeAgo(r.last_active, Date.now())}</small>
            <small className="mono" title={r.workdir}>{r.workdir}</small>
            {r.unsupported && <small>{L("暂不支持导入，请使用本机已有会话列表。", "Import unavailable; use the local session list.")}</small>}
            {imported && <small>{L("已导入", "Imported")}</small>}
          </span>
        </label>;
      })}
    </div>
    <label className="import-copy"><input type="checkbox" checked={copy} disabled={busy} onChange={(e) => { setCopy(e.target.checked); setSelected(new Set()); }} /><span className="import-check" aria-hidden>{copy && <Check />}</span>{L("导入副本，保留原会话", "Import copies, keeping the originals")}</label>
    <ErrorText error={error} />
    <div className="add-foot"><span className="add-note">{L(E`已选择 ${selected.size} 个会话`, E`${selected.size} conversations selected`)}</span><button type="button" className="app-btn app-btn-primary" disabled={busy || selected.size === 0 || !hubId} onClick={() => void importing()}>{busy ? L("正在导入…", "Importing…") : L("导入会话", "Import conversations")}</button></div>
  </div>;
}
