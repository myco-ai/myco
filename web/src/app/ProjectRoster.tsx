import { useEffect, useState } from "react";
import { Users } from "lucide-react";
import { appApi, ApiError, isOldHub } from "@/appapi";
import type { AgentRow } from "@/app/types";
import type { QuotaPool, Roster, RosterMember, RosterQuota } from "@/lib/coordination-stats";
import { cliLabel } from "@/app/nodes";
import { effortLabel } from "@/app/RunSettings";
import { quotaAccountText } from "@/app/quota";
import { ErrorText } from "@/app/dialogs";
import { Avatar } from "@/app/persona";
import { cn } from "@/lib/utils";
import { L, E } from "@/lib/i18n";
import { IconBot, IconPerson, IconServer, IconTerminal } from "@/components/icons";

type Load = { key: string; roster: Roster | null; error: unknown; hidden: boolean };

/** A Hub too old to know /v1/roster: the whole block stays out of the page. */
function rosterUnsupported(e: unknown): boolean {
  if (isOldHub(e)) return true;
  return e instanceof ApiError && (e.code === "unsupported" || e.status === 501);
}

function shortAge(sec: number): string {
  if (sec < 60) return L("不到 1 分钟", "under a minute");
  if (sec < 3600) {
    const m = Math.max(1, Math.round(sec / 60));
    return L(E`${m} 分钟`, E`${m} min`);
  }
  if (sec < 48 * 3600) {
    const h = Math.max(1, Math.round(sec / 3600));
    return L(E`${h} 小时`, h === 1 ? "1 hour" : E`${h} hours`);
  }
  const d = Math.max(1, Math.round(sec / 86400));
  return L(E`${d} 天`, d === 1 ? "1 day" : E`${d} days`);
}

function quotaLevel(q: Pick<RosterQuota, "availability" | "remaining">): string {
  if (q.availability === "blocked") return "is-spent";
  if (q.availability === "available") {
    if (q.remaining != null) {
      if (q.remaining < 0.05) return "is-spent";
      if (q.remaining < 0.20) return "is-tight";
    }
    return "";
  }
  if (q.availability === "not_applicable") return "";
  return "is-old";
}

/** What the quota says in a few words. Unknown never reads as full. */
function quotaText(q: RosterQuota | QuotaPool): string {
  if (q.availability === "not_applicable") return L("不适用", "Not applicable");
  if ("visible" in q && !q.visible) return L("看不到（不是你的账号）", "Hidden (not your account)");
  const read = q.age_seconds != null ? L(E`${shortAge(q.age_seconds)}前读取`, E`read ${shortAge(q.age_seconds)} ago`) : "";
  if (q.availability === "blocked") {
    const base = L("已用完", "Used up");
    return read ? `${base} · ${read}` : base;
  }
  if (q.availability === "available") {
    const pct = q.remaining != null ? Math.round(Math.max(0, Math.min(1, q.remaining)) * 100) : null;
    const base = pct != null ? L(E`剩 ${pct}%`, E`${pct}% left`) : L("可用", "Available");
    return read ? `${base} · ${read}` : base;
  }
  if (q.age_seconds != null) {
    const age = shortAge(q.age_seconds);
    return L(E`未知 ${age}`, E`Unknown for ${age}`);
  }
  return L("从未上报", "Never reported");
}

function accessWords(access: string): string {
  if (access === "readonly") return L("只读", "Read-only");
  if (access === "workspace") return L("工作区权限", "Workspace access");
  if (access === "full") return L("完全权限", "Full access");
  return access;
}

function kindBadge(kind: string): string {
  if (kind === "human") return L("人", "Human");
  if (kind === "machine") return L("电脑", "Computer");
  if (kind === "shell") return "Shell";
  return "";
}

function kindIcon(kind: string) {
  if (kind === "human") return IconPerson;
  if (kind === "shell") return IconTerminal;
  if (kind === "machine") return IconServer;
  return IconBot;
}

