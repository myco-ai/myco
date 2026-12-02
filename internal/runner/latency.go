package runner

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

// timedRun keeps attempts separate. Error text from a failed invocation must
// not become the successful first-word sample of a later retry or steer.
func (r *Runner) timedRun(ctx context.Context, req harness.Request, log *slog.Logger, start time.Time, invocation int) (harness.Result, error) {
	mark := func(stage string) {
		log.Info("run latency", "stage", stage, "invocation", invocation, "elapsed_ms", time.Since(start).Milliseconds(), "observed_at_ms", time.Now().UnixMilli())
	}
	nextEvent, nextTiming := req.OnEvent, req.OnTiming
	var firstText, firstVisible sync.Once
	req.OnEvent = func(ev harness.Event) {
		if ev.Text != "" && (ev.Kind == "text" || ev.Kind == "thinking" || ev.Kind == "delta" && (ev.Stream == "text" || ev.Stream == "thinking")) {
			firstVisible.Do(func() { mark("first_visible") })
		}
		if ev.Text != "" && (ev.Kind == "text" || ev.Kind == "delta" && ev.Stream == "text") {
			firstText.Do(func() { mark("first_text") })
		}
		if nextEvent != nil {
			nextEvent(ev)
		}
	}
	req.OnTiming = runTiming(log, start, invocation, nextTiming)
	harness.Startup(req, "connecting")
	mark("harness_called")
	res, err := r.harness.Run(ctx, req)
	log.Info("run latency", "stage", "harness_returned", "invocation", invocation, "succeeded", err == nil, "elapsed_ms", time.Since(start).Milliseconds(), "observed_at_ms", time.Now().UnixMilli())
	return res, err
}

// Preparation can start the process before Run. Both paths use the same clock
// and invocation number, without wrapping Run's callback twice.
func runTiming(log *slog.Logger, start time.Time, invocation int, next func(string)) func(string) {
	return func(stage string) {
		log.Info("run latency", "stage", stage, "invocation", invocation, "elapsed_ms", time.Since(start).Milliseconds(), "observed_at_ms", time.Now().UnixMilli())
		if next != nil {
			next(stage)
		}
	}
}
