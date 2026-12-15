package api

import "github.com/myco-ai/myco/internal/domain"

// PushDeviceRegistration replaces this console credential's registration.
// Empty tokens remove that channel. No owner, topic or device ID is accepted.
type PushDeviceRegistration struct {
	Locale            string                 `json:"locale,omitempty"`
	WorkspaceID       string                 `json:"workspace_id"`
	Environment       string                 `json:"environment"`
	AlertToken        string                 `json:"alert_token,omitempty"`
	VoIPToken         string                 `json:"voip_token,omitempty"`
	CallMode          string                 `json:"call_mode,omitempty"`
	NotificationPrefs domain.PushPreferences `json:"notification_prefs"`
}
type PushDeviceStatus struct {
	VoIP       bool `json:"voip,omitempty"`
	Supported  bool `json:"supported"`
	Configured bool `json:"configured"`
	// CallDelivery is how a call reaches this device now: "voip" (CallKit),
	// "call_alert" (a time-sensitive alert) or empty (no call push).
	CallDelivery string `json:"call_delivery,omitempty"`
	// CallReregister is set when Apple refused the device's VoIP token: the
	// app should register again and not show calls as ready until it has.
	CallReregister bool `json:"call_reregister,omitempty"`
}

// PushNoticeMetadata contains routing, mute scopes and a bounded task title,
// never a complete message, answer or question.
// Target/Page retain the source notice's canonical conversation; membership
// in Project does not turn an agent conversation into a project conversation.
type PushNoticeMetadata struct {
	AgentDisplayName string `json:"agent_display_name,omitempty"`
	AgentName        string `json:"agent_name,omitempty"`
	NoticeType       string `json:"notice_type,omitempty"`
	Summary          string `json:"summary,omitempty"`
	Kind             string `json:"kind"`
	WorkspaceID      string `json:"workspace_id"`
	Workspace        string `json:"workspace"`
	Page             string `json:"page"`
	NoticeID         string `json:"notice_id"`
	MessageID        string `json:"message_id"`
	Target           string `json:"target"`
	Actor            string `json:"actor,omitempty"`
	Project          string `json:"project,omitempty"`
}

// PushCallMetadata is bounded caller information, never task/question bodies.
type PushCallMetadata struct {
	Kind             string `json:"kind"`
	CallID           string `json:"call_id"`
	CallUUID         string `json:"call_uuid"`
	Agent            string `json:"agent"`
	AgentDisplayName string `json:"agent_display_name"`
	AgentName        string `json:"agent_name"`
	Reason           string `json:"reason,omitempty"`
	TitleZH          string `json:"title_zh"`
	TitleEN          string `json:"title_en"`
	BodyZH           string `json:"body_zh"`
	BodyEN           string `json:"body_en"`
	WorkspaceID      string `json:"workspace_id"`
	Workspace        string `json:"workspace"`
	Target           string `json:"target"`
	Page             string `json:"page"`
}
