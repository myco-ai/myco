import { flushPreferences, localPreferences } from "@/lib/localPreferences";
/* Unsent text belongs to its conversation, including across a reload while
 * the local preference service is unavailable or still committing a write. */
const STORE = "myco-drafts";
const JOURNAL = "myco-drafts-pending";
const MAX = 50;
let drafts: Map<string, string> | null = null;
let saving: ReturnType<typeof setTimeout> | undefined;

function entries(raw: string | null): [string, string][] {
  try {
    const value: unknown = JSON.parse(raw || "null");
    return Array.isArray(value) ? value.filter((x): x is [string, string] =>
      Array.isArray(x) && x.length === 2 && typeof x[0] === "string" && typeof x[1] === "string") : [];
  } catch { return []; }
}
function journal(): string | null {
  try { return localStorage.getItem(JOURNAL); } catch { return null; }
}
function all(): Map<string, string> {
  if (drafts) return drafts;
  const pending = journal();
  drafts = new Map(entries(pending ?? localPreferences.getItem(STORE)));
  if (pending !== null) save();
  return drafts;
}
function save() {
  const raw = JSON.stringify([...all()]);
  // This synchronous recovery copy must precede the debounced backend write.
  // A pagehide handler alone cannot protect an immediate reload or a crash.
  try { localStorage.setItem(JOURNAL, raw); } catch { /* Preferences may still save. */ }
  let queued = false;
  try { localPreferences.setItem(STORE, raw); queued = true; } catch { /* Keep the recovery copy. */ }
  clearTimeout(saving);
  saving = setTimeout(() => {
    void flushPreferences().then(() => {
      // An older ACK must never clear a newer edit's recovery copy.
      if (queued && journal() === raw) { try { localStorage.removeItem(JOURNAL); } catch { /* Retain it. */ } }
    }).catch(() => { /* Retry on the next edit or reload; do not discard text. */ });
  }, 300);
}
export function draftOf(key: string): string { return all().get(key) || ""; }
export function keepDraft(key: string, text: string) {
  const m = all();
  m.delete(key);
  if (text) m.set(key, text);
  while (m.size > MAX) m.delete(m.keys().next().value as string);
  save();
}
/** Restore a failed send to its original conversation, preserving newer typing. */
export function restoreDraft(key: string, text: string): string {
  const current = draftOf(key);
  const restored = current ? `${text}\n${current}` : text;
  keepDraft(key, restored);
  return restored;
}
/** A chat's draft: one per agent you talk to, on that workspace. */
export const chatDraftKey = (hubId: string, agent: string) => `chat\u0000${hubId}\u0000${agent}`;
/** The group box's draft: one per project (or chat) on that workspace. */
export const groupDraftKey = (hubId: string, project?: string) => `group\u0000${hubId}\u0000${project || "*"}`;
