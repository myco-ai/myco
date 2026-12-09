import { useSyncExternalStore } from "react";
import { appApi, type MachineAIInstall } from "@/appapi";

// Installs of AIs on computers, asked from their AI tab: kept for this run
// of the App, so leaving the tab and coming back still shows one running,
// and its progress is asked every 1.5 s until it ends.

export type InstallState = { st?: MachineAIInstall; error?: unknown; starting?: boolean };

const jobs = new Map<string, InstallState>();
const listeners = new Set<() => void>();
const key = (hubId: string, machineId: string, cli: string) => `${hubId}\u0000${machineId}\u0000${cli}`;
const EMPTY: InstallState = {};

function set(k: string, v: InstallState) {
  jobs.set(k, v);
  for (const f of listeners) f();
}

/** The install of cli on a computer, as far as this run of the App knows. */
export function useAIInstall(hubId: string, machineId: string, cli: string): InstallState {
  const k = key(hubId, machineId, cli);
  return useSyncExternalStore((f) => { listeners.add(f); return () => { listeners.delete(f); }; }, () => jobs.get(k) || EMPTY);
}

/** Starts it, follows it, and calls onEnd once it ends (done or failed). */
export async function startAIInstall(hubId: string, machineId: string, cli: string, onEnd: (st: MachineAIInstall) => void) {
  const k = key(hubId, machineId, cli);
  if (jobs.get(k)?.starting || jobs.get(k)?.st?.state === "running") return;
  set(k, { starting: true });
  let st: MachineAIInstall;
  try {
    st = await appApi.installMachineAI(hubId, machineId, cli);
  } catch (error) {
    set(k, { error });
    return;
  }
  set(k, { st });
  let misses = 0;
  while (st.state === "running") {
    await new Promise((r) => setTimeout(r, 1500));
    try {
      st = await appApi.machineAIInstall(hubId, machineId, cli);
      misses = 0;
      set(k, { st });
    } catch (error) {
      // The computer may be busy for a moment; give up after a minute.
      if (++misses > 40) { set(k, { st, error }); return; }
    }
  }
  onEnd(st);
}

/** Forgets an install that ended (its card shows the AI as it is now). */
export function clearAIInstall(hubId: string, machineId: string, cli: string) {
  const k = key(hubId, machineId, cli);
  if (jobs.has(k)) { jobs.delete(k); for (const f of listeners) f(); }
}
