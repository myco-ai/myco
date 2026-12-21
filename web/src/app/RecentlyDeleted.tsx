import { useEffect, useState } from "react";
import type { Message } from "@/api";
import { ErrorText, Modal } from "@/app/dialogs";
import { setHidden } from "@/app/hidden";
import { summarize } from "@/app/summary";
import { L, E } from "@/lib/i18n";
import { timeAgo } from "@/lib/utils";

/**
 * 最近删除: the messages of this conversation you took out of your own view
 * (删除), to put back one by one or all at once, long after the moment's
 * 撤销 has gone. Nothing was deleted on the workspace, so nothing expires:
 * the agents kept their history, and a message put back is where it was.
 * Only messages loaded in the chat are listed (older ones come with
 * 加载更早的).
 */
export function RecentlyDeleted({ open, onClose, hubId, messages, nameOf, now, more, onMore, loadingMore }: {
  open: boolean;
  onClose: () => void;
  hubId: string;
  /** the deleted messages among those loaded, any order */
  messages: Message[];
  nameOf: (n: string) => string;
  now: number;
  /** older messages are not loaded yet */
  more?: boolean;
  onMore?: () => void;
  loadingMore?: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => { if (open) { setError(null); setBusy(false); } }, [open]);
  const items = [...messages].sort((a, b) => b.created_at.localeCompare(a.created_at));
  const restore = async (ids: string[]) => {
    setBusy(true);
    setError(null);
    try {
      await setHidden(hubId, ids, false);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal open={open} onOpenChange={(o) => !o && onClose()} title={L("最近删除", "Recently deleted")}
      description={L("你从这段对话里删掉的消息。只是从你这边去掉了，agent 那边的记录还在；恢复后回到原来的位置。",
        "Messages you deleted from this conversation. They were removed from your view only, and the agents still have them; restored, each goes back where it was.")}>
      <div data-testid="recently-deleted">
        {items.length === 0 ? (
          <div className="app-list"><div className="app-empty-note">{L("这段对话里没有删掉的消息。", "Nothing deleted in this conversation.")}</div></div>
        ) : (
          <div className="app-list conv-trash-list">
            {items.map((m) => (
              <div key={m.id} className="conv-trash-row" data-id={m.id}>
                <div className="conv-trash-text">
                  <div className="conv-trash-meta">{nameOf(m.from)} · {timeAgo(m.created_at, now)}</div>
                  <div className="conv-trash-body">{summarize(m)}</div>
                </div>
                <button type="button" className="app-btn app-btn-small" onClick={() => void restore([m.id])} disabled={busy}>{L("恢复", "Restore")}</button>
              </div>
            ))}
          </div>
        )}
        {more && onMore && (
          <div className="app-small-note">
            {L("更早的消息还没加载，那里删掉的不在这儿。", "Older messages are not loaded yet; what you deleted there is not listed.")}{" "}
            <button type="button" className="app-linklike" onClick={onMore} disabled={loadingMore}>{loadingMore ? L("正在加载…", "Loading…") : L("加载更早的", "Load earlier")}</button>
          </div>
        )}
        <ErrorText error={error} />
        <div className="app-modal-actions">
          <button type="button" className="app-btn" onClick={onClose}>{L("关闭", "Close")}</button>
          {items.length > 1 && (
            <button type="button" className="app-btn app-btn-primary" onClick={() => void restore(items.map((m) => m.id))} disabled={busy}>
              {L(E`全部恢复（${items.length}）`, E`Restore all (${items.length})`)}
            </button>
          )}
        </div>
      </div>
    </Modal>
  );
}
