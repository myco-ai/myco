package codex

import (
	"strings"

	"github.com/myco-ai/myco/internal/mcp"
)

// Hold only a suffix that might become a private value in the next chunk.
// This keeps normal deltas immediate while handling secrets split by SSE.
type deltaRedactor struct {
	secrets []string
	pending map[string]string
}

func newDeltaRedactor(secrets []string) *deltaRedactor {
	return &deltaRedactor{secrets: secrets, pending: map[string]string{}}
}
func (r *deltaRedactor) delta(id, text string) string {
	text = mcp.Redact(r.pending[id]+text, r.secrets)
	keep := 0
	for _, secret := range r.secrets {
		for n := 1; n < len(secret) && n <= len(text); n++ {
			if n > keep && strings.HasSuffix(text, secret[:n]) {
				keep = n
			}
		}
	}
	if keep > 0 {
		r.pending[id] = text[len(text)-keep:]
		return text[:len(text)-keep]
	}
	delete(r.pending, id)
	return text
}
