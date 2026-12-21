// POST /v1/workflow-runs/{runId}/steps/{step}/{action}, empty JSON body.
// Returns WorkflowRun. Prefer an immutable run-step ID from the current view;
// older attempts and completed steps are rejected. Old Hubs return 404: do not
// fall back to cancelling/retrying the whole run or replay an uncertain response.
export type WorkflowStepAction = 'cancel' | 'retry'