function RosterRow({ member: m, row, onOpenNode }: {
  member: RosterMember;
  row?: AgentRow;
  onOpenNode: (row: AgentRow) => void;
}) {
  const title = m.display_name || m.name;
  const kind = kindBadge(m.kind);
  const Icon = kindIcon(m.kind);
  const dot = !m.online || m.state === "offline" ? "offline" : m.state === "working" ? "working" : m.state === "pending" ? "pending" : "idle";
  const away = m.away === "stopped" ? L("已停止", "Stopped") : m.away === "updating" ? L("正在更新", "Updating") : m.away || "";
  const status = m.online ? L("在线", "Online") : [L("离开", "Away"), away].filter(Boolean).join(" · ");

  const duties = [m.note?.trim(), m.description?.trim()].filter((x, i, all): x is string => !!x && all.indexOf(x) === i);
  const caps = m.capabilities || [];
  const runtime = [m.cli ? cliLabel(m.cli) || m.cli : "", m.model || "", m.effort ? effortLabel(m.effort) : ""].filter(Boolean).join(" · ");
  const where = m.machine || m.machine_id || m.environment || "";
  const cur = m.access ? accessWords(m.access) : "";
  const max = m.max_access ? accessWords(m.max_access) : "";
  const access = cur && max && m.access !== m.max_access
    ? L(E`${cur}（最多 ${max}）`, E`${cur} (up to ${max})`)
    : cur || (max ? L(E`最多 ${max}`, E`Up to ${max}`) : "");
  const load = L(E`进行中 ${m.in_progress} · 排队中 ${m.queued} · 搁置 ${m.held} · 卡住 ${m.stale} · 未完成 ${m.open_tasks}`,
    E`${m.in_progress} in progress · ${m.queued} queued · ${m.held} on hold · ${m.stale} stuck · ${m.open_tasks} open`);
  const quota = quotaText(m.quota);
  const quotaClass = quotaLevel(m.quota);
  const notApplicable = m.kind === "human";

  return (
    <div className="app-roster-member" data-testid="roster-member" data-member={m.name}>
      <button type="button" className="app-roster-who" disabled={!row} onClick={() => row && onOpenNode(row)}>
        {row ? <Avatar agent={row.st.agent} size={26} state={dot} /> : <span className="app-row-icon"><Icon /></span>}
        <span className="app-row-main">
          <span className="app-row-titleline">
            <span className="app-row-title">{title}</span>
            {m.role === "coordinator" && <span className="app-label group">{L("协调者", "Coordinator")}</span>}
            {kind && <span className="app-label">{kind}</span>}
            {m.group && <span className="app-label">{m.group}</span>}
          </span>
          {m.display_name && m.display_name !== m.name && <span className="app-roster-handle mono">{m.name}</span>}
        </span>
      </button>
      <dl className="app-roster-facts">
        <div className="app-roster-fact" data-field="duty">
          <dt>{L("职责 / 专长", "Role / skills")}</dt>
          <dd>
            {duties.length > 0
              ? duties.join(" · ")
              : caps.length === 0 ? <span className="muted">{L("未填写", "Not filled in")}</span> : null}
            {caps.length > 0 && <span className="app-roster-tags">{caps.map((c) => <span key={c} className="app-label">{c}</span>)}</span>}
          </dd>
        </div>
        <div className="app-roster-fact" data-field="machine">
          <dt>{L("电脑", "Computer")}</dt>
          <dd>{where || <span className="muted">{L("未上报", "Not reported")}</span>}</dd>
        </div>
        <div className="app-roster-fact" data-field="runtime">
          <dt>{L("怎么运行", "How it runs")}</dt>
          <dd>{runtime || <span className="muted">{notApplicable ? L("不适用", "Not applicable") : L("未上报", "Not reported")}</span>}</dd>
        </div>
        <div className="app-roster-fact" data-field="access">
          <dt>{L("可给权限", "Access allowed")}</dt>
          <dd>{access || <span className="muted">{notApplicable ? L("不适用", "Not applicable") : L("未上报", "Not reported")}</span>}</dd>
        </div>
        <div className="app-roster-fact" data-field="status">
          <dt>{L("状态", "Status")}</dt>
          <dd><span className="app-roster-status"><span className={cn("dot", dot)} />{status}</span></dd>
        </div>
        <div className="app-roster-fact" data-field="load">
          <dt>{L("负载", "Load")}</dt>
          <dd>{load}</dd>
        </div>
        <div className="app-roster-fact" data-field="quota">
          <dt>{L("额度", "Quota")}</dt>
          <dd><span className={cn("app-quota-tag", quotaClass)}>{quota}</span></dd>
        </div>
      </dl>
    </div>
  );
}

type RosterGroup = { pool?: QuotaPool; members: RosterMember[] };

