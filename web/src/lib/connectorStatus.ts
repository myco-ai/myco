import type { Machine } from "../api";
import type { ManagedMcpServer, McpStatus } from "./managedMcp";

export interface ConnectorComputer { machine: Machine; status: McpStatus; local: boolean; canOperate: boolean }
const priority: Record<McpStatus, number> = { expired: 4, needs_sign_in: 3, needs_key: 3, unreachable: 2, ok: 1 };

export function summarizeConnector(server: ManagedMcpServer, computers: ConnectorComputer[]) {
  const connected = computers.filter((c) => c.machine.online && c.canOperate && c.status === "ok");
  if (server.enabled === false) return { status: "disabled" as const, connected };
  const available = computers.filter((c) => c.machine.online && c.canOperate)
    .sort((a, b) => priority[b.status] - priority[a.status] || Number(b.local) - Number(a.local));
  if (!available.length) return { status: computers.some((c) => c.machine.online) ? "unavailable" as const : "offline" as const, connected };
  return { status: available[0].status, computer: available[0], connected };
}
