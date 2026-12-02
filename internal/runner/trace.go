package runner

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

// TraceUploader sends a task's run steps to the hub (the live view in the
// app). A hub client has it; hubs without traces answer not found.
type TraceUploader interface {
	PostTrace(ctx context.Context, id string, events []api.TraceEvent) error
}

// Trace modes (Options.Trace).
const (
	TraceFull    = "full"    // every step with its details
	TraceSummary = "summary" // which tools ran, without arguments, output or thoughts
	TraceOff     = "off"
)

// traceEvery is how often a run's new steps are uploaded.
const traceEvery = 700 * time.Millisecond

// Per-field bounds, so one step stays well under the hub's limit.
const (
	traceMaxText   = 8000
	traceMaxInput  = 1000
	traceMaxOutput = 4000
	// A shell command's live output: lines are joined into chunks of about
	// this size, and the live view stops after traceMaxLive bytes (the reply
	// still carries the output as the node captured it).
	traceOutChunk = 4000
	traceMaxLive  = 1 << 20
	// Text and thinking as they are written (Kind "delta"): the finished
	// block follows as its own step, so these stop after traceMaxDelta bytes.
	traceMaxDelta = 1 << 20
)

// tracer collects a run's steps and uploads them in batches.
type tracer struct {
	up                TraceUploader
	ctx               context.Context
	id                string
	mode              string
	log               *slog.Logger
	mu                sync.Mutex
	queue             []api.TraceEvent
	out               *harness.Event // output lines not queued yet
	live              int            // output bytes so far
	delta             *harness.Event // delta text not queued yet
	dlen              int            // delta bytes so far
	seq               int
	fails             int
	off               bool
	stop              chan struct{}
	done              chan struct{}
	once              sync.Once
	firstTextAt       time.Time
	firstTextUploaded bool
}

func newTracer(ctx context.Context, up TraceUploader, id, mode string, log *slog.Logger) *tracer {
	t := &tracer{up: up, ctx: ctx, id: id, mode: mode, log: log, stop: make(chan struct{}), done: make(chan struct{})}
	go t.loop()
	return t
}

// add records a step (harness.Request.OnEvent).
func (t *tracer) add(ev harness.Event) {
	if t.mode != TraceSummary && ev.Text != "" && (ev.Kind == "text" || ev.Kind == "delta" && ev.Stream == "text") {
		t.mu.Lock()
		if t.firstTextAt.IsZero() {
			t.firstTextAt = time.Now()
		}
		t.mu.Unlock()
	}
	if ev.ObservedAtMS == 0 {
		ev.ObservedAtMS = time.Now().UnixMilli()
	}
	switch ev.Kind {
	case "output":
		t.addOutput(ev)
		return
	case "delta":
		t.addDelta(ev)
		return
	}
	if t.mode == TraceSummary {
		ev.Input, ev.Output = "", ""
		if ev.Kind == "thinking" || ev.Kind == "text" || ev.Kind == "status" {
			ev.Text = ""
		}
	}
	ev.Text = clip(ev.Text, traceMaxText)
	ev.Input = clip(ev.Input, traceMaxInput)
	ev.Output = clip(ev.Output, traceMaxOutput)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.queueOutput()
	t.queueDelta()
	t.push(ev)
}

