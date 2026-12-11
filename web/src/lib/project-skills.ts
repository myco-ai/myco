import type { Agent, Machine, ProjectSkillList } from "@/api";
/** An old receipt is useful only for an active published digest, current owner
 * and exact computer approval. Inventory and same-name native skills do not count. */
export function skillDelivery(a: Agent | undefined, data: ProjectSkillList, machines: Machine[]) {
 const published = data.skills.filter(s => s.state === "published");
 if (!published.length) return { state: "none" as const, provided: 0, total: 0 };
 if (!a?.machine_id) return { state: "computer" as const, provided: 0, total: published.length };
 if (!a?.runtime?.features?.includes("project_skills_v1")) return { state: "upgrade" as const, provided: 0, total: published.length };
 const m = machines.find(m => m.id === a.machine_id);
 const approved = published.filter(s => data.grants?.some(g => g.sha256 === s.sha256 && g.machine === a.machine_id && m?.owner_id === g.owner && !m.owner_unconfirmed));
 const provided = approved.filter(s => data.receipts?.some(r => r.agent === a.name && r.machine === a.machine_id && r.sha256 === s.sha256 && data.grants?.some(g => g.machine === r.machine && g.sha256 === r.sha256 && g.owner === m?.owner_id && g.nonce === r.nonce))).length;
 return { state: approved.length < published.length ? "approval" as const : provided < published.length ? "waiting" as const : "provided" as const, provided, total: published.length };
}

/** Terminals execute command bodies; they never receive a model skill catalog. */
export function isProjectSkillConversation(a?: Agent) {
 if (!a) return true; // Keep the privacy-filtered conversation's row.
 return !["shell","machine","human"].includes(a.kind || "") && !["exec","shell","machine"].includes(a.binding?.harness || "");
}
