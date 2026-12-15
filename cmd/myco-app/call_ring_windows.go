package main

import (
	"context"
	"golang.org/x/sys/windows"
)

var callMessageBeep = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBeep")

func playNativeCallRing(ctx context.Context) {
	if ctx.Err() == nil {
		_, _, _ = callMessageBeep.Call(0x40)
	}
}
