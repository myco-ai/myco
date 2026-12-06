import { useEffect, useState } from "react";
import { FolderPlus, X } from "lucide-react";
import type { Machine } from "@/api";
import { ApiError, appApi, type LocalState, type MachineInfo, type RemoteRoute } from "@/appapi";
import type { AgentRow } from "@/app/types";
import { thisComputerId } from "@/app/nodes";
import { forgetMachineInfo } from "@/app/machineInfoCache";
import { ErrorText, Modal } from "@/app/dialogs";
import { L, E } from "@/lib/i18n";
import { ownsMachineFolders } from "@/lib/machine-dirs";
import { upgradeComputer } from "@/app/MycoUpgrade";

/**
 * The folders agents may start in on a computer (spawn.dirs in its
 * machine.yaml). Only its owner can expand this scope through the App,
 * locally, over SSH/WSL, or through the authenticated machine connection.
 * A change applies to the next agent started there; nothing restarts.
 */
export function MachineDirs({ hubId, hub, machine, info, onChanged, prefill }: {
  hubId: string; hub: AgentRow["hub"]; machine: Machine; info: MachineInfo;
  onChanged: (dirs: string[]) => void;
  /** a folder to offer (the one an agent was refused) */
  prefill?: string;
}) {
  const [local, setLocal] = useState<LocalState | null>(null);
  const [route, setRoute] = useState<RemoteRoute | null | undefined>(undefined);
  const [adding, setAdding] = useState(prefill || "");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<unknown>(null);
  const [said, setSaid] = useState("");
  useEffect(() => {
    let off = false;
    appApi.local().then((l) => { if (!off) setLocal(l); }).catch(() => {});
    appApi.machineReach(hubId, machine.id).then((r) => { if (!off) setRoute(r.route); }, () => { if (!off) setRoute(null); });
    return () => { off = true; };
  }, [hubId, machine.id]);
  useEffect(() => { if (prefill) setAdding(prefill); }, [prefill]);
  const here = !!local && thisComputerId(hub, local) === machine.id;
  const owns = ownsMachineFolders(hub.me, machine.owner_id);
  const can = owns && (here || !!route);
  const dirs = info.dirs;


  const change = async (c: { add?: string[]; remove?: string[] }) => {
    setBusy(c.add ? "add" : (c.remove || [])[0] || "x"); setError(null); setSaid("");
    try {
      const r = await appApi.setMachineDirs(hubId, machine.id, { ...c, here });
      forgetMachineInfo(hubId, machine.id);
      onChanged(r.dirs);
      if (r.already_allowed?.length) setSaid(L(E`${r.already_allowed.join("、")} 本来就在允许的文件夹里。`, E`${r.already_allowed.join(", ")} was allowed already.`));
      if (c.add) setAdding("");
    } catch (e) { setError(e); } finally { setBusy(""); }
  };
  const value = adding.trim();

  return (
    <div className="mdirs" data-testid="machine-dirs">
      <div className="mdirs-list">
        {dirs.map((d) => (
          <span key={d} className="pcd-chip mono mdirs-chip">
            {d === "~" ? L("~（整个用户目录）", "~ (all of home)") : d}
            {can && dirs.length > 1 && (
              <button type="button" className="mdirs-x" disabled={!!busy} aria-label={L(E`不再允许 ${d}`, E`Stop allowing ${d}`)} title={L("不再允许", "Stop allowing")}
                onClick={() => void change({ remove: [d] })}><X /></button>
            )}
          </span>
        ))}
      </div>
      {owns ? (
        <form className="mdirs-add" onSubmit={(e) => { e.preventDefault(); if (value) void change({ add: [value] }); }}>
          <input className="app-input mono" value={adding} onChange={(e) => setAdding(e.target.value)} disabled={!!busy || !local}
            placeholder={L("再允许一个文件夹，比如 ~/code/acme", "Allow another folder, e.g. ~/code/acme")} aria-label={L("要允许的文件夹", "Folder to allow")} spellCheck={false} />
          <button type="submit" className="app-btn" disabled={!value || !!busy || !local}><FolderPlus />{busy === "add" ? L("正在改…", "Saving…") : L("允许", "Allow")}</button>
        </form>
      ) : <span className="app-small-note">{L("只有这台电脑的主人能允许", "Only this computer's owner can allow folders")}</span>}
      <ErrorText error={error} />
      <p className="app-small-note mdirs-note">
        {said ? `${said} ` : ""}{L("新的允许范围立即生效，不用重启。", "The new allowed scope takes effect immediately, without restarting.")}
      </p>
    </div>
  );
}

