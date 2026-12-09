import type { Machine } from "@/api";
import type { MachineSystem } from "@/appapi";
import { CopyButton } from "@/app/copy";
import { OsMark, osLabel } from "@/app/OsMark";
import { size } from "@/app/MachineHealth";
import { L, E } from "@/lib/i18n";
import { timeAgo } from "@/lib/utils";

/** 关于本机: the computer at a glance, as a system's own About window: its
 *  system's mark, its name, then what it is made of, one line each. Only
 *  what the hub and the computer already report; nothing asked of it. */
export function ComputerAbout({ machine: m, system, here, mine, agents, terminals, now }: {
  machine: Machine; system?: MachineSystem | null; here: boolean; mine: boolean; agents: number; terminals: number; now: number;
}) {
  const h = m.machine_health;
  const os = osLabel(m, system);
  const version = system?.version && !os.includes(system.version) ? ` ${system.version}` : "";
  const lines: [string, string, boolean?][] = [
    [L("系统", "System"), `${os}${version}`],
    [L("架构", "Architecture"), m.arch || "—"],
    [L("主机名", "Host name"), m.hostname || "—", true],
    ...(h?.cores ? [[L("处理器", "Processor"), L(E`${h.cores} 核`, E`${h.cores} cores`)] as [string, string]] : []),
    ...(h?.memory_total ? [[L("内存", "Memory"), size(h.memory_total)] as [string, string]] : []),
    [L("myco 版本", "myco version"), m.myco_version ? m.myco_version.replace(/^v?/, "v") : "—", true],
    [L("主人", "Owner"), mine ? (m.owner ? L(E`你（${m.owner}）`, E`You (${m.owner})`) : L("你", "You")) : m.owner || "—"],
    [L("状态", "Status"), m.online ? L("在线", "Online") : m.last_seen_at ? L(E`不在线 · 上次在线 ${timeAgo(m.last_seen_at, now)}`, E`Away · last seen ${timeAgo(m.last_seen_at, now)}`) : L("不在线", "Away")],
    [L("上面运行", "Running on it"), L(E`${agents} 个 agent · ${terminals} 个终端`, E`${agents} agents · ${terminals} terminals`)],
  ];
  const text = [m.name, ...lines.map(([k, v]) => `${k}: ${v}`)].join("\n");
  return (
    <div className="pcab" data-testid="pc-about">
      <div className="pcab-mark"><OsMark machine={m} system={system} /></div>
      <h2 className="pcab-name">{m.name}</h2>
      <p className="pcab-sub">{os}{m.arch ? ` · ${m.arch}` : ""}{here ? ` · ${L("这台电脑", "This computer")}` : ""}</p>
      <dl className="pcab-lines">
        {lines.map(([k, v, mono]) => <div key={k}><dt>{k}</dt><dd className={mono ? "mono" : undefined}>{v}</dd></div>)}
      </dl>
      <div className="pcab-copy"><CopyButton value={text} /></div>
    </div>
  );
}
