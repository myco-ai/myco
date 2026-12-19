import { useEffect, useSyncExternalStore } from "react";
import { appApi, ApiError, errorMessage } from "@/appapi";
import type { LocalConnectStatus } from "@/lib/connect";

export type ConnectPhase = "idle" | "preparing" | "registering" | "installing" | "starting" | "waiting" | "closing" | "done" | "failed";
type Snapshot = { status: LocalConnectStatus; loading: boolean; busy: boolean; phase: ConnectPhase; intent: "enable" | "disable" | null; canRecover: boolean; error: string; qr: string };
type Entry = { value: Snapshot; listeners: Set<() => void>; reading: boolean; epoch: number };
const entries = new Map<string, Entry>();
function entry(name: string): Entry {
  let e = entries.get(name);
  if (!e) { e = { value: { status: { enabled: false }, loading: true, busy: false, phase: "idle", intent: null, canRecover: false, error: "", qr: "" }, listeners: new Set(), reading: false, epoch: 0 }; entries.set(name, e); }
  return e;
}
function update(name: string, change: Partial<Snapshot>) {
  const e = entry(name); e.value = { ...e.value, ...change }; e.listeners.forEach(f => f());
}
export async function refreshConnect(name: string) {
  const e = entry(name);
  if (e.reading || (e.value.busy && ["preparing", "registering", "closing"].includes(e.value.phase))) return;
  const epoch = e.epoch; e.reading = true;
  try {
    const status = await appApi.localConnect(name);
    if (e.epoch !== epoch) return;
    const recovered = !e.value.busy && e.value.phase === "failed" && e.value.intent === "enable" && e.value.canRecover && status.readiness?.state === "connected";
    const waiting = e.value.busy && ["installing", "starting"].includes(e.value.phase) && status.readiness?.state !== "unknown" && status.readiness?.checked_at;
    update(name, { status, loading: false, ...(waiting ? { phase: "waiting" as const } : {}), ...(recovered ? { phase: "done" as const, error: "" } : {}) });
  } catch (error) {
    if (e.epoch === epoch) update(name, { loading: false, status: { ...e.value.status, readiness: undefined } });
  } finally { e.reading = false; }
}
export function useConnectAccess(name = "") {
  const value = useSyncExternalStore(f => { const e = entry(name); e.listeners.add(f); return () => e.listeners.delete(f); }, () => entry(name).value);
  useEffect(() => {
    void refreshConnect(name);
    const timer = setInterval(() => void refreshConnect(name), 2500);
    return () => clearInterval(timer);
  }, [name]);
  return value;
}
// Operations belong to the workspace, not the dialog's lifetime. Closing or
// navigating cannot lose an in-flight operation or let a late QR resurrect it.
export async function changeConnect(name: string, enabled: boolean, account: string, installed: boolean) {
  const e = entry(name); if (e.value.busy) return;
  e.epoch++;
  update(name, { busy: true, intent: enabled ? "enable" : "disable", phase: enabled ? "preparing" : "closing", canRecover: false, error: "", qr: "" });
  let started = false;
  try {
    if (!enabled) {
      await appApi.startLocalHub({ tunnel: "none", ...(name ? { name } : {}) });
      await appApi.disableConnect(name);
    } else {
      if (!e.value.status.enabled) {
        await appApi.startLocalHub({ tunnel: "none", ...(name ? { name } : {}) });
        update(name, { phase: "registering" });
        await appApi.enableConnect(account, name);
      }
      e.epoch++;
      update(name, { phase: installed ? "starting" : "installing", status: await appApi.localConnect(name) });
      await appApi.startLocalHub({ tunnel: "connect", ...(name ? { name } : {}) });
      started = true;
      update(name, { phase: "waiting" });
      const deadline = Date.now() + 35_000;
      while (true) {
        const status = await appApi.localConnect(name); update(name, { status });
        if (status.readiness?.state === "connected") break;
        if (status.readiness?.state === "disconnected" || Date.now() >= deadline) throw new Error("connect_not_ready");
        await new Promise(resolve => setTimeout(resolve, 1000));
      }
    }
    e.epoch++;
    update(name, { status: await appApi.localConnect(name), phase: "done" });
  } catch (error) {
    e.epoch++;
    const status = await appApi.localConnect(name).catch(() => e.value.status);
    // Edge health cannot acknowledge a failed start/configuration request.
    // Only a connectivity wait after a successful start may recover by polling.
    const diagnostic = error instanceof ApiError && error.code === "tunnel_not_ready" ? error.reason : "";
    const message = diagnostic === "cloudflare_dns_error" ? "connect_dns_error" : diagnostic === "cloudflare_fake_ip" ? "connect_fake_ip" : diagnostic === "cloudflare_public_unreachable" ? "connect_public_not_ready" : diagnostic === "cloudflare_http2_unreachable" ? "connect_http2_unreachable" : diagnostic === "cloudflare_edge_unreachable" ? "connect_not_ready" : diagnostic === "cloudflare_unknown" ? diagnostic : errorMessage(error);
    update(name, { status, phase: "failed", canRecover: started && message === "connect_not_ready", error: message });
  } finally {
    update(name, { busy: false });
    window.dispatchEvent(new Event("myco-connect-change"));
  }
}
export async function connectQR(name = "") {
  const e = entry(name); if (e.value.qr) { update(name, { qr: "" }); return; }
  const epoch = e.epoch;
  try { const result = await appApi.connectQR(name); if (e.epoch === epoch && e.value.status.enabled) update(name, { qr: result.image }); }
  catch (error) { if (e.epoch === epoch) update(name, { error: errorMessage(error) }); }
}
