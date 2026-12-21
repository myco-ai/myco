import type { Message } from "@/api";
import type { ExchangePagination } from "@/lib/exchange-pagination";

/** Every snapshot uses the same creation-time order, including equal timestamps. */
export function mergeConversationMessages(messages: Message[], changed: Message[]): Message[] {
  const by = new Map(messages.map((m) => [m.id, m]));
  const time = (m: Message) => Date.parse(m.updated_at || m.created_at) || 0;
  for (const m of changed) {
    const had = by.get(m.id);
    if (had && (time(had) > time(m) || (time(had) === time(m)
      && (Date.parse(had.active_at || "") || 0) > (Date.parse(m.active_at || "") || 0)))) continue;
    by.set(m.id, m);
  }
  return [...by.values()].sort((a, b) => (Date.parse(a.created_at) || 0) - (Date.parse(b.created_at) || 0)
    || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}

export function conversationWatermark(messages: Message[]): number {
  let mark = 0;
  for (const m of messages) mark = Math.max(mark, Date.parse(m.updated_at || m.created_at) || 0);
  return mark > 0 ? mark - 2000 : 0;
}

export type ConversationPage = { messages: Message[] } & ExchangePagination;
export class ConversationSyncUpgrade extends Error {}

/** A queued task can leave an exchange when it is reassigned. The original
 * pair's delta cannot return it, and a recent page may not reach its creation
 * time. Confirm only missing queued tasks through their original threads;
 * preserve ordinary history and never derive a checkpoint from these reads. */
export async function reconcileMissingTasks(
  current: Message[], received: Message[], belongs: (m: Message) => boolean,
  readThread: (id: string) => Promise<Message[] | null>, signal: AbortSignal,
  onChecking: () => void = () => {},
): Promise<{ messages: Message[]; removed: Set<string> }> {
  const seen = new Set(received.map(m => m.id));
  const groups = new Map<string, Message[]>();
  for (const m of current) if (belongs(m) && m.type === "task" && m.status === "queued" && !seen.has(m.id)) {
    const thread = m.thread_id || m.id;
    groups.set(thread, [...(groups.get(thread) || []), m]);
  }
  const messages: Message[] = [], removed = new Set<string>();
  const threads = [...groups];
  if (threads.length) onChecking();
  for (let i = 0; i < threads.length; i += 4) {
    signal.throwIfAborted();
    const batch = await Promise.all(threads.slice(i, i + 4).map(async ([id, tasks]) => ({ tasks, rows: await readThread(id) })));
    signal.throwIfAborted();
    for (const { tasks, rows } of batch) for (const task of tasks) {
      const latest = rows?.find(m => m.id === task.id);
      if (latest && belongs(latest)) messages.push(latest);
      else removed.add(task.id);
    }
  }
  return { messages, removed };
}

/** Buffer one complete change batch. The caller commits messages and its
 * watermark together only after the final page, so a dropped connection or
 * a late response cannot leave a gap behind a newer checkpoint. */
export async function readConversationChanges<T extends ConversationPage>(
  read: (cursor?: string) => Promise<T>, signal: AbortSignal, onMore: () => void,
): Promise<T> {
  let cursor: string | undefined;
  let messages: Message[] = [];
  let since: number | undefined;
  const seen = new Set<string>();
  for (;;) {
    signal.throwIfAborted();
    const page = await read(cursor);
    signal.throwIfAborted();
    if (cursor && (page.cursor_version !== 1 || page.since !== since)) {
      throw new ConversationSyncUpgrade("Conversation change pagination is unavailable");
    }
    since ??= page.since;
    messages = mergeConversationMessages(messages, page.messages);
    // Without since, this is a legacy full page: more means older history.
    if (!page.since || !page.more) return { ...page, messages };
    onMore();
    if (page.cursor_version !== 1 || !page.next_cursor) throw new ConversationSyncUpgrade("Conversation change pagination is unavailable");
    if (seen.has(page.next_cursor)) throw new Error("Conversation cursor did not advance");
    seen.add(page.next_cursor);
    cursor = page.next_cursor;
  }
}
