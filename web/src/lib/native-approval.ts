/** Runner-local policy; absent preserves the installed CLI's existing behavior. */
export type NativeApprovalPolicy = "deny" | "ask";
/** POST /v1/messages/{id}/progress. New fields require a compatible Hub.
 * Native callers fail closed rather than falling back to a held/replayed turn. */
export interface MessageProgressRequest {
  body: string;
  attachments?: string[];
  ask?: boolean;
  ask_running?: boolean;
  cancel_ask?: string;
}

/** Response acknowledgement required before a native caller may wait for approval. */
export interface NativeApprovalQuestionResult {
  message: import("@/api").Message;
  ask_running: true;
}
