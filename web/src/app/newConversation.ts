import { useSyncExternalStore } from "react";
import type { Message } from "@/api";

export type NewConversation = {
  hubId: string;
  project?: string;
  machine: string;
  requestId: string;
  title: string;
  /** what was sent (shown as its first message while it starts) */
  body?: string;
  busy: boolean;
  agent?: string;
  message?: Message;
  error?: unknown;
  done?: boolean;
  uncertain?: boolean;
};

let jobs: ReadonlyMap<string, NewConversation> = new Map();
const listeners = new Set<() => void>();
const snapshot = () => jobs;
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
};

export const newConversationKey = (hubId: string, project?: string) =>
  ["new-conversation", hubId, project ?? ""].join("\u0000");

export function setNewConversation(key: string, job?: NewConversation) {
  const next = new Map(jobs);
  if (job) next.set(key, job); else next.delete(key);
  jobs = next;
  listeners.forEach((notify) => notify());
}

export const currentNewConversation = (key: string) => jobs.get(key);
export const useNewConversations = () => useSyncExternalStore(subscribe, snapshot);
