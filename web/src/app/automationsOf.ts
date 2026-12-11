import { useEffect, useState } from "react";
import type { Automation } from "@/api";
import { appApi } from "@/appapi";
import { L, E } from "@/lib/i18n";
import { describe, localZone } from "@/app/schedule";

// A workspace's automations, read once for every chat that shows a task one
// sent (and the 定时唤醒 dialog), then again every 30 seconds while any is
// shown. Hubs before v0.19.22 have none (404): an empty list.
type Entry = { list: Automation[] | null; at: number; reading?: Promise<void>; subs: Set<() => void> };
const cache = new Map<string, Entry>();
const entryOf = (hubId: string) => {
  let e = cache.get(hubId);
  if (!e) { e = { list: null, at: 0, subs: new Set() }; cache.set(hubId, e); }
  return e;
};
function read(hubId: string, force = false) {
  const e = entryOf(hubId);
  if (e.reading || (!force && Date.now() - e.at < 25_000 && e.list)) return;
  e.reading = appApi.automations(hubId).then((r) => { e.list = r.automations || []; }, () => { e.list = e.list ?? []; })
    .finally(() => { e.at = Date.now(); e.reading = undefined; e.subs.forEach((f) => f()); });
}
/** Read the workspace's automations again now (one was changed). */
export const refreshAutomations = (hubId: string) => read(hubId, true);

export function useAutomations(hubId: string, on = true): Automation[] {
  const [, bump] = useState(0);
  useEffect(() => {
    if (!on || !hubId) return;
    const e = entryOf(hubId), f = () => bump((n) => n + 1);
    e.subs.add(f); read(hubId);
    const t = window.setInterval(() => read(hubId), 30_000);
    return () => { e.subs.delete(f); window.clearInterval(t); };
  }, [hubId, on]);
  return (on && cache.get(hubId)?.list) || [];
}

/** When it runs, in words: its schedule (with the zone when it is not this
 *  computer's), and Webhook when it has one. */
export const automationWhen = (a: Automation) => [
  a.schedule?.cron ? ((a.schedule.tz || "UTC") !== localZone() ? `${describe(a.schedule.cron)} · ${a.schedule.tz || "UTC"}` : describe(a.schedule.cron)) : "",
  a.webhook ? "Webhook" : "",
].filter(Boolean).join(" · ");

/** The agent that set it up for its owner (a project's coordinator, for
 *  one); "" when the owner made it. */
export const automationBy = (a: Automation) => a.created_by ? L(E`由 ${a.created_by} 设置`, E`Set by ${a.created_by}`) : "";

/** Open it on the 自动化 page. */
export const openAutomation = (hubId: string, id: string) =>
  window.dispatchEvent(new CustomEvent("myco-open-notice", { detail: { hubId, target: `automation:${id}` } }));
