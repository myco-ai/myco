import type { ForkHistory } from "./fork-history";

/** References only: never put these messages into the copy's own message cache. */
export function mergeForkHistory(current: ForkHistory | null, page: ForkHistory, older: boolean): ForkHistory {
  if (page.more && !page.next_cursor) throw new Error("Missing source history cursor");
  const same = current?.is_copy && page.is_copy && current.source && page.source
    && current.source.name === page.source.name && current.copied_at === page.copied_at;
  const messages = new Map((same ? current.messages : []).map((m) => [m.id, m]));
  for (const m of page.messages) messages.set(m.id, m);
  // No source means no permission (or no surviving source): drop every old page.
  if (!page.source) messages.clear();
  const cursor = same && !older ? current : page;
  return { ...page, more: cursor.more, next_cursor: cursor.next_cursor,
    messages: [...messages.values()].sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)) };
}