/** Confirm an exact folder, then allow it through the App's available
 * transport. Only the computer's owner can expand its scope. */
export function AllowFolder({ hubId, hub, machine, dir, onAllowed, buttonLabel, disabled }: {
  hubId: string; hub: AgentRow["hub"]; machine: Machine; dir: string;
  onAllowed: (dirs: string[]) => void | Promise<void>;
  buttonLabel?: string; disabled?: boolean;
}) {
  const [local, setLocal] = useState<LocalState | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [confirm, setConfirm] = useState(false);
  const [upgrading, setUpgrading] = useState(false);
  const [upgradeNote, setUpgradeNote] = useState("");
  useEffect(() => { let off = false; appApi.local().then(l => { if (!off) setLocal(l); }).catch(() => {}); return () => { off = true; }; }, [hubId, machine.id]);
  const owns = ownsMachineFolders(hub.me, machine.owner_id);
  const here = !!local && thisComputerId(hub, local) === machine.id;
  const code = error instanceof ApiError ? error.code : "";
  const unknownOwner = !!hub.me?.admin && !hub.me.member && !hub.me.effective_member_id && !!machine.owner_id;
  const denied = (!owns && !unknownOwner) || code === "permission_denied";
  const old = code === "too_old";
  const oldHub = code === "hub_too_old" || unknownOwner;
  const allow = async () => {
    setBusy(true); setError(null);
    try {
      const r = await appApi.setMachineDirs(hubId, machine.id, { add: [dir], here });
      forgetMachineInfo(hubId, machine.id);
      setConfirm(false);
      await onAllowed(r.dirs);
    } catch (e) { setError(e); setConfirm(false); } finally { setBusy(false); }
  };
  const upgrade = async () => {
    setUpgrading(true);
    try { setUpgradeNote(await upgradeComputer(hubId, machine, here)); setConfirm(false); }
    catch (e) { setError(e); } finally { setUpgrading(false); }
  };
  if (denied) return <button type="button" className="app-btn app-btn-small" disabled data-testid="allow-folder-owner">{L("只有这台电脑的主人能允许", "Only this computer's owner can allow folders")}</button>;
  return <span className="mdirs-allow">
    {oldHub ? <button type="button" className="app-btn app-btn-small" title={L("先升级工作区，再允许文件夹。", "Upgrade the workspace before allowing folders.")}
      onClick={() => window.dispatchEvent(new CustomEvent("myco-open-settings", { detail: { section: "hubs" } }))}>{L("工作区设置", "Workspace settings")}</button>
    : upgradeNote ? <button type="button" className="app-btn app-btn-small" title={upgradeNote} onClick={() => { setError(null); setUpgradeNote(""); }}>{L("再试一次", "Try again")}</button>
    : <button type="button" className="app-btn app-btn-small" disabled={busy || upgrading || disabled || !local} title={dir} data-testid={old ? "allow-folder-upgrade" : "allow-folder"} onClick={() => setConfirm(true)}>
      <FolderPlus />{busy ? L("正在允许…", "Allowing…") : old ? L("升级", "Upgrade") : buttonLabel || L("允许这个文件夹", "Allow this folder")}
    </button>}
    {!old && !oldHub && <ErrorText error={error} />}
    <Modal open={confirm} onOpenChange={open => { if (!busy && !upgrading) setConfirm(open); }} title={old ? L("升级这台电脑？", "Upgrade this computer?") : L("允许 agent 在这个文件夹开工？", "Allow agents to work in this folder?")} className="app-confirm">
      <p className="mono mdirs-confirm-path">{dir}</p>
      <p>{old ? L("升级会重启它上面的 myco 后台，正在跑的任务会中断。", "Upgrading restarts myco there; tasks running on it are cut short.")
        : L(E`会把这个文件夹加入「${machine.name}」允许 agent 开工的范围，立即生效。`, E`This adds the folder to where “${machine.name}” allows agents to work, effective immediately.`)}</p>
      <div className="app-modal-actions">
        <button type="button" className="app-btn" disabled={busy || upgrading} onClick={() => setConfirm(false)}>{L("取消", "Cancel")}</button>
        <button type="button" className="app-btn app-btn-primary" disabled={busy || upgrading} data-testid="confirm-allow-folder" onClick={() => void (old ? upgrade() : allow())}>{upgrading ? L("正在升级…", "Upgrading…") : busy ? L("正在允许…", "Allowing…") : old ? L("升级", "Upgrade") : buttonLabel || L("允许", "Allow")}</button>
      </div>
    </Modal>
  </span>;
}
