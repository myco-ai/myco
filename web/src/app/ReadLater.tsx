import { useEffect, useRef, useState } from "react";
import { BookmarkPlus, Check, Clipboard as ClipboardIcon, Globe } from "lucide-react";
import { Modal } from "@/app/dialogs";
import { ApiError, appApi } from "@/appapi";
import type { ReadLaterSaved } from "@/api";
import { openPage } from "@/app/pages";
import { L, E } from "@/lib/i18n";
import type { ReadLaterAsk } from "./read-later-event";
import { findLink } from "./read-later-link";

interface Tab { browser: string; url: string; title?: string }

/**
 * "Save to read later" (稍后读): the menu bar / tray item and ⌘⇧S. It offers
 * the front tab of each browser on this Mac and a link on the clipboard, or
 * takes a pasted one, and saves it to your read-later page in the shown
 * workspace (made the first time). The hub dedups the link and hands it to
 * the page's agent.
 */
export function ReadLaterDialog({ open, hubId, ask, onOpenChange }: { open: boolean; hubId: string; ask?: ReadLaterAsk | null; onOpenChange: (o: boolean) => void }) {
  const [url, setUrl] = useState("");
  const [title, setTitle] = useState("");
  const [note, setNote] = useState("");
  const [tabs, setTabs] = useState<Tab[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState<ReadLaterSaved | null>(null);
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    setUrl(ask?.url || ""); setTitle(ask?.title || ""); setNote(ask?.note || ""); setTabs([]); setError(""); setSaved(null); setBusy(false);
    let live = true;
    if (ask) return;
    appApi.readLaterSuggest().then((s) => {
      if (!live) return;
      // the clipboard's link, after the browsers' tabs (unless one shows it)
      const offered = [...(s.tabs || [])];
      if (s.clipboard && !offered.some((t) => t.url === s.clipboard)) offered.push({ browser: "", url: s.clipboard });
      setTabs(offered);
      const first = s.tabs?.[0];
      setUrl((cur) => cur || first?.url || s.clipboard || "");
      if (first && !s.clipboard) setTitle(first.title || "");
      window.setTimeout(() => input.current?.select(), 0);
    }, () => undefined);
    return () => { live = false; };
  }, [open, ask]);
  // Closing tells whoever asked (a page) what was saved.
  const close = (o: boolean) => {
    if (!o) ask?.done?.(saved);
    onOpenChange(o);
  };

  const link = findLink(url);
  const save = async () => {
    if (!link || busy) return;
    setBusy(true); setError("");
    try {
      const fromTab = tabs.find((t) => t.url === link);
      setSaved(await appApi.saveReadLater(hubId, { url: link, ...(title.trim() ? { title: title.trim() } : {}), ...(note.trim() ? { note: note.trim() } : {}), source: ask?.source || (fromTab ? "browser" : "desktop") }));
    } catch (e) {
      setError(e instanceof ApiError && e.status === 404 && !/page|app/i.test(e.message)
        ? L("这个工作区的 Hub 还不支持稍后读，请升级到 v0.24.19 或更新。", "This workspace's hub cannot save for later yet: upgrade it to v0.24.19 or later.")
        : (e as Error).message || L("没有存上", "Could not save it"));
    } finally {
      setBusy(false);
    }
  };

  const done = saved && (saved.result === "already" ? L("已经在稍后读里了", "Already in Read later")
    : saved.result === "restored" ? L("放回了稍后读的收件箱", "Back in your Read later inbox")
    : L("存到了稍后读", "Saved to Read later"));

  return (
    <Modal open={open} onOpenChange={close} className="rl-dialog" title={L("稍后读", "Read later")}
      description={saved ? undefined : L("存一个链接，稍后在「稍后读」里看。处理它的会话会抓取正文、写摘要。", "Save a link to read later. The page's agent fetches the text and writes a summary.")}>
      {saved ? (
        <div className="app-confirm-subject rl-done">
          <span className="app-row-icon"><Check /></span>
          <div className="app-row-main">
            <div className="app-row-title">{done}</div>
            <div className="app-row-sub"><span className="txt">{saved.handed_to
              ? L(E`已交给 ${saved.handed_to} 处理`, E`${saved.handed_to} will process it`)
              : saved.page_created ? L("新建了你的稍后读页面", "Made your Read later page") : saved.page.name}</span></div>
          </div>
        </div>
      ) : (
        <form onSubmit={(e) => { e.preventDefault(); void save(); }}>
          {tabs.length > 0 && (
            <div className="app-list rl-tabs">
              {tabs.map((t) => (
                <button type="button" key={`${t.browser}/${t.url}`} className={"app-row" + (t.url === link ? " is-on" : "")} onClick={() => { setUrl(t.url); setTitle(t.title || ""); }}>
                  <span className="app-row-icon">{t.browser ? <Globe /> : <ClipboardIcon />}</span>
                  <div className="app-row-main">
                    <div className="app-row-title">{t.title || t.url}</div>
                    <div className="app-row-sub"><span className="rl-from">{t.browser || L("剪贴板", "Clipboard")}</span><span className="sep">·</span><span className="mono txt">{t.url}</span></div>
                  </div>
                  {t.url === link && <span className="app-row-icon"><Check /></span>}
                </button>
              ))}
            </div>
          )}
          <label className="app-field">
            <span className="app-field-label">{L("链接", "Link")}</span>
            <input ref={input} className="app-input" value={url} autoFocus placeholder="https://" spellCheck={false}
              onChange={(e) => { setUrl(e.target.value); setTitle(""); }} />
          </label>
          <label className="app-field">
            <span className="app-field-label">{L("备注（可不填）", "Note (optional)")}</span>
            <input className="app-input" value={note} onChange={(e) => setNote(e.target.value)} />
          </label>
          {url.trim() !== "" && !link && <p className="app-error-text">{L("这不是网页链接", "That is not a web link")}</p>}
          {error && <p className="app-error-text">{error}</p>}
          <div className="app-modal-actions">
            <button type="button" className="app-btn" onClick={() => close(false)}>{L("取消", "Cancel")}</button>
            <button type="submit" className="app-btn app-btn-primary" disabled={!link || busy || !hubId}>
              <BookmarkPlus />{busy ? L("正在存…", "Saving…") : L("存下", "Save")}
            </button>
          </div>
        </form>
      )}
      {saved && (
        <div className="app-modal-actions">
          <button type="button" className="app-btn" onClick={() => close(false)}>{L("完成", "Done")}</button>
          <button type="button" className="app-btn app-btn-primary" onClick={() => { close(false); openPage({ kind: "page", hubId, id: saved.page.id }); }}>{L("打开稍后读", "Open Read later")}</button>
        </div>
      )}
    </Modal>
  );
}
