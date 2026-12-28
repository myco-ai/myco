package runner

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

// How long the runner stops asking for state cards after the hub says the
// agent coordinates nothing, or after an error (an older hub, say).
const (
	cardNoneBackoff  = 2 * time.Minute
	cardErrorBackoff = time.Minute
	// maxPromptCards bounds the cards in one prompt.
	maxPromptCards = 2
)

// coordinatorCard is the Hub's state card for a project coordinator, put
// in front of every wake (docs/coordinator-card.md): the card of the
// message's project, or of every project it coordinates for a message
// outside one. Empty for other agents and when the hub has none.
func (r *Runner) coordinatorCard(ctx context.Context, log *slog.Logger, project string) string {
	cr, ok := r.hub.(CoordinatorCardReader)
	if !ok {
		return ""
	}
	r.mu.Lock()
	skip := time.Now().Before(r.cardSkipUntil)
	r.mu.Unlock()
	if skip {
		return ""
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := cr.CoordinatorCards(c, project)
	backoff := time.Duration(0)
	switch {
	case err != nil:
		log.Info("no coordinator state card", "err", err)
		backoff = cardErrorBackoff
	case len(out.Coordinates) == 0:
		backoff = cardNoneBackoff
	}
	if backoff > 0 {
		r.mu.Lock()
		r.cardSkipUntil = time.Now().Add(backoff)
		r.mu.Unlock()
		return ""
	}
	var b strings.Builder
	for i, card := range out.Cards {
		if i == maxPromptCards {
			b.WriteString("(more state cards: myco coordinator card)\n")
			break
		}
		b.WriteString(card.Text)
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	return b.String()
}
