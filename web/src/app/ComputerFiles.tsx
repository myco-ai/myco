import { useEffect, useRef, useState } from "react";
import { ArrowLeft, ChevronRight, File, FileText, Folder, Link2, RefreshCw } from "lucide-react";
import { ApiError, appApi, type MachineFiles } from "@/appapi";
import type { Machine } from "@/api";
import { ErrorText, type ErrorSummary } from "@/app/dialogs";
import { Markdown } from "@/app/Markdown";
import { CopyButton } from "@/app/copy";
import { bytes, cn, timeAgo } from "@/lib/utils";
import { L, E } from "@/lib/i18n";

/*
 * 文件: a computer's files, as a view of it beside its terminal. Read-only
 * and for its owner: what the workspace may start sessions in (its
 * allowed folders, else its home), never a credentials directory. A
 * folder lists its contents; a text file shows its text (at most 100 KB).
 * What it shows travels through the workspace, as terminal output does.
 */

/** The separator a path there uses ("\\" for a Windows path outside home). */
const sepOf = (p: string) => (p.startsWith("~") || p.includes("/") || !p.includes("\\") ? "/" : "\\");
const join = (dir: string, name: string) => {
  const s = sepOf(dir);
  return dir.endsWith(s) ? dir + name : dir + s + name;
};
/** The allowed folder a path is in (the longest), and its parts below it. */
function crumbsOf(path: string, roots: string[]): { root: string; parts: string[] } {
  const inside = (r: string) => path === r || path.startsWith(r.endsWith(sepOf(r)) ? r : r + sepOf(r));
  const root = roots.filter(inside).sort((a, b) => b.length - a.length)[0] || path;
  const rest = path.slice(root.length).split(/[\\/]/).filter(Boolean);
  return { root, parts: rest };
}

/** What a refusal means, for people. */
function summaryOf(e: unknown): ErrorSummary | null {
  if (!(e instanceof ApiError)) return null;
  if (e.code === "too_old") return { message: L("这台电脑上的 myco 还看不了文件。", "The myco on this computer can't show its files yet."), suggestion: L("先升级它的 myco（电脑页顶上一键升级）。", "Upgrade its myco first (the upgrade at the top of this page).") };
  if (e.code === "hub_too_old") return { message: L("工作区的 myco 还不支持看电脑的文件。", "This workspace can't show a computer's files yet."), suggestion: L("先升级工作区，再试。", "Upgrade the workspace, then try again.") };
  if (e.code === "permission_denied") return { message: L("只有这台电脑的主人能看它的文件。", "Only this computer's owner can look at its files.") };
  return null;
}

type Opened = { path: string; view: MachineFiles };

