package api

// CallConversation is a device-bound snapshot of the originating task only.
// Messages are task replies, progress and consultation records, never siblings.
type CallConversation struct {
	Call             Call      `json:"call"`
	AgentName        string    `json:"agent_name"`
	AgentDisplayName string    `json:"agent_display_name"`
	AgentDescription string    `json:"agent_description,omitempty"`
	Task             Message   `json:"task"`
	Messages         []Message `json:"messages"`
}

// CallTranscriptRequest stores human speech as a closed, informational note.
// It cannot answer a question, dispatch work, steer a task or grant approval.
type CallTranscriptRequest struct {
	EntryID string `json:"entry_id"`
	Body    string `json:"body"`
}
