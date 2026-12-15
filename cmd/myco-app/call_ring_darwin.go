package main

import (
	"context"
	"os/exec"
)

// Use the system's sound and current output volume; never change volume or mute.
func playNativeCallRing(ctx context.Context) {
	_ = exec.CommandContext(ctx, "/usr/bin/afplay", "/System/Library/Sounds/Glass.aiff").Run()
}
