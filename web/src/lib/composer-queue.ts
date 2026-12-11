import type { Message } from "@/api";

/** Only the viewer's unclaimed tasks belong to the editable composer queue.
 * Other senders' waiting tasks stay in the conversation with their own status. */
export function composerQueue(messages: Message[], recipient: string, isMine: (sender: string) => boolean): Message[] {
  const known = new Map(messages.map((m) => [m.id, m]));
  return messages.filter((m) => {
    if (m.type !== "task" || m.to !== recipient || !isMine(m.from) || m.status !== "queued" || m.attempts !== 0 || m.ever_delivered || !m.after) return false;
    const previous = known.get(m.after);
    return previous?.type === "task" && ["queued", "delivered", "acked", "held"].includes(previous.status);
  });
}
