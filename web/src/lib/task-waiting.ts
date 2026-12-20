export type TaskWaitingAgent = {
  name: string; display_name: string; machine_id: string;
  binding: { harness?: string; session_id?: string; environment?: string; workdir?: string };
};
export type TaskWaitingItem = {
  id: string; kind: 'question' | 'approval' | 'secret';
  task_id: string; thread_id: string; project: string; from: string; to: string;
  waiting_for: string; since: string; summary: string; encrypted?: boolean;
  question_id?: string; approval_id?: string; secret_id?: string;
  agent: TaskWaitingAgent;
};
export type TaskWaiting = {
  observed_at: string; project: string; for: string; truncated: boolean;
  items: TaskWaitingItem[];
};
/** Dedicated answer route. Never fall back to a steer on an older Hub. */
export interface QuestionAnswerRequest {
  body: string;
  question_id: string;
  idempotency_key?: string;
  attachments?: string[];
}
