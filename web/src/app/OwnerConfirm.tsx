import { useEffect, useState } from "react";
import { ShieldCheck } from "lucide-react";
import type { Machine } from "@/api";
import { ApiError, appApi, type RemoteRoute } from "@/appapi";
import { CopyButton } from "@/app/copy";
import { ErrorText } from "@/app/dialogs";
import { E, L } from "@/lib/i18n";

const CONFIRM = /myco machine owner confirm --owner (mem_[A-Za-z0-9_]+)/;

/** The owner a refusal asks that computer to confirm (its member id), when
 *  the refusal is "this computer has not confirmed you as its owner": the
 *  computer's own check, or the workspace's for an owner an administrator
 *  assigned. Both name the command to run there. */
export function ownerToConfirm(e: unknown): string | null {
  if (!(e instanceof ApiError) || e.code !== "permission_denied") return null;
  const m = CONFIRM.exec(`${e.message} ${e.suggestion ?? ""}`);
  return m ? m[1] : null;
}

/** Says the computer has not confirmed its owner yet and how to: in one
 *  click when this App reaches it over WSL or SSH (it runs the confirm
 *  there, as the person would), else the command to run there. */
export function OwnerConfirm({ hubId, machine, owner, onDone }: { hubId: string; machine: Machine; owner: string; onDone: () => void }) {
  const [route, setRoute] = useState<RemoteRoute | null | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [log, setLog] = useState<string[]>([]);
  useEffect(() => {
    let off = false;
    appApi.machineReach(hubId, machine.id).then((r) => { if (!off) setRoute(r.route); }, () => { if (!off) setRoute(null); });
    return () => { off = true; };
  }, [hubId, machine.id]);
  const cmd = `myco machine owner confirm --owner ${owner}`;
  const confirm = async () => {
    setBusy(true); setError(null); setLog([]);
    try {
      const r = await appApi.fixMachine(hubId, machine.id, "confirm-owner", owner);
      if (r.ok) { onDone(); return; }
      setLog(r.log.slice(-4));
    } catch (e) { setError(e); }
    finally { setBusy(false); }
  };
  return (
    <div className="app-notice owner-confirm" data-testid="owner-confirm">
      <ShieldCheck />
      <div>
        <b>{L(E`「${machine.name}」还没确认你是它的主人`, E`“${machine.name}” hasn't confirmed you as its owner`)}</b>
        <p>{L("工作区记着你是主人，但这台电脑自己还没确认过。确认之前，看文件、装 AI、改设置这些只有主人能做的事，它都不接受。",
          "The workspace names you as its owner, but the computer itself hasn't confirmed it. Until it does, it turns down what only its owner may do: looking at its files, installing AIs, changing its settings.")}</p>
        {route ? (
          <div className="owner-confirm-act">
            <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={busy} onClick={() => void confirm()} data-testid="owner-confirm-run">
              {busy ? L("正在确认…", "Confirming…") : L("在这台电脑上确认", "Confirm on that computer")}
            </button>
            <span>{route.via === "wsl" ? L(E`通过 WSL「${route.target}」运行确认命令`, E`Runs the confirm command through WSL “${route.target}”`)
              : L(E`通过 SSH「${route.target}」运行确认命令`, E`Runs the confirm command over SSH “${route.target}”`)}</span>
          </div>
        ) : route === null ? (
          <>
            <p>{L("在那台电脑上运行这条命令，再回来点「重试」：", "Run this on that computer, then come back and press Retry:")}</p>
            <div className="app-command"><code>{cmd}</code><CopyButton value={cmd} /></div>
            <div className="owner-confirm-act"><button type="button" className="app-btn app-btn-small" onClick={onDone}>{L("重试", "Retry")}</button></div>
          </>
        ) : null}
        {log.length > 0 && <pre className="owner-confirm-log mono">{log.join("\n")}</pre>}
        <ErrorText error={error} />
      </div>
    </div>
  );
}
