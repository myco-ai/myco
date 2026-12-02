import { useEffect, useState } from "react";
import { appApi } from "@/appapi";
import { ImportConversations } from "@/app/ImportConversations";
import { Modal } from "@/app/dialogs";
import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { localPreferences } from "@/lib/localPreferences";

const OFFER_DONE = "myco-conversation-import-done";
/** This computer's first-run offer is separate from the guide's reopen action. */
export function importOfferPending() {
  try { return localPreferences.getItem(OFFER_DONE) !== "1"; } catch { return false; }
}
export function dismissImportOffer() {
  try { localPreferences.setItem(OFFER_DONE, "1"); } catch { /* storage unavailable */ }
}

export function useImportSources() {
  const [sources, setSources] = useState<string[]>([]);
  useEffect(() => {
    let off = false;
    appApi.importSources().then((r) => {
      if (!off) setSources([...new Set(r.sources.map((s) => s.source))]);
    }, () => undefined);
    return () => { off = true; };
  }, []);
  return sources;
}

export function importSourceName(sources: string[]) {
  return sources.map((s) => s === "orca" ? "Orca" : s).join(" / ");
}

/** The same list is opened by the first-run offer and the quiet Settings row. */
export function ConversationImport({ sources, hubId, onAdded, onClose }: {
  sources: string[];
  hubId: string;
  onAdded: (agent: string, sessionId: string) => Promise<void>;
  onClose: () => void;
}) {
  const [source, setSource] = useState(sources[0] || "t3code");
  const [busy, setBusy] = useState(false);
  return <Modal open onOpenChange={(open) => { if (!open && !busy) onClose(); }}
    title={L("导入已有会话", "Import existing conversations")}
    description={L("选择要加入当前工作区的会话。", "Choose conversations to bring into this workspace.")}
    className="app-modal-import app-modal-steady">
    {sources.length > 1 && <div className="seg add-tabs" role="tablist" aria-label={L("导入来源", "Import source")}>
      {sources.map((s) => <button key={s} type="button" role="tab" disabled={busy}
        aria-selected={source === s} className={cn("seg-btn", source === s && "active")} onClick={() => setSource(s)}>{s === "orca" ? "Orca" : s}</button>)}
    </div>}
    <ImportConversations source={source} hubId={hubId} onAdded={onAdded} onBusy={setBusy} />
    <div className="app-modal-actions"><button type="button" className="app-btn" disabled={busy} onClick={onClose}>{L("完成", "Done")}</button></div>
  </Modal>;
}

export function ConversationImportSetting({ hubId, onAdded }: { hubId: string; onAdded: () => Promise<void> }) {
  const sources = useImportSources();
  const [open, setOpen] = useState(false);
  if (!sources.length) return null;
  const name = importSourceName(sources);
  return <>
    <div className="app-kv app-about-update" data-setting="conversation-import" data-testid="settings-conversation-import">
      <span className="app-kv-label">{L(E`从 ${name} 导入会话`, E`Import conversations from ${name}`)}</span>
      <span className="app-kv-value"><button type="button" className="app-btn app-btn-quiet" disabled={!hubId} onClick={() => setOpen(true)}>{L("打开", "Open")}</button></span>
    </div>
    {open && <ConversationImport sources={sources} hubId={hubId} onAdded={onAdded} onClose={() => setOpen(false)} />}
  </>;
}
