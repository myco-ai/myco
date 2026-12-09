import { useSyncExternalStore } from "react";
import { appApi, type MachineInfo, type MachineSystem } from "@/appapi";
import type { Machine } from "@/api";
import { machineTellsInfo } from "@/app/hubVersion";

// What each computer told about itself (its sessions, AIs, folders),
// kept for this run of the App: asking one takes a round trip through the
// workspace (a second or two), so the App asks ahead, the dialogs show
// the last answer at once and refresh it behind it.

type Entry = { info?: MachineInfo; error?: unknown; at: number; pending?: Promise<MachineInfo> };

const cache = new Map<string, Entry>();
const key = (hubId: string, machineId: string) => `${hubId}\u0000${machineId}`;

// Pages that show what computers said re-render when an answer comes in.
const listeners = new Set<() => void>();
let version = 0;
function changed() {
  version++;
  for (const f of listeners) f();
}
/** Re-renders the caller whenever a computer's answer arrives. */
export function useMachineInfoVersion(): number {
  return useSyncExternalStore((f) => { listeners.add(f); return () => { listeners.delete(f); }; }, () => version);
}

// Which Linux each computer is, kept across runs so a computer that is
// away still shows its distribution's logo.
const SYSTEMS_KEY = "myco.machine.systems";
let systems: Record<string, MachineSystem> | null = null;
function loadSystems(): Record<string, MachineSystem> {
  if (systems) return systems;
  try { systems = JSON.parse(localStorage.getItem(SYSTEMS_KEY) || "{}") || {}; } catch { systems = {}; }
  return systems!;
}
function keepSystem(hubId: string, machineId: string, sys?: MachineSystem) {
  if (!sys) return;
  const all = loadSystems();
  const k = `${hubId}/${machineId}`;
  if (JSON.stringify(all[k]) === JSON.stringify(sys)) return;
  all[k] = sys;
  try { localStorage.setItem(SYSTEMS_KEY, JSON.stringify(all)); } catch { /* not kept: asked again next run */ }
}
/** Which Linux a computer said it is (this run, or remembered). */
export function machineSystem(hubId: string, machineId: string): MachineSystem | undefined {
  return cache.get(key(hubId, machineId))?.info?.system || loadSystems()[`${hubId}/${machineId}`];
}

/** Whether a computer can be asked (online, and its myco answers). */
export function askable(m: Machine): boolean {
  return m.online && m.can_spawn && machineTellsInfo(m.myco_version);
}

/** The last answer (or error) for a computer, if any. */
export function cachedMachineInfo(hubId: string, machineId: string): { info?: MachineInfo; error?: unknown } | undefined {
  const e = cache.get(key(hubId, machineId));
  return e && (e.info || e.error) ? { info: e.info, error: e.error } : undefined;
}

/** Asks a computer (one ask at a time per computer); an answer younger
 *  than maxAge is used as it is. */
export function fetchMachineInfo(hubId: string, machineId: string, maxAge = 15_000): Promise<MachineInfo> {
  const k = key(hubId, machineId);
  const e = cache.get(k);
  if (e?.pending) return e.pending;
  if (e?.info && Date.now() - e.at < maxAge) return Promise.resolve(e.info);
  const pending = appApi.machineInfo(hubId, machineId).then(
    (info) => { cache.set(k, { info, at: Date.now() }); keepSystem(hubId, machineId, info.system); changed(); return info; },
    (error) => {
      // Keep an earlier answer: a failed refresh does not erase what was known.
      const prev = cache.get(k);
      cache.set(k, prev?.info ? { info: prev.info, at: prev.at } : { error, at: Date.now() });
      throw error;
    },
  );
  cache.set(k, { ...(e || { at: 0 }), pending });
  return pending;
}

/** Drops what a computer said (a session just joined there). */
export function forgetMachineInfo(hubId: string, machineId: string) {
  cache.delete(key(hubId, machineId));
}

/** Asks every computer of a workspace that can answer, ahead of need
 *  (at most once a minute each). */
export function prefetchMachineInfos(hubId: string, machines: Machine[]) {
  for (const m of machines) {
    if (askable(m)) fetchMachineInfo(hubId, m.id, 60_000).catch(() => undefined);
  }
}
