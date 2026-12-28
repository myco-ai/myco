import type { Message } from "@/api";

/*
 * A whole conversation, read page by page from the newest back (exporting
 * it): not only the page or two that are on screen.
 */

/** Messages asked for at once when reading far back. One less than the
 *  hub's most (200): hubs before v0.25.28 answer 200 with 50 and say that
 *  nothing is left. */
export const BIG_PAGE = 199;

/** After a page fails, smaller ones: a slow connection or huge messages. */
const RETRY_SIZES = [50, 50, 20];

export type PageOf = (peer: string, before: number | undefined, limit: number) => Promise<{ messages: Message[]; more: boolean }>;

/** Reading was called off. */
export class Stopped extends Error {}

const at = (m: Message) => new Date(m.created_at).getTime();

/**
 * Every message with each of peers, oldest first, each once. A page that
 * cannot be read fails the whole: an export must not leave out a stretch
 * without a word.
 */
export async function readAll(page: PageOf, peers: string[], opts: {
  /** how many were read so far */
  onCount?: (n: number) => void;
  stopped?: () => boolean;
  /** (tests wait less) */
  wait?: (ms: number) => Promise<unknown>;
} = {}): Promise<Message[]> {
  const wait = opts.wait || ((ms: number) => new Promise((r) => setTimeout(r, ms)));
  const got = new Map<string, Message>();
  const check = () => { if (opts.stopped?.()) throw new Stopped(); };
  for (const peer of new Set(peers)) {
    let before: number | undefined;
    let limit = BIG_PAGE;
    for (;;) {
      let r: { messages: Message[]; more: boolean } | undefined;
      for (let i = 0; !r; i++) {
        check();
        try {
          r = await page(peer, before, limit);
        } catch (e) {
          if (i >= RETRY_SIZES.length) throw e;
          limit = Math.min(limit, RETRY_SIZES[i]);
          await wait(500 * 2 ** i);
        }
      }
      check();
      for (const m of r.messages) got.set(m.id, m);
      opts.onCount?.(got.size);
      if (!r.more || !r.messages.length) break;
      // The next page holds what is older than `before`, in milliseconds.
      // Others of the oldest one's very millisecond may still be to come:
      // ask for that one again (each message counts once), unless a whole
      // page was of it.
      const oldest = r.messages.reduce((t, m) => Math.min(t, at(m)), Infinity);
      before = before !== undefined && oldest + 1 >= before ? oldest : oldest + 1;
    }
  }
  return [...got.values()].sort((a, b) => at(a) - at(b) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}

/** Runs f over items, a few at a time. */
export async function eachOf<T>(items: T[], atOnce: number, f: (item: T) => Promise<void>): Promise<void> {
  let next = 0;
  await Promise.all(Array.from({ length: Math.min(atOnce, items.length) }, async () => {
    while (next < items.length) await f(items[next++]);
  }));
}
