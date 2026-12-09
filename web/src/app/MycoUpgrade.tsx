import { useEffect, useRef, useState } from "react";
import { ArrowUpCircle, X } from "lucide-react";
import { ApiError, appApi } from "@/appapi";
import type { Machine } from "@/api";
import type { AgentRow } from "@/app/types";
import { ErrorText, Modal } from "@/app/dialogs";
import { CopyButton } from "@/app/copy";
import { hubAtLeast, waitForHubVersion } from "@/app/hubVersion";
import { ver } from "@/app/nodes";
import { L, E } from "@/lib/i18n";

/*
 * Bringing myco up to date from the App: a computer (its machine node
 * upgrades it and restarts its runner; this computer, the App itself), a
 * workspace (it upgrades itself and restarts). Where none of that works
 * (an older myco, a computer away), the command to run there.
 */

let latestOnce: Promise<string> | null = null;
/** The newest release ("" while unknown), as the App's update check knows it. */
export function useLatestRelease(): string {
  const [latest, setLatest] = useState("");
  useEffect(() => {
    latestOnce ??= appApi.update().then((u) => (u.latest || "").replace(/^v/, ""), () => "");
    let off = false;
    void latestOnce.then((v) => { if (!off) setLatest(v); });
    return () => { off = true; };
  }, []);
  return latest;
}

/** Whether version (a myco build) is behind latest ("" unknown: no). */
export function behind(version: string | undefined, latest: string): boolean {
  return !!latest && !!version && !hubAtLeast(version, latest);
}

/** Recover a folder permission action in place. A request being accepted
 * is not completion: observe the restarted workspace/runner's version
 * before resuming the original action, and never resume after leaving it. */
