import { localPreferences, PREFERENCES_CHANGED } from "./localPreferences";

// Presentation only, for this computer's successful local imports. Never a
// source identity or an authorization to read history. Immutable IDs avoid
// applying a hint to a later agent that reuses the same address.
const KEY = "myco-imported-copy-hints";
const memory = new Set<string>();
const listeners = new Set<() => void>();
const keyOf = (hub: string, id: string) => JSON.stringify([hub, id]);
function read(): string[] {
  try {
    const value: unknown = JSON.parse(localPreferences.getItem(KEY) || "[]");
    return Array.isArray(value) ? value.filter((x): x is string => typeof x === "string").slice(-300) : [];
  } catch { return []; }
}
export function rememberImportedCopy(hub: string, result: { created: boolean; is_copy?: boolean; agent_id?: string }) {
  if (!hub || !result.created || !result.is_copy || !result.agent_id) return;
  const key = keyOf(hub, result.agent_id);
  memory.add(key);
  if (memory.size > 300) memory.delete(memory.values().next().value!);
  try { localPreferences.setItem(KEY, JSON.stringify([...new Set([...read(), key])].slice(-300))); } catch { /* this window only */ }
  listeners.forEach((f) => f());
}
export function importedCopyHint(hub: string, agentId: string): boolean {
  return !!agentId && (memory.has(keyOf(hub, agentId)) || read().includes(keyOf(hub, agentId)));
}
export function subscribeImportedCopies(f: () => void) {
  listeners.add(f);
  window.addEventListener("storage", f);
  window.addEventListener(PREFERENCES_CHANGED, f);
  return () => { listeners.delete(f); window.removeEventListener("storage", f); window.removeEventListener(PREFERENCES_CHANGED, f); };
}