function rosterGroups(roster: Roster): RosterGroup[] {
  const pools = new Map(roster.pools.map((p) => [p.id, p]));
  const placed = new Set<string>();
  const groups: RosterGroup[] = [];
  for (const m of roster.members) {
    const id = m.quota.pool;
    const pool = id ? pools.get(id) : undefined;
    if (pool) {
      if (placed.has(pool.id)) continue;
      placed.add(pool.id);
      groups.push({ pool, members: roster.members.filter((x) => x.quota.pool === pool.id) });
    } else {
      groups.push({ members: [m] });
    }
  }
  return groups;
}

/** Project members at a glance: what each does, where and how it runs, what
 *  it may do, whether it is online, its load and quota (GET /v1/roster). */
export function ProjectRoster({ hubId, project, rows, onOpenNode }: {
  hubId: string;
  project: string;
  rows: AgentRow[];
  onOpenNode: (row: AgentRow) => void;
}) {
  const key = `${hubId}\u0000${project}`;
  const [state, setState] = useState<Load>({ key, roster: null, error: null, hidden: false });
  const cur: Load = state.key === key ? state : { key, roster: null, error: null, hidden: false };

  useEffect(() => {
    let off = false;
    const load = (silent: boolean) => appApi.roster(hubId, project).then((roster) => {
      if (!off) setState({ key, roster, error: null, hidden: false });
    }).catch((error) => {
      if (off) return;
      if (rosterUnsupported(error)) {
        setState({ key, roster: null, error: null, hidden: true });
        return;
      }
      setState((prev) => {
        const base = prev.key === key ? prev : { key, roster: null, error: null, hidden: false };
        return !silent || !base.roster ? { ...base, error } : base;
      });
    });
    void load(false);
    const t = window.setInterval(() => { if (document.visibilityState === "visible") void load(true); }, 10000);
    return () => { off = true; window.clearInterval(t); };
  }, [hubId, project, key]);

  if (cur.hidden) return null;
  if (!cur.roster) {
    if (!cur.error) return null;
    return (
      <section className="app-group" data-testid="project-roster">
        <div className="app-group-title"><span className="name">{L("成员一览", "Roster")}</span></div>
        <div className="app-list"><ErrorText error={cur.error} /></div>
      </section>
    );
  }
  const roster = cur.roster;
  const rowOf = (name: string) => rows.find((r) => r.st.agent.name === name);
  const groups = rosterGroups(roster);

  return (
    <section className="app-group" data-testid="project-roster">
      <div className="app-group-title"><span className="name">{L("成员一览", "Roster")}</span></div>
      <div className="app-list app-roster">
        {roster.members.length === 0 && <div className="app-empty-note">{L("还没有成员。", "No members yet.")}</div>}
        {groups.map((g) => g.pool ? (
          <div className="app-roster-pool" key={`pool:${g.pool.id}`} data-testid="roster-pool" data-pool={g.pool.id}>
            <div className="app-roster-pool-head">
              <span className="app-row-icon"><Users /></span>
              <span className="app-row-main">
                <span className="app-row-titleline">
                  <span className="app-row-title">{L("共享额度池", "Shared quota pool")}</span>
                </span>
                {quotaAccountText(g.pool.provider, g.pool.plan) && <span className="app-row-sub">{quotaAccountText(g.pool.provider, g.pool.plan)}</span>}
              </span>
              <span className={cn("app-quota-tag", quotaLevel(g.pool))} data-testid="roster-pool-quota">{quotaText(g.pool)}</span>
            </div>
            <div className="app-small-note app-roster-pool-note">
              {L(E`${g.pool.members.length} 个会话共用同一个账号，剩余额度一起算。`, E`${g.pool.members.length} conversations share one account, so the remaining quota is counted together.`)}
            </div>
            {g.members.map((m) => <RosterRow key={m.name} member={m} row={rowOf(m.name)} onOpenNode={onOpenNode} />)}
          </div>
        ) : <RosterRow key={g.members[0].name} member={g.members[0]} row={rowOf(g.members[0].name)} onOpenNode={onOpenNode} />)}
      </div>
      <div className="app-small-note">{L("未知的额度不会显示成满额；共用同一个账号的会话归在一起。", "Unknown quota is never shown as full; conversations on one account are grouped together.")}</div>
    </section>
  );
}
