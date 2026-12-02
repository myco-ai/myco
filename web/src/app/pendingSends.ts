import { useEffect, useRef, useState } from "react";
import type { Message } from "@/api";

/*
 * A message on its way, by chat (its draft key). Kept here, not in the
 * chat's own state, so a chat taken down while one is on its way (another
 * workspace picked, then this one again) shows it on its return, faint
 * with 发送中, and takes the hub's copy when the send ends.
 */
export type PendingSend = { body: string; files: { id: string; name: string; size: number; preview?: string }[]; queued?: boolean; at?: number };

const store = new Map<string, PendingSend>();
const EVENT = "myco-pending-send";
type Detail = { key: string; landed?: Message };

/** Shows (or clears) the message on its way in the chat with this key. */
export function setPendingSend(key: string, p: PendingSend | null) {
  if (p) store.set(key, p); else store.delete(key);
  window.dispatchEvent(new CustomEvent<Detail>(EVENT, { detail: { key } }));
}

/** The hub's copy of what was on its way: to whichever chat shows it now. */
export function landPendingSend(key: string, m: Message) {
  window.dispatchEvent(new CustomEvent<Detail>(EVENT, { detail: { key, landed: m } }));
}

/** The message on its way in this chat, and the hub's copy when it lands
 *  (sent from a chat that was taken down since). */
export function usePendingSend(key: string, onLanded: (m: Message) => void): PendingSend | null {
  const [p, setP] = useState<PendingSend | null>(() => store.get(key) || null);
  const landed = useRef(onLanded);
  landed.current = onLanded;
  useEffect(() => {
    setP(store.get(key) || null);
    const on = (e: Event) => {
      const d = (e as CustomEvent<Detail>).detail;
      if (d.key !== key) return;
      if (d.landed) landed.current(d.landed);
      setP(store.get(key) || null);
    };
    window.addEventListener(EVENT, on);
    return () => window.removeEventListener(EVENT, on);
  }, [key]);
  return p;
}
