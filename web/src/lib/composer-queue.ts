import { hubAtLeast } from "@/app/hubVersion";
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

/** Unknown/dev versions may try the atomic route; a known older release
 * cannot safely substitute stop, even after a successful queued-state read. */
export function queuedEditNeedsUpgrade(version: string | undefined, unsupported = false): boolean {
  return unsupported || (!!version && /^v?\d+\.\d+\.\d+(?:$|[+-])/i.test(version) && !hubAtLeast(version, "0.24.31"));
}

/** Also recognize an old backend forwarding the Hub's actual JSON catch-all.
 * A missing message is different from a missing withdrawal route. */
export function queuedEditRouteUnavailable(error: unknown): boolean {
  const e = error as { code?: string; status?: number; message?: string } | null;
  return e?.code === "hub_too_old" || (!!e && (e.status === 404 || e.status === 405) &&
    (e.code === "internal" || (e.code === "not_found" && /^no route for POST \/v1\/console\/messages\/[^/]+\/withdraw$/.test(e.message || ""))));
}