export function FolderUpgrade({ kind, hubId, version, manages, machine, here, signal, onReady, primary }: {
  kind: "hub" | "machine"; hubId: string; version?: string; manages: boolean;
  machine: Machine; here: boolean; signal: AbortSignal;
  /** the upgrade is the one thing to do here (a problem card): a primary button */
  primary?: boolean;
  onReady: (version: string) => Promise<void>;
}) {
  const release = useLatestRelease();
  const [checked, setChecked] = useState("");
  const [phase, setPhase] = useState<"" | "checking" | "upgrading" | "waiting">("");
  const [note, setNote] = useState("");
  const [denied, setDenied] = useState(false);
  const [unsupported, setUnsupported] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [target, setTarget] = useState("");
  const [observed, setObserved] = useState<string>();
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const alive = () => mounted.current && !signal.aborted;
  const latest = checked || release;
  const busy = !!phase;
  const current = !!latest && !!(observed || version) && hubAtLeast(observed || version, latest);
  const allowed = manages && !denied;
  const readVersion = async () => {
    if (kind === "hub") return (await appApi.hubs()).find(h => h.id === hubId)?.hub_version;
    const h = (await appApi.overview()).hubs.find(h => h.id === hubId);
    return h?.ok ? h.overview?.machines?.find(m => m.id === machine.id)?.myco_version : undefined;
  };
  useEffect(() => {
    let off = false;
    void readVersion().then(v => { if (!off && !signal.aborted) setObserved(v); }, () => {});
    return () => { off = true; };
  }, [kind, hubId, machine.id, signal]);
  const check = async () => {
    setPhase("checking"); setNote("");
    try {
      const r = await appApi.update();
      if (alive()) setChecked((r.latest || "").replace(/^v/, ""));
    } catch { /* Unknown is not evidence there is no newer release. */ }
    finally { if (alive()) setPhase(""); }
  };
  const go = async () => {
    setConfirm(false); setNote(""); setPhase("upgrading");
    try {
      let want = target;
      if (!want) {
        if (kind === "hub") want = (await appApi.upgradeHub(hubId)).to;
        else if (here) want = (await appApi.upgradeMyco()).version;
        else want = (await appApi.upgradeMachine(hubId, machine.id)).to || latest;
        if (!alive()) return;
        setTarget(want);
      }
      if (!want) throw new Error("upgrade target missing");
      setPhase("waiting");
      const confirmed = await waitForHubVersion(want, readVersion, undefined, signal);
      if (!alive()) return;
      if (!confirmed) {
        setNote(L("升级已请求，还没确认完成。", "Upgrade requested; completion is not confirmed yet."));
        return;
      }
      await onReady(want);
    } catch (e) {
      if (!alive()) return;
      if (e instanceof ApiError && (e.status === 401 || e.status === 403)) setDenied(true);
      else if (e instanceof ApiError && (e.code === "too_old" || e.code === "hub_too_old")) setUnsupported(true);
      else {
        const v = await readVersion().catch(() => undefined);
        if (!alive()) return;
        setObserved(v);
        setNote(L("升级没完成，请重试。", "The upgrade did not finish. Please try again."));
      }
    } finally { if (alive()) setPhase(""); }
  };
  const text = !allowed ? kind === "hub" ? L("请工作区管理员升级。", "Ask a workspace administrator to upgrade.") : L("只有这台电脑的主人能升级。", "Only this computer's owner can upgrade it.")
    : busy ? phase === "checking" ? L("正在检查更新…", "Checking for updates…") : phase === "waiting" ? L("正在等升级完成…", "Waiting for the upgrade to finish…") : L("正在升级…", "Upgrading…")
    : unsupported ? L("暂时无法从 App 升级，请联系管理员。", "Upgrading from the App is unavailable. Contact an administrator.")
      : current && !target ? L("最新版本还不支持，等下一个版本。", "The latest release does not support this yet. Wait for the next release.")
      : note || (!latest ? L("暂时查不到最新版本。", "The latest version is unavailable.")
      : kind === "hub" ? L("先升级工作区，完成后自动继续。", "Upgrade the workspace, then continue automatically.") : L("先升级这台电脑，完成后自动继续。", "Upgrade this computer, then continue automatically."));
  return <span className="mdirs-upgrade" data-testid="folder-upgrade" role="status">
    <span>{busy && <span className="app-spinner" />}{text}</span>
    {allowed && !unsupported && (!current || target) && !busy && (latest
      ? <button type="button" className={primary ? "app-btn app-btn-small app-btn-primary" : "app-btn app-btn-small"} data-testid="allow-folder-upgrade" onClick={() => target ? void go() : setConfirm(true)}>{target ? L("继续检查", "Check again") : kind === "hub" ? L("升级工作区", "Upgrade the workspace") : L("升级这台电脑", "Upgrade this computer")}</button>
      : <button type="button" className="app-btn app-btn-small" onClick={() => void check()}>{L("检查更新", "Check for updates")}</button>)}
    <Modal open={confirm} onOpenChange={setConfirm} title={kind === "hub" ? L("升级工作区？", "Upgrade the workspace?") : L("升级这台电脑？", "Upgrade this computer?")} className="app-confirm">
      <p>{kind === "hub" ? L("升级时工作区会短暂重启，完成后自动继续。", "The workspace briefly restarts during the upgrade, then continues automatically.") : L("升级会重启这台电脑上的 myco，正在跑的任务会中断，完成后自动继续。", "Upgrading restarts myco on this computer and interrupts running tasks, then continues automatically.")}</p>
      <div className="app-modal-actions">
        <button type="button" className="app-btn" onClick={() => setConfirm(false)}>{L("取消", "Cancel")}</button>
        <button type="button" className="app-btn app-btn-primary" data-testid="confirm-folder-upgrade" onClick={() => void go()}>{kind === "hub" ? L("升级工作区", "Upgrade the workspace") : L("升级这台电脑", "Upgrade this computer")}</button>
      </div>
    </Modal>
  </span>;
}

type How = "here" | "node" | "none";
export function upgradeHow(m: Machine, here: boolean): How {
  if (here) return "here";
  if (m.online && m.can_spawn) return "node";
  return "none";
}

/** Upgrades one computer; resolves with what to say. */
export async function upgradeComputer(hubId: string, m: Machine, here: boolean): Promise<string> {
  if (here) {
    const r = await appApi.upgradeMyco();
    return L(E`已升级到 ${ver(r.version)}，后台已重启`, E`Upgraded to ${ver(r.version)}; restarted`);
  }
  const r = await appApi.upgradeMachine(hubId, m.id);
  if (!r.to) return L("已经是最新的了", "Already up to date");
  return r.restarting
    ? L(E`已升级到 ${ver(r.to)}，它的后台几秒后重启`, E`Upgraded to ${ver(r.to)}; its runner restarts in a few seconds`)
    : L(E`已升级到 ${ver(r.to)}；它的后台不是服务，要手动重启一次`, E`Upgraded to ${ver(r.to)}; restart its runner by hand`);
}

