/** One bounded read per lane. A slow auxiliary read never holds live status. */
export function refreshLane(timeoutMs = 15_000) {
  let busy: Promise<unknown> | null = null;
  let scope: unknown;
  let cancel: (() => void) | undefined;
  return async function read<T>(load: (signal: AbortSignal) => Promise<T>, key?: unknown): Promise<T> {
    if (busy && scope === key) return busy as Promise<T>;
    cancel?.();
    scope = key;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const timeout = new Promise<never>((_, reject) => {
      cancel = () => { controller.abort(); reject(new Error("Refresh cancelled")); };
      timer = setTimeout(() => {
        controller.abort();
        reject(new Error("Refresh timed out"));
      }, timeoutMs);
    });
    const run = Promise.race([Promise.resolve().then(() => load(controller.signal)), timeout]);
    busy = run;
    try { return await run; }
    finally { clearTimeout(timer!); if (busy === run) { busy = null; cancel = undefined; } }
  };
}
