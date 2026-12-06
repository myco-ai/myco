package api

import "time"

// AsideRequest is a private, ephemeral question, never a message or task.
type AsideRequest struct {
	CallID   string `json:"call_id"`
	Question string `json:"question"`
	ThreadID string `json:"thread_id,omitempty"`
}
type AsideAnswer struct {
	Answer string `json:"answer,omitempty"`
	Error  string `json:"error,omitempty"`
}
type Aside struct {
	ID       string    `json:"id"`
	Claim    string    `json:"claim"`
	Question string    `json:"question"`
	ThreadID string    `json:"thread_id,omitempty"`
	Deadline time.Time `json:"deadline"`
}
type AsideResult struct {
	Runner string `json:"runner"`
	Claim  string `json:"claim"`
	AsideAnswer
}
type Asides struct {
	Asides []Aside `json:"asides"`
}
