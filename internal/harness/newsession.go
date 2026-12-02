package harness

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// NewSessionMarker binds an enrolled agent before its first real task creates
// a CLI session. It carries no prompt, credentials or source session.
func NewSessionMarker() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return "new:" + hex.EncodeToString(id[:])
}

func IsNewSession(session string) bool {
	if !strings.HasPrefix(session, "new:") || len(session) != 36 {
		return false
	}
	_, err := hex.DecodeString(session[4:])
	return err == nil
}
