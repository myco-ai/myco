import type { Message } from "@/api";
import { BIG_PAGE, eachOf, type PageOf } from "@/app/chatAll";

/*
 * How far back a chat is loaded. In a member's chat (a project) the hub has
 * a conversation per party: yours with it, and its own with each of the
 * others. Each is paged from where that one was read to: one common place
 * would skip what a busy party said between its last page and the oldest
 * message of a quiet one.
 *
 * What the others said is shown only as far back as every party was read
 * (the rest is held until then), so what is on screen has no stretch missing.
 */

/** Pages read at most, for one party, to catch up with the rest. */
const CATCH_UP = 10;
const at = (m: Message) => new Date(m.created_at).getTime();
const oldestOf = (ms: Message[]) => ms.reduce((t, m) => Math.min(t, at(m)), Infinity);
const changed = (m: Message) => new Date(m.updated_at || m.created_at).getTime();
/** Not there (any more), or not yours to read: nothing to wait for. */
const gone = (e: unknown) => [403, 404].includes((e as { status?: number })?.status ?? 0);

type Page = { messages: Message[]; more: boolean };

export class ChatPages {
  readonly others: string[];
  /** Per party: everything since this moment is loaded (unix ms). -Infinity:
   *  all there is; Infinity: not read yet. */
  private from = new Map<string, number>();
  private known = new Map<string, Set<string>>();
  /** Something new of theirs was missed since their newest page. */
  private broken = new Set<string>();
  /** Could not be read the last time. */
  private failing = new Set<string>();
  private held = new Map<string, Message>();
  /** The oldest message of the main party's that was read. */
  private oldest = Infinity;
  private last: Promise<unknown> = Promise.resolve();

  constructor(private page: PageOf, private main: string, others: string[] = []) {
    this.others = [...new Set(others)].filter((p) => p !== main);
    for (const p of [main, ...this.others]) { this.from.set(p, Infinity); this.known.set(p, new Set()); }
  }

  /** Whether a message is between the member and one of the others. */
  isOther(m: Message): boolean {
    return m.from !== this.main && m.to !== this.main && (this.others.includes(m.from) || this.others.includes(m.to));
  }

  /** Whether there is anything older than what is shown. */
  get more(): boolean {
    return this.from.get(this.main)! > -Infinity || this.held.size > 0
      || this.others.some((p) => this.from.get(p)! > -Infinity && (this.from.get(p)! < Infinity || this.failing.has(p)));
  }

  /**
   * A party's newest page was read again. False when it does not reach what
   * was loaded before (much came in between): what is older than the page
   * is then to be taken off, and is paged to again.
   */
  newest(peer: string, r: Page): boolean {
    const known = this.known.get(peer)!, oldest = oldestOf(r.messages);
    const joins = !r.more || (!this.broken.has(peer) && r.messages.some((m) => at(m) === oldest && known.has(m.id)));
    if (!joins) { this.from.set(peer, Infinity); known.clear(); if (peer === this.main) this.oldest = Infinity; }
    this.broken.delete(peer);
    this.failing.delete(peer);
    this.add(peer, r, undefined);
    return joins;
  }

  /** What changed of a party's since the last poll; more: not all of it. */
  changed(peer: string, r: Page) {
    if (r.more) this.broken.add(peer);
    for (const m of r.messages) this.known.get(peer)!.add(m.id);
  }

  /** A party could not be polled. */
  missed(peer: string) {
    this.broken.add(peer);
    if (this.from.get(peer) === Infinity) this.failing.add(peer);
  }

  private add(peer: string, r: Page, before: number | undefined) {
    const oldest = oldestOf(r.messages), was = this.from.get(peer)!;
    for (const m of r.messages) this.known.get(peer)!.add(m.id);
    if (peer === this.main) this.oldest = Math.min(this.oldest, oldest);
    // Others of the oldest one's very millisecond may still be to come: that
    // one is asked for again, unless a whole page was of it.
    const from = !r.more || !r.messages.length ? -Infinity : before !== undefined && oldest + 1 >= before ? oldest : oldest + 1;
    this.from.set(peer, Math.min(was, from));
  }

  /** Not read as far back as the main party. */
  private behind(peer: string): boolean {
    const f = this.from.get(peer)!;
    return f === Infinity || (this.oldest < Infinity && f > this.oldest);
  }

  /** One more page of a party's. */
  private async back(peer: string, limit: number, out: Message[]): Promise<unknown> {
    const before = this.from.get(peer)!;
    try {
      const r = await this.page(peer, before === Infinity ? undefined : before, limit);
      this.failing.delete(peer);
      // (its newest page was read meanwhile, and starts it over)
      if (this.from.get(peer) !== before) return undefined;
      this.add(peer, r, before === Infinity ? undefined : before);
      out.push(...r.messages);
      return undefined;
    } catch (e) {
      if (peer !== this.main && gone(e)) this.from.set(peer, -Infinity);
      else { this.failing.add(peer); return e; }
      return undefined;
    }
  }

  private async fill(limit: number, most: number, out: Message[]): Promise<unknown> {
    let error: unknown;
    await eachOf(this.others.filter((p) => this.behind(p)), 4, async (p) => {
      for (let i = 0; i < most && this.behind(p); i++) {
        const e = await this.back(p, i ? BIG_PAGE : limit, out);
        if (e) { error = e; return; }
      }
    });
    return error;
  }

  private inTurn<T>(f: () => Promise<T>): Promise<T> {
    const next = this.last.then(f, f);
    this.last = next.catch(() => undefined);
    return next;
  }

  /** Reads the others as far back as the main party (a few pages at most). */
  catchUp(): Promise<Message[]> {
    return this.inTurn(async () => {
      const out: Message[] = [];
      await this.fill(BIG_PAGE, 3, out);
      return out;
    });
  }

  /** Reads one step further back, every party as far as the main one. What
   *  could not be read is asked for again the next time. */
  older(limit: number): Promise<{ messages: Message[]; error?: unknown }> {
    return this.inTurn(async () => {
      const messages: Message[] = [];
      let error = await this.fill(limit, CATCH_UP, messages);
      if (this.from.get(this.main)! > -Infinity) {
        error = (await this.back(this.main, limit, messages)) || error;
      } else {
        await eachOf(this.others.filter((p) => this.from.get(p)! > -Infinity && !this.behind(p)), 4, async (p) => {
          error = (await this.back(p, limit, messages)) || error;
        });
      }
      error = (await this.fill(limit, CATCH_UP, messages)) || error;
      return { messages, error };
    });
  }

  /** Of messages read, those to show now, and those held before that may
   *  show by now. Changes to one on screen always show. */
  settle(ms: Message[], onScreen: (id: string) => boolean): Message[] {
    const out: Message[] = [];
    for (const m of ms) {
      if (!this.isOther(m) || onScreen(m.id)) { out.push(m); continue; }
      const had = this.held.get(m.id);
      if (!had || changed(m) >= changed(had)) this.held.set(m.id, m);
    }
    const read = [this.main, ...this.others.filter((p) => !this.failing.has(p))].map((p) => this.from.get(p)!).filter((t) => t < Infinity);
    const since = Math.max(-Infinity, ...read);
    for (const m of [...this.held.values()]) {
      if (at(m) >= since) { out.push(m); this.held.delete(m.id); }
    }
    return out;
  }
}
