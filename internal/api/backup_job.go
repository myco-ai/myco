package api

import "time"

// LocalBackupJob follows one complete backup and its copy on this computer.
// It belongs to the App backend, so closing a dialog does not cancel it.
type LocalBackupJob struct {
	ID         string     `json:"id"`
	State      string     `json:"state"` // creating, downloading, done, failed
	Name       string     `json:"name,omitempty"`
	Path       string     `json:"path,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}
