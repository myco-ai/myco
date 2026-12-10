import { useEffect, useRef } from "react";
import { AlertTriangle, ArrowUpCircle, FolderX, Lock, PlugZap, WifiOff } from "lucide-react";
import type { Machine } from "@/api";
import { ApiError, isTransient } from "@/appapi";
import { FolderUpgrade, upgradeHow } from "@/app/MycoUpgrade";
import { CopyButton } from "@/app/copy";
import { OwnerConfirm, ownerToConfirm } from "@/app/OwnerConfirm";
import { ProblemCard } from "@/app/ProblemCard";
import { cn } from "@/lib/utils";
import { E, L } from "@/lib/i18n";

/** Where a computer-page request failed, and what the page can do about it. */
export type ProblemPlace = {
  hubId: string; machine: Machine;
  /** the machine is the computer this App runs on */
  here?: boolean;
  /** the viewer owns it (may upgrade it); manages the workspace (may upgrade that) */
  owns?: boolean; managesHub?: boolean;
  /** what was asked: says what an upgrade brings back */
  what: "files" | "ais" | "install" | "settings" | "log";
  retry: () => void;
  /** back to a folder the computer shows (Files) */
  home?: { label: string; go: () => void };
  compact?: boolean;
};

const BRINGS: Record<ProblemPlace["what"], () => string> = {
  files: () => L("升级以后就能在这里看它的文件。", "Once it is upgraded, its files show here."),
  ais: () => L("升级以后就能看到它装了哪些 AI，也能一键安装。", "Once it is upgraded, its AIs show here and can be installed in one click."),
  install: () => L("升级以后就能从这里一键安装。", "Once it is upgraded, you can install from here in one click."),
  settings: () => L("升级以后就能在这里看到和修改。", "Once it is upgraded, you can see and change this here."),
  log: () => L("升级以后就能在这里看它的运行日志。", "Once it is upgraded, its runner log shows here."),
};

/** The upgrade that gets past "too old": the App's own, done in place; when
 *  it is done the request is asked again. */
function UpgradeAction({ kind, place }: { kind: "hub" | "machine"; place: ProblemPlace }) {
  const life = useRef<AbortController | null>(null);
  if (!life.current) life.current = new AbortController();
  useEffect(() => () => life.current?.abort(), []);
  return <FolderUpgrade kind={kind} hubId={place.hubId} machine={place.machine} here={!!place.here} primary
    version={kind === "machine" ? place.machine.myco_version : undefined}
    manages={kind === "hub" ? !!place.managesHub : !!place.owns} signal={life.current.signal}
    onReady={async () => { place.retry(); }} />;
}

const retryButton = (place: ProblemPlace, primary = false) => (
  <button type="button" className={cn("app-btn app-btn-small", primary && "app-btn-primary")} onClick={place.retry} data-testid="problem-retry">{L("重试", "Retry")}</button>
);

/** The card for an error on a computer's page: the owner to confirm, an old
 *  myco there or an old workspace (upgrade in place), a computer that did
 *  not answer, a folder it does not show, someone else's computer, a
 *  workspace that cannot be reached; anything else in plain words, with
 *  its raw text under 详细信息. */
