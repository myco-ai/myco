import { Check } from "lucide-react";
import { Modal } from "@/app/dialogs";
import { L, E } from "@/lib/i18n";
import { cronText } from "./cron-text";

/**
 * The agent that handles a page's work (myco.handler) and the automations a
 * page proposes (myco.automation.propose). A page never names an agent
 * itself: the person picks one of their own here, and confirms each
 * automation; the hub checks both again (PATCH /v1/pages/{id} handler,
 * POST automations as the person).
 */

export interface PageAgent { name: string; label: string }

// The person's own agents on a workspace, for the picker (set by AppMode
// from the overview).
let agentsOf: (hubId: string) => PageAgent[] = () => [];
export function setPageAgents(f: (hubId: string) => PageAgent[]) {
  agentsOf = f;
}
export function pageAgents(hubId: string): PageAgent[] {
  return agentsOf(hubId);
}

export interface HandlerAsk {
  page: string;
  agents: PageAgent[];
  current: string;
  answer: (agent: string | null) => void;
}

/** "Which agent handles this page?": one of the person's own agents. */
export function HandlerPicker({ ask }: { ask: HandlerAsk | null }) {
  return (
    <Modal open={!!ask} onOpenChange={(o) => { if (!o) ask?.answer(null); }} className="pg-ask"
      title={L(E`哪个会话来处理「${ask?.page || ""}」？`, E`Who handles "${ask?.page || ""}"?`)}
      description={L("这个应用发出的工作（比如新存的链接）会交给它。只能选你自己的会话；可以随时在网页菜单里换。", "Work this app sends (such as new saved links) goes to it. Only your own conversations are listed; change it any time from the page's menu.")}>
      {ask && ask.agents.length > 0 ? (
        <div className="app-list pg-handler-list">
          {ask.agents.map((a) => (
            <button type="button" key={a.name} className="app-row" onClick={() => ask.answer(a.name)}>
              <div className="app-row-main">
                <div className="app-row-title">{a.label}</div>
                {a.label !== a.name && <div className="app-row-sub"><span className="mono txt">{a.name}</span></div>}
              </div>
              {a.name === ask.current && <span className="app-row-icon"><Check aria-label={L("当前", "Current")} /></span>}
            </button>
          ))}
        </div>
      ) : (
        <p className="pg-ask-text">{L("你在这个工作区还没有会话。先新建一个，再回来选。", "You have no conversations in this workspace yet. Add one, then come back to choose.")}</p>
      )}
      <div className="app-modal-actions">
        <button type="button" className="app-btn" onClick={() => ask?.answer(null)}>{L("取消", "Cancel")}</button>
      </div>
    </Modal>
  );
}

export interface AutomationAsk {
  page: string;
  name: string;
  cron: string;
  tz: string;
  task: string;
  to: string;
  answer: (ok: boolean) => void;
}

/** A page proposes an automation; the person makes it in one click. */
export function AutomationProposal({ ask }: { ask: AutomationAsk | null }) {
  return (
    <Modal open={!!ask} onOpenChange={(o) => { if (!o) ask?.answer(false); }} className="pg-ask"
      title={L(E`「${ask?.page || ""}」想建一个自动化`, E`"${ask?.page || ""}" suggests an automation`)}
      description={L(E`按时把下面的任务发给 ${ask?.to || ""}，以你的名义。可以在「自动化」里随时停用或删除。`, E`It sends the task below to ${ask?.to || ""} on this schedule, as you. Turn it off or remove it any time under Automations.`)}>
      {ask && (
        <dl className="pg-proposal">
          <dt>{L("名称", "Name")}</dt><dd>{ask.name}</dd>
          <dt>{L("时间", "When")}</dt><dd>{cronText(ask.cron, ask.tz)}<span className="mono pg-proposal-cron">{ask.cron}{ask.tz ? ` · ${ask.tz}` : ""}</span></dd>
          <dt>{L("任务", "Task")}</dt><dd><blockquote className="pg-ask-text">{ask.task}</blockquote></dd>
        </dl>
      )}
      <div className="app-modal-actions">
        <button type="button" className="app-btn" onClick={() => ask?.answer(false)}>{L("不用了", "Not now")}</button>
        <button type="button" className="app-btn app-btn-primary" onClick={() => ask?.answer(true)}>{L("创建", "Create")}</button>
      </div>
    </Modal>
  );
}

/** What a page proposes, checked: a name, a 5-field cron, a task. */
export function checkProposal(args: Record<string, unknown>): { name: string; cron: string; tz: string; task: string } {
  const name = String(args.name || "").trim().slice(0, 80);
  const cron = String(args.cron || "").trim().replace(/\s+/g, " ");
  const tz = String(args.tz || "").trim();
  const task = String(args.task || "").trim();
  if (!name) throw Object.assign(new Error(L("自动化要有名称", "The automation needs a name")), { code: "invalid_argument" });
  if (!task || task.length > 4000) throw Object.assign(new Error(L("自动化要有任务（最多 4000 字）", "The automation needs a task (at most 4000 characters)")), { code: "invalid_argument" });
  if (cron.split(" ").length !== 5 || !/^[0-9*,\-/ A-Za-z]+$/.test(cron)) throw Object.assign(new Error(L("时间要写成 5 段 cron，比如 30 18 * * *", "The schedule is a 5-field cron, such as 30 18 * * *")), { code: "invalid_argument" });
  if (tz && !/^[A-Za-z_]+(\/[A-Za-z0-9_+-]+)*$/.test(tz)) throw Object.assign(new Error(L("时区写法不对", "Not a time zone")), { code: "invalid_argument" });
  return { name, cron, tz, task };
}