// addDelta joins the pieces of one block written between two uploads.
func (t *tracer) addDelta(ev harness.Event) {
	if t.mode == TraceSummary {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dlen >= traceMaxDelta {
		return
	}
	t.dlen += len(ev.Text)
	if t.delta != nil && (t.delta.ID != ev.ID || t.delta.Stream != ev.Stream || len(t.delta.Text) >= traceMaxText) {
		t.queueDelta()
	}
	if t.delta == nil {
		t.delta = &harness.Event{Kind: "delta", Stream: ev.Stream, ID: ev.ID, ObservedAtMS: ev.ObservedAtMS}
	}
	t.delta.Text += ev.Text
}

// queueDelta moves the pending delta to the queue. Holds t.mu.
func (t *tracer) queueDelta() {
	if t.delta == nil {
		return
	}
	ev := *t.delta
	t.delta = nil
	ev.Text = clip(ev.Text, traceMaxText)
	t.push(ev)
}

// addOutput joins output lines of one stream into chunks.
func (t *tracer) addOutput(ev harness.Event) {
	if t.mode == TraceSummary {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.live >= traceMaxLive {
		return
	}
	line := ev.Text + "\n"
	t.live += len(line)
	if t.live >= traceMaxLive {
		line += "… (more output; see the result)\n"
	}
	if t.out != nil && (t.out.Stream != ev.Stream || len(t.out.Text)+len(line) > traceOutChunk) {
		t.queueOutput()
	}
	if t.out == nil {
		t.out = &harness.Event{Kind: "output", Stream: ev.Stream, ObservedAtMS: ev.ObservedAtMS}
	}
	t.out.Text += line
}

// queueOutput moves the pending output chunk to the queue. Holds t.mu.
func (t *tracer) queueOutput() {
	if t.out == nil {
		return
	}
	ev := *t.out
	t.out = nil
	ev.Text = clip(ev.Text, traceMaxText)
	t.push(ev)
}

// push queues one step. Holds t.mu.
func (t *tracer) push(ev harness.Event) {
	if t.off {
		return
	}
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	t.seq++
	t.queue = append(t.queue, api.TraceEvent{Seq: t.seq, Kind: ev.Kind, Data: data, At: time.Now()})
}

func (t *tracer) loop() {
	defer close(t.done)
	tick := time.NewTicker(traceEvery)
	defer tick.Stop()
	for {
		select {
		case <-t.stop:
			t.flush()
			return
		case <-tick.C:
			t.flush()
		}
	}
}

func (t *tracer) flush() {
	t.mu.Lock()
	t.queueOutput()
	t.queueDelta()
	batch := t.queue
	t.queue = nil
	off := t.off
	firstTextAt := t.firstTextAt
	measureText := !t.firstTextUploaded && !firstTextAt.IsZero()
	t.mu.Unlock()
	if off || len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.ctx), 10*time.Second)
	defer cancel()
	hasText := false
	if measureText {
		for _, event := range batch {
			if event.Kind != "text" && event.Kind != "delta" {
				continue
			}
			var step struct {
				Kind   string `json:"kind"`
				Stream string `json:"stream"`
				Text   string `json:"text"`
			}
			if json.Unmarshal(event.Data, &step) == nil && step.Text != "" && (step.Kind == "text" || step.Kind == "delta" && step.Stream == "text") {
				hasText = true
				break
			}
		}
	}
	uploadStart := time.Now()
	if hasText {
		t.log.Info("trace latency", "message_id", t.id, "stage", "first_text_upload_start", "buffer_ms", uploadStart.Sub(firstTextAt).Milliseconds(), "observed_at_ms", uploadStart.UnixMilli())
	}
	err := t.up.PostTrace(ctx, t.id, batch)
	if hasText {
		t.log.Info("trace latency", "message_id", t.id, "stage", "first_text_upload_done", "upload_ms", time.Since(uploadStart).Milliseconds(), "succeeded", err == nil, "observed_at_ms", time.Now().UnixMilli())
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err == nil {
		if hasText {
			t.firstTextUploaded = true
		}
		t.fails = 0
		return
	}
	// A hub without traces, a full trace, or a network that keeps failing:
	// stop trying; the task itself is unaffected.
	t.fails++
	if t.fails >= 2 {
		t.off = true
		t.log.Info("run trace not uploaded; continuing without it", "err", err)
	}
}

// close uploads what is left and stops.
func (t *tracer) close() {
	t.once.Do(func() { close(t.stop) })
	<-t.done
}

// clip shortens s to at most n bytes on a character boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "\n… (cut short)"
}

// Tracer uploads a task's steps to the hub, for a session the runner did
// not start (myco trace follow reads them from the session's own file).
type Tracer struct{ t *tracer }

// NewTracer starts uploading steps of task id; after is the last step the
// hub already has, so new steps continue its numbering.
func NewTracer(ctx context.Context, up TraceUploader, id, mode string, after int, log *slog.Logger) *Tracer {
	t := newTracer(ctx, up, id, mode, log)
	t.mu.Lock()
	t.seq = after
	t.mu.Unlock()
	return &Tracer{t: t}
}

// Add records a step.
func (t *Tracer) Add(ev harness.Event) { t.t.add(ev) }

// Close uploads what is left and stops.
func (t *Tracer) Close() { t.t.close() }
