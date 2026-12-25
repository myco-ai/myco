import { useSyncExternalStore } from "react";
import type { Message } from "@/api";

/*
 * The line above the box about an agent's open work from elsewhere, put
 * away with ×. Kept by task and by what was said about it (gone quiet, or
 * the question it waits on), on this computer: the line comes back only for
 * something it has not said yet, not on every visit.
 */
const KEY = "myco-elsewhere-dismissed";
const KEEP = 400;
let dismissed: string[] = (() => {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) || "[]");
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string").slice(-KEEP) : [];
  } catch { return []; }
})();
const listeners = new Set<() => void>();
const subscribe = (fn: () => void) => { listeners.add(fn); return () => { listeners.delete(fn); }; };

const keyOf = (hubId: string, m: Message) => `${hubId}\u0000${m.id}\u0000${m.asking || "quiet"}`;

/** What of this has not been put away, and putting it away. */
export function useElsewhereNote(hubId: string): { fresh: (list: Message[]) => Message[]; putAway: (list: Message[]) => void } {
  const seen = useSyncExternalStore(subscribe, () => dismissed);
  return {
    fresh: (list) => list.filter((m) => !seen.includes(keyOf(hubId, m))),
    putAway: (list) => {
      dismissed = [...new Set([...dismissed, ...list.map((m) => keyOf(hubId, m))])].slice(-KEEP);
      try { localStorage.setItem(KEY, JSON.stringify(dismissed)); } catch { /* (kept for this run only) */ }
      listeners.forEach((fn) => fn());
    },
  };
}
