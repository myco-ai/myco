import type { ReadLaterSaved } from "@/api";

/** A link to save for later, from anywhere in the App (a chat link's menu,
 *  a page's myco.readLater.save): the Read later dialog opens with it, so
 *  the person confirms with one click. done gets what was saved (null if
 *  they closed it). */
export interface ReadLaterAsk {
  url: string;
  title?: string;
  note?: string;
  source?: string;
  done?: (saved: ReadLaterSaved | null) => void;
}

export function askReadLater(ask: ReadLaterAsk) {
  window.dispatchEvent(new CustomEvent<ReadLaterAsk>("myco-read-later", { detail: ask }));
}
