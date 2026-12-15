package api

import "github.com/myco-ai/myco/internal/domain"

// PushDeviceRegistration replaces this console credential's registration.
// Empty tokens remove that channel. No owner, topic or device ID is accepted.
type PushDeviceRegistration struct {
	WorkspaceID       string                 `json:"workspace_id"`
	Environment       string                 `json:"environment"`
	AlertToken        string                 `json:"alert_token,omitempty"`
	VoIPToken         string                 `json:"voip_token,omitempty"`
	CallMode          string                 `json:"call_mode,omitempty"`
	NotificationPrefs domain.PushPreferences `json:"notification_prefs"`
}
type PushDeviceStatus struct {
	Supported  bool `json:"supported"`
	Configured bool `json:"configured"`
}