/** A computer's version, and the way to bring it up to date. */
export function MachineUpgrade({ hubId, machine, here, latest, onDone }: {
  hubId: string; machine: Machine; here: boolean; latest: string; onDone?: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState("");
  const [error, setError] = useState<unknown>(null);
  if (!behind(machine.myco_version, latest) && !done) return null;
  const how = upgradeHow(machine, here);
  const tooOld = error instanceof ApiError && error.code === "too_old";
  const go = async () => {
    setBusy(true);
    setError(null);
    try {
      setDone(await upgradeComputer(hubId, machine, here));
      window.setTimeout(() => onDone?.(), 8000);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="app-notice mu" data-testid="machine-upgrade">
      <ArrowUpCircle />
      <div>
        <div className="mu-text">
          {done || L(E`myco ${ver(machine.myco_version)} 不是最新（最新 ${ver(latest)}）`, E`myco ${ver(machine.myco_version)} is not the latest (${ver(latest)})`)}
        </div>
        {!done && how !== "none" && !tooOld && (
          <>
            <div className="mu-note">{L("升级会重启它上面的 myco 后台，正在跑的任务会中断。", "Upgrading restarts myco there; tasks running on it are cut short.")}</div>
            <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={busy} onClick={() => void go()}>
              {busy ? <><span className="app-spinner" />{L("正在升级…", "Upgrading…")}</> : L("升级", "Upgrade")}
            </button>
          </>
        )}
        {!done && (how === "none" || tooOld) && (
          <>
            <div className="mu-note">{!machine.online
              ? L("它现在不在线：上线后这里就能一键升级；也可以在那台电脑上运行：", "It is away: once it is back it upgrades from here; or run this on it:")
              : L("它上面的 myco 太旧，还不能从这里升级：在那台电脑上运行这一次（或在下面「检查和修复」设好 SSH 后在这里升级），以后就能一键升级了：", "Its myco is too old to be upgraded from here: run this on it once (or set up SSH under Check and fix below); after that it upgrades with a click:")}</div>
            <div className="app-command"><code>myco upgrade</code><CopyButton value="myco upgrade" /></div>
          </>
        )}
        {!tooOld && <ErrorText error={error} />}
      </div>
    </div>
  );
}

/** Every computer behind the latest release, upgraded in turn. */
// Closing the notice lasts until a newer release is out.
const DISMISS_KEY = "myco.upgradeAll.dismissed";
function dismissedFor(): string {
  try { return localStorage.getItem(DISMISS_KEY) || ""; } catch { return ""; }
}

/** One quiet line over the computers when some run an older myco: how
 *  many, upgrade them all, the list on demand, and × to close it until the
 *  next release. Each computer's card also says 可升级. */
export function UpgradeAll({ items, latest, onDone }: {
  items: { hubId: string; m: Machine; here: boolean }[]; latest: string; onDone?: () => void;
}) {
  const [busy, setBusy] = useState<string>("");
  const [results, setResults] = useState<Record<string, string>>({});
  const [open, setOpen] = useState(false);
  const [dismissed, setDismissed] = useState(dismissedFor);
  // Those behind, and those just upgraded (their result stays in view).
  const old = items.filter((x) => behind(x.m.myco_version, latest) || results[x.m.id]);
  const working = !!busy || Object.keys(results).length > 0;
  if (!old.length || (dismissed === latest && !working)) return null;
  const able = old.filter((x) => !results[x.m.id] && upgradeHow(x.m, x.here) !== "none");
  const go = async () => {
    setOpen(true);
    for (const x of able) {
      setBusy(x.m.id);
      try {
        const said = await upgradeComputer(x.hubId, x.m, x.here);
        setResults((r) => ({ ...r, [x.m.id]: said }));
      } catch (e) {
        setResults((r) => ({ ...r, [x.m.id]: e instanceof Error ? e.message : String(e) }));
      }
    }
    setBusy("");
    window.setTimeout(() => onDone?.(), 8000);
  };
  const close = () => {
    try { localStorage.setItem(DISMISS_KEY, latest); } catch { /* closed for this run only */ }
    setDismissed(latest);
  };
  return (
    <div className="mu-bar" data-testid="upgrade-all">
      <div className="mu-bar-line">
        <ArrowUpCircle />
        <span className="mu-bar-text">{L(E`${old.length} 台电脑可升级到 myco ${ver(latest)}`, (old.length > 1 ? E`${old.length} computers can upgrade to myco ${ver(latest)}` : E`${old.length} computer can upgrade to myco ${ver(latest)}`))}</span>
        <button type="button" className="mu-bar-link" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? L("收起", "Hide") : L("详情", "Details")}</button>
        {able.length > 0 && (
          <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={!!busy} onClick={() => void go()}>
            {busy ? <><span className="app-spinner" />{L("正在升级…", "Upgrading…")}</> : L(E`全部升级（${able.length} 台）`, E`Upgrade all (${able.length})`)}
          </button>
        )}
        {!busy && (
          <button type="button" className="mu-bar-close" aria-label={L("关闭", "Close")} title={L("关闭：有更新的版本时再提示", "Close: shown again when a newer version is out")} data-testid="upgrade-all-close" onClick={close}><X /></button>
        )}
      </div>
      {open && (
        <ul className="mu-list mu-bar-list">
          {old.map((x) => (
            <li key={`${x.hubId}/${x.m.id}`}>
              <b>{x.m.name}</b> {ver(x.m.myco_version)}
              {busy === x.m.id ? <span className="mu-state"><span className="app-spinner" />{L("升级中…", "Upgrading…")}</span>
                : results[x.m.id] ? <span className="mu-state">{results[x.m.id]}</span>
                : upgradeHow(x.m, x.here) === "none" ? <span className="mu-state">{x.m.online
                  ? L("太旧，还不能从这里升级：在它上面运行一次 myco upgrade", "Too old to upgrade from here: run myco upgrade on it once")
                  : L("不在线：上线后再升级，或在它上面运行 myco upgrade", "Away: upgrade it once it is back, or run myco upgrade on it")}</span> : null}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** A workspace's version, and upgrading it: on this computer, the App does
 *  it; elsewhere, the workspace upgrades itself, and its new version is
 *  waited for. */
export function HubUpgrade({ hubId, version, local, manages, latest, onDone }: {
  hubId?: string; version?: string; local: boolean; manages: boolean; latest: string; onDone?: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState("");
  const [pending, setPending] = useState("");
  const [error, setError] = useState<unknown>(null);
  if (!manages || (!behind(version, latest) && !done && !busy)) return null;
  const tooOld = error instanceof ApiError && error.code === "too_old";
  const go = async () => {
    setBusy(true);
    setError(null);
    setPending("");
    try {
      if (local) {
        const r = await appApi.upgradeMyco();
        setDone(L(E`已升级到 ${ver(r.version)} 并重启`, E`Upgraded to ${ver(r.version)} and restarted`));
      } else if (hubId) {
        const r = await appApi.upgradeHub(hubId);
        // It restarts on its own: wait for the new version to answer.
        const confirmed = await waitForHubVersion(r.to, async () => {
          const hubs = await appApi.hubs();
          return hubs.find((h) => h.id === hubId)?.hub_version;
        });
        if (!confirmed) {
          setPending(L(E`已请求升级，工作区还没换上 ${ver(r.to)}。可能还在下载或重启，稍后刷新看看；一直不变就在服务器上运行：`, E`Upgrade requested, but this workspace has not switched to ${ver(r.to)} yet. It may still be downloading or restarting; refresh later. If it stays unchanged, run this on the server:`));
          return;
        }
        setDone(L(E`已升级到 ${ver(r.to)}`, E`Upgraded to ${ver(r.to)}`));
      }
      onDone?.();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="app-notice mu" data-testid="hub-upgrade" data-hub-id={hubId}>
      <ArrowUpCircle />
      <div>
        <div className="mu-text">{done || L(E`工作区的 myco ${ver(version)} 不是最新（最新 ${ver(latest)}）`, E`The workspace runs myco ${ver(version)}; ${ver(latest)} is out`)}</div>
        {!done && !tooOld && (
          <>
            <div className="mu-note" data-testid={pending ? "hub-upgrade-pending" : undefined}>{pending || L("升级时工作区会重启，大约半分钟连不上，消息不会丢。", "It restarts while upgrading: about half a minute away; no messages are lost.")}</div>
            {pending && <div className="app-command"><code>sudo myco upgrade</code><CopyButton value="sudo myco upgrade" /></div>}
            <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={busy} onClick={() => void go()}>
              {busy ? <><span className="app-spinner" />{L("正在升级，等它重启…", "Upgrading; waiting for it to restart…")}</> : pending ? L("重试", "Retry") : L("升级工作区", "Upgrade the workspace")}
            </button>
          </>
        )}
        {!done && tooOld && (
          <>
            <div className="mu-note">{L("这个工作区的 myco 还不能从 App 里升级：在服务器上运行这一次，以后就能在这里一键升级了：", "This workspace cannot upgrade from the App yet: run this on the server once; after that it upgrades from here:")}</div>
            <div className="app-command"><code>sudo myco upgrade</code><CopyButton value="sudo myco upgrade" /></div>
          </>
        )}
        {!tooOld && <ErrorText error={error} />}
      </div>
    </div>
  );
}

export type { AgentRow };
