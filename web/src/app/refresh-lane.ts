import { READ_TIMEOUT_MS } from "../lib/read-timeout";

/** Independent reads; live status lanes can reread once after a busy refresh. */
export function refreshLane(timeoutMs = READ_TIMEOUT_MS, reread = false) {
  let busy: Promise<unknown> | null = null;
  let scope: unknown;
  let cancel: (() => void) | undefined;
  let queued: Promise<unknown> | null = null;
  let latest: (signal: AbortSignal) => Promise<unknown>;
  return async function read<T>(load: (signal: AbortSignal) => Promise<T>, key?: unknown): Promise<T> {
    if (busy && scope === key) {
      if (!reread) return busy as Promise<T>;
      latest = load;
      if (!queued) {
        queued = busy.catch(() => undefined).then(() => {
          if (scope !== key) throw new Error("Refresh cancelled");
          queued = null;
          return read(latest, key);
        });
      }
      return queued as Promise<T>;
    }
    cancel?.();
    scope = key;
    queued = null;
    latest = load;
    const attempt = async (fetch: typeof latest) => {
      const controller = new AbortController();
      let timer: ReturnType<typeof setTimeout>;
      const timeout = new Promise<never>((_, reject) => {
        cancel = () => { controller.abort(); reject(new Error("Refresh cancelled")); };
        timer = setTimeout(() => {
          controller.abort();
          reject(new Error("Refresh timed out"));
        }, timeoutMs);
      });
      try { return await Promise.race([Promise.resolve().then(() => fetch(controller.signal)), timeout]); }
      finally { clearTimeout(timer!); }
    };
    // Deliver this snapshot immediately. Busy callers share one subsequent
    // read, so a save is caught up without holding the current status back.
    const run = attempt(load);
    busy = run;
    try { return await run as T; }
    finally { if (busy === run) { busy = null; cancel = undefined; } }
  };
}
