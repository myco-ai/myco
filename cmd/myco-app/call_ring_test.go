//go:build darwin || windows

package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestCallRingIsDeduplicatedAndStopsOnWithdrawal(t *testing.T) {
	var played atomic.Int32
	started, stopped := make(chan struct{}), make(chan struct{})
	p := &systemNotices{ringSound: func(ctx context.Context) { played.Add(1); close(started); <-ctx.Done(); close(stopped) }}
	p.ring("call:one")
	p.ring("call:one")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("call did not ring")
	}
	if played.Load() != 1 {
		t.Fatal("duplicate call started another ringtone")
	}
	p.stopRing("call:one")
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("withdrawal did not stop ringtone")
	}
	p.stopRing("call:one")
}
