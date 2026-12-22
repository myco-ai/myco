import type { Message } from "@/api";

/** Read-only references to the viewer's own conversation before this copy. */
export interface ForkHistorySource { name: string; display_name?: string }
export interface ForkHistory {
  is_copy: boolean;
  source?: ForkHistorySource;
  copied_at?: string;
  messages: Message[];
  more: boolean;
  next_cursor?: string;
}
