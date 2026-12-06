//go:build darwin && !purego

package main

import (
	"context"
	"testing"
)

func TestPCMStartupAcknowledgementRejectsStaleCallbacks(t *testing.T) {
	m := &macVoice{generation: 7, ready: make(chan error, 1)}
	m.readyResult(6, "")
	select {
	case <-m.ready:
		t.Fatal("stale start acknowledged")
	default:
	}
	m.readyResult(7, "unavailable")
	if e := awaitVoiceStart(context.Background(), m.ready); e == nil || e.Error() != "unavailable" {
		t.Fatal("native error not returned", e)
	}
}
