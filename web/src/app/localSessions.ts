import { appApi, type LocalSession } from "@/appapi";

/** This computer's recent Claude Code and Codex sessions, read once and
 *  kept for the App's run: a draft and the 新建会话 dialog show the last
 *  list at once (no "looking…" that then grows), and read it again
 *  behind. */
let last: LocalSession[] | null = null;
let pending: Promise<LocalSession[]> | null = null;

/** The last list read, or null before the first. */
export function knownLocalSessions(): LocalSession[] | null {
  return last;
}

/** Reads the list again (one read at a time); kept for the next ask. */
export function loadLocalSessions(): Promise<LocalSession[]> {
  if (!pending) {
    pending = appApi.localSessions()
      .then((r) => { last = r.sessions; return r.sessions; })
      .finally(() => { pending = null; });
  }
  return pending;
}