export function ComputerProblem({ error, place }: { error: unknown; place: ProblemPlace }) {
  const { machine, compact } = place;
  const owner = ownerToConfirm(error);
  if (owner) return <OwnerConfirm hubId={place.hubId} machine={machine} owner={owner} onDone={place.retry} compact={compact} here={place.here} />;
  const e = error instanceof ApiError ? error : null;
  const code = e?.code || "";
  const msg = e?.message || (error instanceof Error ? error.message : "");
  if (code === "too_old" || code === "hub_too_old") {
    const hub = code === "hub_too_old";
    // A myco too old to be upgraded from here (it takes no requests from
    // the workspace): upgraded once on that computer, then from here.
    const byHand = !hub && upgradeHow(machine, !!place.here) === "none";
    return <ProblemCard compact={compact} error={error} icon={<ArrowUpCircle />} testid={hub ? "problem-hub-too-old" : "problem-too-old"}
      title={hub ? L("工作区的 myco 太旧了", "The workspace's myco is too old") : L(E`「${machine.name}」上的 myco 太旧了`, E`The myco on “${machine.name}” is too old`)}
      text={BRINGS[place.what]()}
      actions={byHand ? retryButton(place) : <UpgradeAction kind={hub ? "hub" : "machine"} place={place} />}>
      {byHand && (<>
        <p className="problem-text">{L("它太旧了，还不能从这里升级。在那台电脑上运行一次这条命令，再点「重试」；以后就能在这里一键升级：",
          "It is too old to be upgraded from here. Run this once on that computer, then press Retry; after that it upgrades from here in one click:")}</p>
        <div className="app-command"><code>myco upgrade</code><CopyButton value="myco upgrade" /></div>
      </>)}
    </ProblemCard>;
  }
  if (!machine.online || /did not answer|not answer in time|is offline|is away/i.test(msg)) {
    return <ProblemCard compact={compact} error={machine.online ? error : undefined} icon={<WifiOff />} testid="problem-offline"
      title={machine.online ? L("这台电脑没有回应", "This computer did not answer") : L("这台电脑不在线", "This computer is away")}
      text={L("它可能关机、睡眠或断网了。打开它、确认 myco 在运行，再点「重试」；一直这样的话，到「检查和修复」看看。",
        "It may be off, asleep or offline. Wake it, make sure myco runs there, then press Retry; if it keeps happening, look in Check and fix.")}
      actions={retryButton(place, true)} />;
  }
  if (isTransient(error)) {
    return <ProblemCard compact={compact} error={error} icon={<PlugZap />} testid="problem-unreachable"
      title={L("暂时连不上工作区", "Can't reach the workspace right now")}
      text={L("工作区没连上或响应太慢。等一下再试；一直这样的话，看看左下角工作区连没连上。", "The workspace is not connected or is answering slowly. Try again in a moment; if it keeps happening, check that the workspace shows as connected (bottom left).")}
      actions={retryButton(place, true)} />;
  }
  if (code === "permission_denied") {
    return <ProblemCard compact={compact} tone="info" error={error} icon={<Lock />} testid="problem-not-owner"
      title={L("只有这台电脑的主人能做这件事", "Only this computer's owner can do this")}
      text={machine.owner ? L(E`它的主人是 ${machine.owner}。看文件、装 AI、改设置这些，请主人来做。`, E`Its owner is ${machine.owner}. Looking at its files, installing AIs and changing its settings are theirs to do.`)
        : L("看文件、装 AI、改设置这些，只有它的主人能做。", "Looking at its files, installing AIs and changing its settings are its owner's to do.")} />;
  }
  if (code === "invalid_argument" && place.home && /outside the folders|credentials directory|does not exist/i.test(msg)) {
    const creds = /credentials directory/i.test(msg);
    const gone = /does not exist/i.test(msg);
    return <ProblemCard compact={compact} tone="info" error={error} icon={<FolderX />} testid="problem-folder"
      title={gone ? L("找不到这个位置", "This place isn't there") : creds ? L("这个文件夹不会显示", "This folder is never shown") : L("这里不在它允许看的文件夹里", "This is outside the folders it shows")}
      text={gone ? L("它可能被移走或删掉了。", "It may have been moved or deleted.")
        : creds ? L("放密钥、凭据的文件夹（~/.ssh、~/.aws 这类）永远不显示。", "Folders that hold keys and credentials (~/.ssh, ~/.aws and the like) are never shown.")
        : L("只能看允许 agent 开工的那些文件夹，可以在「权限」里加。", "Only the folders agents may start in are shown; add more under Access.")}
      actions={<button type="button" className="app-btn app-btn-small app-btn-primary" onClick={place.home.go}>{L(E`回到 ${place.home.label}`, E`Back to ${place.home.label}`)}</button>} />;
  }
  return <ProblemCard compact={compact} tone="bad" error={error} icon={<AlertTriangle />} testid="problem-other"
    title={place.what === "install" ? L("没能开始安装", "The install did not start") : place.what === "files" ? L("没能打开", "Couldn't open this") : L("没能问到它", "Couldn't get an answer from it")}
    text={L("那台电脑或工作区回了一个没预料到的错误。点「重试」再来一次；还不行的话，「详细信息」里有原话，可以复制给 agent 帮忙看。",
      "That computer or the workspace answered with an unexpected error. Press Retry to try again; if it persists, Details has its exact words to copy for an agent to look at.")}
    actions={retryButton(place, true)} />;
}
