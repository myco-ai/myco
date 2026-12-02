package api

import "time"

// ImportConversation is local metadata only; no source credentials or messages
// cross the App API. Unsupported rows remain visible but cannot be imported.
type ImportConversation struct {
	ID          string    `json:"id"`
	Source      string    `json:"source"`
	Title       string    `json:"title"`
	Provider    string    `json:"provider"`
	Harness     string    `json:"harness,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
	Workdir     string    `json:"workdir,omitempty"`
	LastActive  time.Time `json:"last_active"`
	Unsupported string    `json:"unsupported,omitempty"`
	Forkable    bool      `json:"forkable"`
}
type ImportStore struct {
	Source      string `json:"source"`
	Path        string `json:"path"`
	Unsupported string `json:"unsupported,omitempty"`
}
