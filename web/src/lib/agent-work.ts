import type { AgentStatus, Message } from "@/api";

/** The Hub decides whether accepted work is active or merely unfinished.
 * A task's ack alone must not revive an idle/offline/stale agent in the App. */
export function workingTask(st: Pick<AgentStatus, "agent" | "state" | "current" | "stale_tasks">): Message | undefined {
  if (st.state !== "working") return undefined;
  const stale = new Set(st.stale_tasks || []);
  return st.current?.find((m) => m.to === st.agent.name && m.type === "task" && m.status === "acked" && !stale.has(m.id));
}
