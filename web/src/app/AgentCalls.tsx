import { useEffect, useRef, useState } from "react";
import { Phone } from "lucide-react";
import { appApi, type HubOverview } from "@/appapi";
import type { AgentCall, CallGrant, CallPolicy } from "@/lib/calls";
import { L } from "@/lib/i18n";
import { Modal, ErrorText } from "@/app/dialogs";
import { endCall, startCall, useVoiceCall, useVoiceReady } from "@/app/VoiceBar";

const eventLabel = (e: AgentCall["event"]) => e === "question" ? L("有问题等你回答", "A question needs your answer") : e === "task_failed" ? L("任务失败", "Task failed") : L("任务更新", "Task update");

/** One poll per workspace, no overlapping requests or automatic redials. The
 * Hub owns expiration, consent, quiet hours, quota and device claims. */
export function IncomingCalls({ hubs }: { hubs: { id: string; name: string; agents?: Record<string,string> }[] }) {
  const ready = useVoiceReady();
  const voice = useVoiceCall();
  const voiceRef = useRef(voice); voiceRef.current = voice;
  const settled = useRef(new Set<string>());
  const [calls, setCalls] = useState<{ hub: string; call: AgentCall }[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const key = hubs.map(h => h.id).join(",");
  useEffect(() => {
    let stopped = false; let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      const out: { hub: string; call: AgentCall }[] = [];
      for (const h of hubs) {
        if (stopped) return;
        try {
          const current = voiceRef.current.call;
          const available = !!ready?.available && !!ready.ready && (!current || !!current.incomingId);
          const r = await appApi.callPresence(h.id, available);
          if (stopped) return;
          if (current?.incomingId && current.hubId === h.id && !r.calls.some(c => c.id === current.incomingId && c.state === "connected")) endCall();
          for (let call of r.calls) {
            if (call.state === "connected" && !voiceRef.current.call) {
              const v = await appApi.voice();
              if (!stopped && !voiceRef.current.call && v.session.on && v.session.call_id === call.id && v.session.hub_id === h.id) {
                startCall({ hubId:h.id,agent:call.agent,agentName:call.agent,incomingId:call.id,taskId:call.task_id,resume:true,startedAt:Date.parse(call.connected_at || "") || Date.now() });
              }
            }

            if (call.state === "requested" && !call.needs_approval && available && !voiceRef.current.call) {
              try { call = await appApi.callAction(h.id, call.id, "ring"); }
              catch { continue; } // Reconcile an uncertain ring response on the next poll.
            }
            if (call.state === "ringing" && !call.needs_approval) out.push({ hub: h.id, call });
          }
        } catch { /* Old/offline hubs have no call channel. Ordinary notices remain. */ }
      }
      if (!stopped) { setCalls(out.filter(x => !settled.current.has(`${x.hub}:${x.call.id}`) && voiceRef.current.call?.incomingId !== x.call.id)); timer = setTimeout(() => void poll(), 5000); }
    };
    void poll();
    return () => { stopped = true; clearTimeout(timer); };
    // Workspace objects change with overview polls, their identities do not.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, ready?.available, ready?.ready]);
  const first = calls[0];
  useEffect(() => { setError(null); }, [first?.call.id]);
  if (!first) return null;
  const c = first.call;
  const callerName = hubs.find(h => h.id === first.hub)?.agents?.[c.agent] || c.agent;
  const act = async (action: string) => {
    setBusy(true); setError(null);
    try {
      const changed = await appApi.callAction(first.hub, c.id, action);
      if (changed.state !== "requested" && changed.state !== "ringing") settled.current.add(`${first.hub}:${c.id}`);
      if (action === "accept" && changed.state === "connected") {
        startCall({ hubId: first.hub, agent: c.agent, agentName: callerName, incomingId: c.id, taskId: c.task_id });
        window.dispatchEvent(new CustomEvent("myco-voice-open", { detail: { hubId: first.hub, agent: c.agent, taskId: c.task_id } }));
      }
      setCalls(old => old.filter(x => x.call.id !== c.id));
    } catch (e) { setError(e); }
    finally { setBusy(false); }
  };
  return <Modal open onOpenChange={open => { if (!open && !busy) void act("reject"); }} title={L("Agent 来电", "Incoming agent call")}>
    <p><Phone size={16} aria-hidden /> {callerName} · {hubs.find(h => h.id === first.hub)?.name}</p>
    <p>{c.reason}</p><p className="app-small-note">{eventLabel(c.event)}</p>
    <p className="app-small-note">{L("通话可以讨论问题；决定和操作请回到 App 确认。", "Discuss it on the call; confirm decisions and actions in the App.")}</p>
    <p className="app-small-note">{L("通话答复会记入原任务的咨询记录。", "Spoken replies are saved as consultation notes in the original task.")}</p>
    {error !== null && <ErrorText error={error} />}
    <div className="app-modal-actions">
      <button className="app-btn" disabled={busy} onClick={() => void act("reject")}>{L("拒接", "Decline")}</button>
      <button className="app-btn app-btn-primary" disabled={busy || !ready?.available || !ready.ready} onClick={() => void act("accept")}>{L("接听", "Answer")}</button>
    </div>
  </Modal>;
}

const hhmm = (n: number) => `${String(Math.floor(n / 60)).padStart(2, "0")}:${String(n % 60).padStart(2, "0")}`;
const minutes = (s: string) => { const [h, m] = s.split(":").map(Number); return h * 60 + m; };
export function AgentCallSettings({ hub }: { hub: HubOverview }) {
  const [policy, setPolicy] = useState<CallPolicy | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [agent, setAgent] = useState("");
  const [event, setEvent] = useState<AgentCall["event"]>("question");
  const [urgent, setUrgent] = useState(false);
  const [bypass, setBypass] = useState(false);
  useEffect(() => { let off = false; setPolicy(null); setError(null); appApi.callPolicy(hub.id).then(p => { if (!off) setPolicy({ ...p, grants: p.grants || [], zone: p.zone || Intl.DateTimeFormat().resolvedOptions().timeZone }); }, e => { if (!off) setError(e); }); return () => { off = true; }; }, [hub.id]);
  const save = async (p: CallPolicy) => {
    setBusy(true); setError(null);
    try { setPolicy(await appApi.setCallPolicy(hub.id, p)); }
    catch (e) { setError(e); }
    finally { setBusy(false); }
  };
  const me = hub.me?.effective_member_id || hub.me?.member?.id;
  const agents = (hub.overview?.agents || []).filter(a => a.agent.owner_id === me).map(a => a.agent);
  const add = () => {
    if (!policy || !agent) return;
    const grant: CallGrant = { channel: "app_call", agent, agent_id: "", event, urgent, bypass_quiet: urgent && bypass };
    void save({ ...policy, grants: [...policy.grants.filter(g => g.agent !== agent || g.event !== event), grant] });
  };
  return <section className="app-setting-card agent-call-settings" data-testid="agent-call-settings" data-hub={hub.id}>
    <h3>{L("App 来电", "App calls")} · {hub.name}</h3>
    <p className="app-small-note">{L("默认关闭。每天最多 3 通，同一件事 30 分钟一次，拒接后不自动重拨。真电话渠道尚未配置。", "Off by default. Up to 3 calls a day, once per event in 30 minutes, with no automatic redial after a decline. Phone service is not configured.")}</p>
    <p className="app-small-note">{L("通话答复会记入原任务的咨询记录。", "Spoken replies are saved as consultation notes in the original task.")}</p>
    {error !== null && <ErrorText error={error} />}
    {!policy && error === null && <p className="app-small-note">{L("正在读取…", "Loading…")}</p>}
    {policy && <>
      <div className="app-setting-line"><div className="app-setting-line-text"><b>{L("允许 agent 给我打电话", "Let agents call me")}</b></div>
        <button type="button" role="switch" aria-checked={policy.enabled} aria-label={L("允许 agent 给我打电话", "Let agents call me")} disabled={busy} className={`app-switch ${policy.enabled ? "is-on" : ""}`} onClick={() => void save({ ...policy, enabled: !policy.enabled })}><span className="app-switch-knob" /></button>
      </div>
      <div className="app-call-times"><label className="app-field-label">{L("免打扰", "Quiet hours")} <input className="app-input" type="time" aria-label={L("开始时间", "Start time")} value={hhmm(policy.quiet_from)} onChange={e => { if (e.target.value) setPolicy({ ...policy, quiet_from: minutes(e.target.value) }); }} /></label><label className="app-field-label">– <input className="app-input" type="time" aria-label={L("结束时间", "End time")} value={hhmm(policy.quiet_to)} onChange={e => { if (e.target.value) setPolicy({ ...policy, quiet_to: minutes(e.target.value) }); }} /></label></div>
      <label className="app-field-label">{L("时区", "Time zone")}<input className="app-input" value={policy.zone} onChange={e => setPolicy({ ...policy, zone: e.target.value })} /></label>
      <button className="app-btn app-btn-small" disabled={busy} onClick={() => void save(policy)}>{L("保存免打扰", "Save quiet hours")}</button>
      {Array.isArray(policy.quiet_editors) && <div data-testid="call-quiet-editors">
        <h4>{L("免打扰管理权限", "Quiet-hours management")}</h4>
        <p className="app-small-note">{L("选中的 agent 只能修改免打扰时段，不能修改时区、每日上限或紧急来电权限。", "Selected agents may change quiet hours only, not the time zone, daily limits or urgent call permissions.")}</p>
        {agents.map(a => <label className="app-check-line" key={a.id}><input type="checkbox" disabled={busy} checked={!!policy.quiet_editors?.some(e => e.agent_id === a.id)} onChange={e => void save({ ...policy, quiet_editors: e.target.checked ? [...(policy.quiet_editors || []).filter(x => x.agent_id !== a.id), { agent: a.name, agent_id: a.id }] : (policy.quiet_editors || []).filter(x => x.agent_id !== a.id) })} /> {a.display_name || a.name}</label>)}
        {(policy.quiet_editors || []).filter(e => !agents.some(a => a.id === e.agent_id)).map(editor => <div className="app-setting-line" key={editor.agent_id}><span>{editor.agent}</span><button className="app-btn app-btn-small" disabled={busy} onClick={() => void save({ ...policy, quiet_editors: (policy.quiet_editors || []).filter(x => x !== editor) })}>{L("撤销", "Revoke")}</button></div>)}
      </div>}
      <h4>{L("紧急来电权限", "Urgent call permissions")}</h4>
      <p className="app-small-note">{L("开启后，你的 agent 可直接来电。紧急和免打扰例外仍由你单独授权。", "Once enabled, your agents can call directly. Urgent calls and quiet-hours overrides still need your separate permission.")}</p>
      {policy.grants.filter(g => g.urgent).length === 0 && <p className="app-small-note">{L("还没有预授权", "No preapproved calls yet")}</p>}
      {policy.grants.filter(g => g.urgent).map(g => <div className="app-setting-line" key={`${g.agent_id}:${g.event}`}><span>{g.agent} · {eventLabel(g.event)}{g.urgent ? ` · ${L("紧急", "Urgent")}` : ""}{g.bypass_quiet ? ` · ${L("越过免打扰", "Override quiet hours")}` : ""}</span><button className="app-btn app-btn-small" disabled={busy} onClick={() => void save({ ...policy, grants: policy.grants.filter(x => x !== g) })}>{L("撤销", "Revoke")}</button></div>)}
      <label className="app-field-label">Agent<select className="app-select-field" value={agent} onChange={e => setAgent(e.target.value)}><option value="">{L("选择 agent", "Choose an agent")}</option>{agents.map(a => <option value={a.name} key={a.id}>{a.display_name || a.name}</option>)}</select></label>
      <label className="app-field-label">{L("事件", "Event")}<select className="app-select-field" value={event} onChange={e => setEvent(e.target.value as AgentCall["event"])}>{(["question", "task_failed", "task_update"] as const).map(e => <option value={e} key={e}>{eventLabel(e)}</option>)}</select></label>
      <label className="app-check-line"><input type="checkbox" checked={urgent} onChange={e => { setUrgent(e.target.checked); setBypass(false); }} /> {L("允许紧急来电", "Allow urgent calls")}</label>
      {urgent && <label className="app-check-line"><input type="checkbox" checked={bypass} onChange={e => setBypass(e.target.checked)} /> {L("紧急时允许越过免打扰", "Allow urgent calls during quiet hours")}</label>}
      <button className="app-btn" disabled={busy || !agent || !urgent} onClick={add}>{L("授权紧急来电", "Authorize urgent calls")}</button>
    </>}
  </section>;
}