export function ComputerFiles({ hubId, machine }: { hubId: string; machine: Machine }) {
  // The folder shown, and the file opened in it (if any).
  const [dir, setDir] = useState<Opened | null>(null);
  const [file, setFile] = useState<Opened | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [hidden, setHidden] = useState(false);
  const live = useRef(0);
  const [now, setNow] = useState(Date.now());

  const go = async (path: string, read = false) => {
    const n = ++live.current;
    setBusy(path || "~");
    setError(null);
    try {
      const view = await appApi.machineFiles(hubId, machine.id, path, read);
      if (n !== live.current) return;
      setNow(Date.now());
      if (read) setFile({ path: view.path, view });
      else { setDir({ path: view.path, view }); setFile(null); }
    } catch (e) {
      if (n === live.current) setError(e);
    } finally {
      if (n === live.current) setBusy(null);
    }
  };
  useEffect(() => {
    setDir(null); setFile(null); setError(null);
    if (machine.online) void go("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hubId, machine.id, machine.online]);

  if (!machine.online) return (
    <div className="pcd-empty" data-testid="pc-files-away">
      <span>{L("这台电脑现在不在线，看不了它的文件。", "This computer is away: its files can't be shown now.")}</span>
    </div>
  );

  const roots = dir?.view.roots || [];
  const where = file ? file.path : dir?.path || "";
  const { root, parts } = crumbsOf(dir?.path || "", roots);
  const entries = (dir?.view.entries || []).filter((x) => hidden || !x.name.startsWith("."));
  const hiddenCount = (dir?.view.entries || []).length - entries.length;
  const pathAt = (i: number) => parts.slice(0, i + 1).reduce((p, x) => join(p, x), root);
  const isMd = /\.(md|markdown)$/i.test(file?.path || "");

  return (
    <div className="pcf" data-testid="pc-files">
      <div className="pcd-term-bar pcf-bar">
        {roots.length > 1 && (
          <div className="seg seg-sm" role="tablist" aria-label={L("允许的文件夹", "Allowed folders")} data-testid="pc-files-roots">
            {roots.map((r) => (
              <button key={r} type="button" role="tab" aria-selected={r === root} className={cn("seg-btn mono", r === root && "active")} onClick={() => void go(r)}>{r}</button>
            ))}
          </div>
        )}
        <nav className="pcf-crumbs mono" aria-label={L("位置", "Location")} data-testid="pc-files-crumbs">
          {dir && <button type="button" className={cn(!parts.length && !file && "is-cur")} onClick={() => void go(root)}>{root}</button>}
          {parts.map((x, i) => (
            <span key={i} className="pcf-crumb"><ChevronRight />
              <button type="button" className={cn(i === parts.length - 1 && !file && "is-cur")} onClick={() => void go(pathAt(i))}>{x}</button>
            </span>
          ))}
          {file && <span className="pcf-crumb"><ChevronRight /><span className="is-cur">{file.path.split(/[\\/]/).pop()}</span></span>}
        </nav>
        {where && <CopyButton value={where} />}
        <button type="button" className="app-btn app-btn-small app-btn-plain" title={L("刷新", "Refresh")} aria-label={L("刷新", "Refresh")} disabled={!!busy}
          onClick={() => void (file ? go(file.path, true) : go(dir?.path || ""))}><RefreshCw className={cn(busy && "pcf-spin")} /></button>
      </div>

      <ErrorText error={error} summary={summaryOf(error)} onRetry={() => void go(dir?.path || "")} />

      {file ? (
        <section className="pcf-file" data-testid="pc-file">
          <header className="pcf-file-head">
            <button type="button" className="app-btn app-btn-small" onClick={() => setFile(null)}><ArrowLeft />{L("返回文件夹", "Back to folder")}</button>
            <span className="pcf-file-meta">{bytes(file.view.file?.size || 0)} · {L(E`${timeAgo(file.view.file?.modified, now)}改过`, E`changed ${timeAgo(file.view.file?.modified, now)}`)}</span>
          </header>
          {file.view.file?.binary ? (
            <p className="pcf-note">{L("这不是文本文件，这里不显示它的内容。", "This is not a text file, so its contents aren't shown here.")}</p>
          ) : (<>
            {file.view.file?.truncated && <p className="pcf-note">{L("文件比较大，这里只显示前 100 KB。", "A large file: only its first 100 KB is shown.")}</p>}
            {isMd ? <div className="pcf-md"><Markdown text={file.view.file?.text || ""} zoom={false} /></div>
              : <pre className="pcf-text mono">{file.view.file?.text || ""}</pre>}
          </>)}
        </section>
      ) : dir ? (
        <section className="pcf-list-wrap">
          {!dir.view.entries?.length ? <div className="pcd-empty"><span>{L("这个文件夹是空的。", "This folder is empty.")}</span></div> : (
            <div className="pcf-list" role="list" data-testid="pc-files-list">
              {entries.map((x) => {
                const Icon = x.dir ? Folder : /\.(md|markdown|txt|log|json|ya?ml|toml|go|ts|tsx|js|py|sh|rs|css|html)$/i.test(x.name) ? FileText : File;
                const path = join(dir.path, x.name);
                return (
                  <button key={x.name} type="button" role="listitem" className={cn("pcf-row", x.dir && "is-dir", busy === path && "is-busy")} onClick={() => void go(path, !x.dir)} title={path}>
                    <Icon className="pcf-icon" />
                    <span className="pcf-name mono">{x.name}{x.link && <Link2 className="pcf-link" aria-label={L("链接", "Link")} />}</span>
                    <span className="pcf-size">{x.dir ? "" : bytes(x.size)}</span>
                    <span className="pcf-when">{timeAgo(x.modified, now)}</span>
                  </button>
                );
              })}
            </div>
          )}
          <p className="pcf-foot">
            {hiddenCount > 0 && <button type="button" className="app-linklike" onClick={() => setHidden(true)}>{L(E`显示 ${hiddenCount} 个隐藏项`, E`Show ${hiddenCount} hidden`)}</button>}
            {hidden && <button type="button" className="app-linklike" onClick={() => setHidden(false)}>{L("不显示隐藏项", "Hide hidden items")}</button>}
            {dir.view.more && <span>{L("只列了前 500 项。", "Only the first 500 are listed.")}</span>}
            <span>{L("只读；只有你能看。只显示这台电脑允许开会话的文件夹，凭据目录（~/.ssh 这类）不显示。", "Read-only, and only you can see it. Only the folders this computer allows sessions in are shown, never credentials directories (~/.ssh and the like).")}</span>
          </p>
        </section>
      ) : busy ? <div className="pcd-empty"><span>{L("正在问这台电脑……", "Asking the computer…")}</span></div> : null}
    </div>
  );
}
