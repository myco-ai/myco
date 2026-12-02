// Package sessionimport discovers conversations in other coding apps, without
// importing account settings or launching their agents.
package sessionimport

import (
	"context"
	"fmt"
	"strings"

	"github.com/myco-ai/myco/internal/sessionimport/orca"
	"github.com/myco-ai/myco/internal/sessionimport/source"
	"github.com/myco-ai/myco/internal/sessionimport/t3code"
)

type Conversation = source.Conversation
type Store = source.Store

func Discover(home string) []Store {
	out := append(t3code.Discover(home), orca.Discover(home)...)
	if out == nil {
		return []Store{}
	}
	return out
}
func Read(ctx context.Context, from, path string) ([]Conversation, error) {
	switch from {
	case "t3code":
		return t3code.Read(ctx, path)
	case "orca":
		return nil, fmt.Errorf("%s", orca.Unavailable)
	default:
		return nil, fmt.Errorf("unknown conversation source: choose t3code or orca")
	}
}

// DisplayName fits the Hub's 80-byte, single-line display name limit.
func DisplayName(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return "Imported conversation"
	}
	runes := []rune(title)
	for len(title) > 80 {
		runes = runes[:len(runes)-1]
		title = string(runes)
	}
	return title
}
