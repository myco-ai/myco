package api

import "github.com/myco-ai/myco/internal/domain"

type Call = domain.Call

// CallPolicy includes the owner's daily_limit (1–100). An omitted/zero limit
// preserves the current value on PUT; a previously unset policy defaults to 3.
type CallPolicy = domain.CallPolicy
type CallRequest struct {
	TaskID  string `json:"task_id"`
	Reason  string `json:"reason"`
	Channel string `json:"channel"`
	Urgency string `json:"urgency"`
}
type CallList struct {
	Calls []Call `json:"calls"`
}
type CallPresence struct {
	Available bool `json:"available"`
}
type CallAction struct {
	Action      string `json:"action"`
	Urgent      bool   `json:"urgent,omitempty"`
	BypassQuiet bool   `json:"bypass_quiet,omitempty"`
}
