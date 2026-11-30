package harness

import (
	"github.com/myco-ai/myco/internal/mcp"
)

// PrivateMCP scrubs credentials even when a CLI echoes its input on failure.
// Refresh tokens never enter Request.MCP in the first place.
func PrivateMCP(req Request) (Request, func(*Result, *error)) {
	secrets := mcp.SecretValues(req.MCP)
	if len(secrets) == 0 {
		return req, func(*Result, *error) {}
	}
	next := req.OnEvent
	if next != nil {
		req.OnEvent = func(e Event) {
			e.Text = mcp.Redact(e.Text, secrets)
			e.Input = mcp.Redact(e.Input, secrets)
			e.Output = mcp.Redact(e.Output, secrets)
			e.Tool = mcp.Redact(e.Tool, secrets)
			e.ID = mcp.Redact(e.ID, secrets)
			e.Model = mcp.Redact(e.Model, secrets)
			e.Stream = mcp.Redact(e.Stream, secrets)
			next(e)
		}
	}
	return req, func(r *Result, e *error) {
		r.Output = mcp.Redact(r.Output, secrets)
		r.SessionID = mcp.Redact(r.SessionID, secrets)
		if *e != nil {
			*e = privateError{cause: *e, text: mcp.Redact((*e).Error(), secrets)}
		}
	}
}

type privateError struct {
	cause error
	text  string
}

func (e privateError) Error() string { return e.text }
func (e privateError) Unwrap() error { return e.cause }
