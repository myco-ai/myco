import { useEffect, useState } from "react";
import { ShieldCheck } from "lucide-react";
import type { Machine } from "@/api";
import { ApiError, appApi, type RemoteRoute } from "@/appapi";
import { CopyButton } from "@/app/copy";
import { ProblemCard } from "@/app/ProblemCard";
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
 *  click when this App runs on it (here) or reaches it over WSL or SSH (it
 *  runs the confirm there, as the person would), else how to do it on
 *  that computer: its App, or the command in its terminal. */
export function OwnerConfirm({ hubId, machine, owner, onDone, compact, here }: { hubId: string; machine: Machine; owner: string; onDone: () => void; compact?: boolean; here?: boolean }) {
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
    <ProblemCard compact={compact} icon={<ShieldCheck />} testid="owner-confirm" error={error}
      title={L(E`「${machine.name}」还没确认你是它的主人`, E`“${machine.name}” hasn't confirmed you as its owner`)}
      text={L("工作区记着你是主人，但这台电脑自己还没确认过。确认之前，看文件、装 AI、改设置这些只有主人能做的事，它都不接受。",
        "The workspace names you as its owner, but the computer itself hasn't confirmed it. Until it does, it turns down what only its owner may do: looking at its files, installing AIs, changing its settings.")}
      actions={here ? (<>
        <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={busy} onClick={() => void confirm()} data-testid="owner-confirm-run">
          {busy ? L("正在确认…", "Confirming…") : L("确认", "Confirm")}
        </button>
        <span className="problem-hint">{L("你就在这台电脑上，点一下就确认好了", "You're on this computer: one click confirms it")}</span>
      </>) : route ? (<>
        <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={busy} onClick={() => void confirm()} data-testid="owner-confirm-run">
          {busy ? L("正在确认…", "Confirming…") : L("在这台电脑上确认", "Confirm on that computer")}
        </button>
        <span className="problem-hint">{route.via === "wsl" ? L(E`通过 WSL「${route.target}」运行确认命令`, E`Runs the confirm command through WSL “${route.target}”`)
          : L(E`通过 SSH「${route.target}」运行确认命令`, E`Runs the confirm command over SSH “${route.target}”`)}</span>
      </>) : route === null ? <button type="button" className="app-btn app-btn-small" onClick={onDone} data-testid="problem-retry">{L("重试", "Retry")}</button> : undefined}>
      {route === null && !here && (<>
        <p className="problem-text">{L("这一步要在那台电脑上做，别人替不了它：在那台电脑上打开 myco App，到这里点「确认」；或者在它的终端里运行这条命令，再回来点「重试」：",
          "This has to be done on that computer; no one can do it for it. Open the myco App on that computer and press Confirm here, or run this in its terminal, then come back and press Retry:")}</p>
        <div className="app-command"><code>{cmd}</code><CopyButton value={cmd} /></div>
      </>)}
      {log.length > 0 && <pre className="problem-log mono">{log.join("\n")}</pre>}
    </ProblemCard>
  );
}
