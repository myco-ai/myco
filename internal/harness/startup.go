package harness

// Startup reports bounded, content-free work phases through the trace. They
// describe a turn already being processed, not a model response or a heartbeat.
// Callers supply fixed phase codes only; arbitrary CLI diagnostics, arguments,
// endpoints, account names and credentials must never become a startup label.
func Startup(req Request, phase string) {
	var text string
	switch phase {
	case "processing":
		text = "Processing"
	case "connecting":
		text = "Processing · connecting"
	case "initializing":
		text = "Processing · preparing the connection"
	case "opening_session":
		text = "Processing · opening the conversation"
	case "resuming_session":
		text = "Processing · restoring the conversation"
	case "connecting_tools":
		text = "Processing · connecting tools"
	case "waiting_for_response":
		text = "Processing · waiting for a response"
	default:
		return
	}
	if req.OnTiming != nil {
		req.OnTiming("startup_" + phase)
	}
	if req.OnEvent != nil {
		req.OnEvent(Event{Kind: "status", Status: phase, Text: text})
	}
}
