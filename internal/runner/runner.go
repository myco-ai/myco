package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/processwatch"
	"github.com/myco-ai/myco/internal/runcontext"
)

// Options tunes the runner.
type Options struct {
	ResumeWarning ResumeWarning
	// InitialContext is included only while creating a spawned session.
	InitialContext       string
	NativeApprovalPolicy harness.NativeApprovalPolicy
	MCP                  *mcp.Manager
	// AuthorizeRun rechecks managed-copy ownership before every turn.
	AuthorizeRun     func(context.Context, string) error
	Processes        *processwatch.Manager
	ProcessWorkspace string
	ProcessMember    string
	SkillStateDir    string // private machine state, never a native CLI skill root
	// Self is this agent's name (used in prompts).
	Self   string
	HubURL string // used in permanent credential rejection diagnostics
	// Trace says how much of a task's run is sent to the hub for the
	// sender's live view: TraceFull (default, ""), TraceSummary or TraceOff.
	Trace string
	// Concurrency is the max number of messages processed in parallel.
	Concurrency int
	// Timeout stops a run after this long without any activity (no output,
	// tool call or thinking step reported by the harness). A harness that
	// reports nothing is stopped this long after it started.
	Timeout time.Duration
	// MaxRun bounds a run however busy it is (default: 6h, at least Timeout).
	MaxRun time.Duration
	// PollWait is the long-poll duration per pull.
	PollWait time.Duration
	// Workdir is where the harness runs.
	Workdir string
	// Env is passed to every harness invocation (e.g. MYCO_CONFIG).
	Env []string
	// EnvFunc, when set, is called before every invocation and replaces Env,
	// so changes to the agent's env file apply without restarting.
	EnvFunc func() []string
	// Provider, when set, is called before every invocation and returns the
	// pinned model provider (nil = the machine's own setting).
	Provider              func() *harness.ProviderSettings
	ApplyProviderSettings func(context.Context, api.RunSettings) error
	// ModelEnv, when set, gives variables for a run on model ("" = the
	// CLI's own): Claude Code's model tiers on another vendor. The
	// provider's own variables and the env file win over them.
	ModelEnv func(model string) map[string]string
	// SyncSecrets, when set, is called before every turn: it fetches secret
	// values entered for this agent so the hub can drop their ciphertext.
	SyncSecrets func(context.Context)
	// OnForkSupport receives version-negotiated CLI capability, never task content.
	OnForkSupport  func(bool)
	OnAsideSupport func(bool)
	// OnModelsRefresh hears the App's request to list models again (the
	// run settings' models_refresh), each time it is read.
	OnModelsRefresh func(string)
	// OnRunSettings hears the model, effort and access each run is started
	// with (the agent's run settings from the hub; "" = the machine's own).
	OnRunSettings func(model, effort, access string)
	// Access is the access this agent is configured with on this machine,
	// and MaxAccess the highest its owner may choose from the app
	// (spawn.max_access); the higher of the two caps the hub's choice.
	Access    harness.Access
	MaxAccess harness.Access
	// MaxAccessFunc, when set, reads the machine's current limit
	// (spawn.max_access in ~/.myco/machine.yaml) at the start of every run,
	// so allowing more, or less, in the app takes effect on the next turn
	// without a restart. MaxAccess is then only the value at start.
	MaxAccessFunc func() harness.Access
	// CommandWatchAllowed is the live local machine permission, independent of
	// Hub-reported capabilities. Nil disables raw command watches.
	CommandWatchAllowed func() bool
	CommandRunnerID     string
	CommandEnvironment  string
	// OnQuota hears the account's usage limits whenever a run reports them.
	OnQuota func(harness.Quota)
	// CoordinatorGuardHook is the shell command of the hook that keeps a
	// project coordinator's Claude Code from changing code (myco agent
	// runtime coordinator-guard); "" leaves Claude Code without it (Codex
	// is still limited by its sandbox).
	CoordinatorGuardHook string
	// OnStop runs once when Run returns because its context ended (the
	// runner was stopped), after bounded cleanup of in-flight runs: the runner
	// says goodbye to the hub there, so the app can tell why it is offline.
	OnStop func()
	// ShutdownTimeout bounds cancellation/cleanup of in-flight work (default 20s).
	// Unfinished tasks remain on disk for recovery by the next process.
	ShutdownTimeout time.Duration
	// Once processes at most one pull batch and returns.
	Once bool
	// Scope selects agent-level (default) or per-thread sessions.
	Scope SessionScope
	// BusyRetry caps the delay before retrying a message whose session was
	// busy; retries start at BusyRetryMin and double up to this (default 2m).
	BusyRetry time.Duration
	// BusyRetryMin is the first retry delay for a busy session (default 10s).
	BusyRetryMin time.Duration
	// BusyWindow: a session whose transcript changed within this window (and
	// not by us) is considered in use by someone else (default 90s).
	BusyWindow time.Duration
	// SessionLocks, if set, is shared by every runner on this machine: a
	// session that is the agent of several workspaces runs one turn at a time.
	SessionLocks *SessionLocks
	// Slots, if set, is shared by several runners in one process to cap the
	// number of harness processes running at once.
	Slots chan struct{}
	// Activity is shared across all profiles for idle-only service restarts.
	Activity *Activity
	// SlotPool replaces Slots with workspace-fair admission for runner --all.
	SlotPool *SlotPool
	OnSlots  func(*api.RunnerSlots)
	// SlotTouch is how often a message waiting for a free slot checks in
	// with the Hub (default 30s): the agent stays online while it waits, and
	// a task ended meanwhile is not run.
	SlotTouch time.Duration
	// Now is the clock (tests).
	Now func() time.Time
	// StatePath, if set, persists when this runner last wrote each session,
	// so a restarted runner does not mistake its own writes for a human's.
	StatePath string
	// AttachmentsDir, if set, is where message attachments are downloaded
	// (<dir>/<message id>/<name>) before the harness runs.
	AttachmentsDir string
}

// Runner pulls messages and dispatches them to a harness.
type Runner struct {
	hub      Hub
	harness  harness.Harness
	sessions SessionStore
	prompt   PromptBuilder
	opts     Options
	log      *slog.Logger

	threadLocks sync.Map // thread_id -> *sync.Mutex

	mu          sync.Mutex
	settings    api.RunSettings       // the agent's run settings, as last read from the hub
	lastSuccess *RunSuccess           // most recent successful task on this CLI
	ownRunEnd   map[string]time.Time  // session id -> when our last run ended
	pending     map[string]pendingRun // acked tasks not yet durably finished
	finishing   map[string]bool       // results currently being delivered by Handle
	busyStreak  map[string]int        // session key -> consecutive busy releases
	// projectSeen: session key + project whose context this run already
	// gave, and which version of it (projectVersion); key alone: that
	// session did project work.
	projectSeen     map[string]string
	projectSections map[string]projectSectionCache
	// cardSkipUntil: until then the hub is not asked for state cards (the
	// agent coordinates no project, or the hub has none).
	cardSkipUntil time.Time
	// superOwner caches whose superagent this agent is ("" none), and when.
	superOwner string
	superAt    time.Time
	// tasks are the tasks this runner has accepted and not finished; steers
	// for them are routed here. pendingSteers hold steers for tasks that
	// were still queued when the steer arrived.
	tasks            map[string]*activeTask
	pendingSteers    map[string][]api.Message
	stopEvery        time.Duration // stopCheckEvery; shorter in tests
	finishRetryMin   time.Duration // first retry after a post-run Hub failure; shorter in tests
	finishTimeout    time.Duration // total time to deliver a run's result
	idleCheck        time.Duration // how often a run's last activity is checked
	asideBases       map[string]harness.Request
	asideUnsupported bool
	asideSlot        chan struct{}
	commandPoll      time.Duration // bounded command watch polling; shorter in tests
}

// activeTask is a task between ack and completion in this runner.
type activeTask struct {
	steers []api.Message
	// cancel interrupts the harness run in progress (nil between runs).
	cancel          context.CancelCauseFunc
	approval        *nativeApprovalWait
	nativeQuestions map[string]bool
}

// errIdle is the cancel cause of a run that reported no activity for the
// runner's timeout.
var errIdle = errors.New("no activity")

// How often, and how far apart, a busy session is tried again before the
// task goes back (tests shorten them).
var (
	busyRetries = 6
	busyPause   = 5 * time.Second
)

// errSteered is the cancel cause of a run interrupted by a steer.
var errSteered = errors.New("interrupted by a steer from the task's sender")

// errStopped is the cancel cause of a run whose task was closed on the hub
// while it ran (the sender stopped it).
var errStopped = errors.New("the task was stopped")

// retryUndeliveredEvery is how often results the hub could not be told are
// sent again.
var retryUndeliveredEvery = 2 * time.Minute

// stopCheckEvery is how often a running task's status is checked.
const stopCheckEvery = 3 * time.Second

// New builds a runner.
func New(hub Hub, h harness.Harness, sessions SessionStore, prompt PromptBuilder, opts Options, log *slog.Logger) *Runner {
	if opts.Concurrency <= 0 {
		opts.Concurrency = 1
	}
	if opts.PollWait <= 0 {
		opts.PollWait = 30 * time.Second
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Minute
	}
	if opts.MaxRun <= 0 {
		opts.MaxRun = max(6*time.Hour, opts.Timeout)
	}
	if prompt == nil {
		prompt = DefaultPrompt{}
	}
	if opts.BusyRetry <= 0 {
		opts.BusyRetry = 2 * time.Minute
	}
	if opts.BusyRetryMin <= 0 {
		opts.BusyRetryMin = 10 * time.Second
	}
	if opts.BusyRetryMin > opts.BusyRetry {
		opts.BusyRetryMin = opts.BusyRetry
	}
	if opts.SlotTouch <= 0 {
		opts.SlotTouch = 30 * time.Second
	}
	if opts.BusyWindow <= 0 {
		opts.BusyWindow = 90 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Scope == "" {
		opts.Scope = ScopeAgent
	}
	if opts.Scope == ScopeAgent && opts.Concurrency > 1 {
		// One session cannot run two turns at once.
		log.Warn("session scope 'agent' processes one message at a time; ignoring concurrency", "requested", opts.Concurrency)
		opts.Concurrency = 1
	}
	r := &Runner{hub: hub, harness: h, sessions: sessions, prompt: prompt, opts: opts, log: log,
		lastSuccess: ReadSuccess(opts.StatePath), ownRunEnd: loadState(opts.StatePath), pending: loadPending(opts.StatePath), busyStreak: map[string]int{},
		tasks: map[string]*activeTask{}, pendingSteers: map[string][]api.Message{}, stopEvery: stopCheckEvery,
		finishRetryMin: time.Second, finishTimeout: 3 * time.Minute, idleCheck: 15 * time.Second}
	opts.Activity.Pending(SlotOwner(opts.HubURL, opts.Self), len(r.pending))
	return r
}

func loadState(path string) map[string]time.Time {
	out := map[string]time.Time{}
	if path == "" {
		return out
	}
	var raw map[string]int64
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &raw) == nil {
		for k, v := range raw {
			out[k] = time.UnixMilli(v)
		}
	}
	if b, err := os.ReadFile(path); err == nil {
		var st runnerState
		if json.Unmarshal(b, &st) == nil {
			for k, v := range st.Runs {
				out[k] = time.UnixMilli(v)
			}
		}
	}
	return out
}

// recordOwnRun notes that this runner just wrote sessionID (caller holds mu).
func (r *Runner) recordOwnRun(sessionID string) {
	if sessionID == "" {
		return
	}
	r.ownRunEnd[sessionID] = r.opts.Now()
	r.saveState()
}

// inUseElsewhere reports whether someone else wrote to the session recently
// (e.g. a human in the interactive UI), using the harness's transcript.
func (r *Runner) inUseElsewhere(key, sessionID string) (bool, time.Time) {
	p, ok := r.harness.(harness.BusyProber)
	if !ok || sessionID == "" {
		return false, time.Time{}
	}
	last, found := p.LastActivity(sessionID)
	if !found {
		return false, time.Time{}
	}
	r.mu.Lock()
	own := r.ownRunEnd[sessionID]
	r.mu.Unlock()
	// Another runner on this machine (the same session joined to another
	// workspace) wrote it last: that was ours too.
	if t := r.opts.SessionLocks.LastEnd(r.harness.Name() + ":" + sessionID); t.After(own) {
		own = t
	}
	recent := r.opts.Now().Sub(last) < r.opts.BusyWindow
	notUs := own.IsZero() || last.After(own.Add(2*time.Second))
	return recent && notUs, last
}

// busyDelay returns the next retry delay for key (exponential backoff).
func (r *Runner) busyDelay(key string) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.opts.BusyRetryMin << min(r.busyStreak[key], 8)
	r.busyStreak[key]++
	return min(d, r.opts.BusyRetry)
}

// requeue hands m back to the queue for a little later, as waiting behind
// another task of this agent (not "open somewhere else").
func (r *Runner) requeue(ctx context.Context, log *slog.Logger, m api.Message, key, reason string) {
	finishCtx, cancel := r.finishContext(ctx)
	defer cancel()
	delay := r.busyDelay(key)
	err, exhausted := r.retryFinish(finishCtx, log, "release", func(c context.Context) error {
		_, err := r.hub.Release(c, m.ID, delay, false)
		return err
	})
	if err != nil {
		r.logFinishFailure(log, "release", err, exhausted, "")
		return
	}
	log.Info("session busy with our own task; message queued for retry", "retry_in", delay, "reason", reason)
	r.clearPending(m.ID)
}

// inUseReleaser is a Hub that can say why a message is handed back.
type inUseReleaser interface {
	ReleaseInUse(ctx context.Context, id string, delay time.Duration) (*api.Message, error)
}

func (r *Runner) release(ctx context.Context, log *slog.Logger, m api.Message, key, reason string) {
	finishCtx, cancel := r.finishContext(ctx)
	defer cancel()
	r.releaseWithContext(finishCtx, log, m, key, reason)
}

func (r *Runner) releaseWithContext(ctx context.Context, log *slog.Logger, m api.Message, key, reason string) {
	delay := r.busyDelay(key)
	err, exhausted := r.retryFinish(ctx, log, "release", func(ctx context.Context) error {
		if h, ok := r.hub.(inUseReleaser); ok {
			_, err := h.ReleaseInUse(ctx, m.ID, delay)
			return err
		}
		_, err := r.hub.Release(ctx, m.ID, delay, false)
		return err
	})
	if err != nil {
		r.logFinishFailure(log, "release", err, exhausted, "")
		return
	}
	log.Info("session busy; message released for retry", "retry_in", delay, "reason", reason)
	r.clearPending(m.ID)
}

// Run processes messages until ctx is cancelled (or after one batch if Once).
// In-flight work is cancelled on shutdown, with bounded cleanup time.
func (r *Runner) Run(ctx context.Context) error {
	defer runcontext.CollectStale(r.opts.StatePath)

	if closer, ok := r.harness.(interface{ Close() }); ok {
		defer closer.Close()
	}
	defer r.opts.Processes.StopAgent(r.opts.ProcessWorkspace, r.opts.Self)
	if r.opts.OnStop != nil {
		defer func() {
			if ctx.Err() != nil {
				r.opts.OnStop()
			}
		}()
	}
	if done, ok := r.opts.Activity.Work(ctx); ok {
		r.recoverPending(ctx)
		done()
	}
	keptCtx, stopKept := context.WithCancel(ctx)
	defer stopKept()
	asideDone := make(chan struct{})
	go func() { defer close(asideDone); r.runAsides(keptCtx) }()
	defer func() { stopKept(); <-asideDone }()
	commandDone := make(chan struct{})
	go func() { defer close(commandDone); r.runCommandWatches(keptCtx) }()
	defer func() { stopKept(); <-commandDone }()
	go func() {
		t := time.NewTicker(retryUndeliveredEvery)
		defer t.Stop()
		for {
			select {
			case <-keptCtx.Done():
				return
			case <-t.C:
				if done, ok := r.opts.Activity.Work(keptCtx); ok {
					r.retryUndelivered(keptCtx)
					done()
				}
			}
		}
	}()
	slots := make(chan struct{}, r.opts.Concurrency)
	var wg sync.WaitGroup
	defer func() {
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		// Once still waits for its batch; cancellation must interrupt that wait too.
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
		budget := r.opts.ShutdownTimeout
		if budget <= 0 {
			budget = 20 * time.Second
		}
		timer := time.NewTimer(budget)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			r.log.Warn("runner cleanup timed out; unfinished tasks remain for restart recovery")
		}
	}()
	backoff := time.Second
	for ctx.Err() == nil {
		// Wait for at least one free slot, then pull as many as are free.
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		free := 1
		for free < cap(slots) {
			select {
			case slots <- struct{}{}:
				free++
				continue
			default:
			}
			break
		}
		wait := r.opts.PollWait
		if r.opts.Once {
			wait = 0
		}
		pullStart := time.Now()
		pollCtx, finishPoll, ok := r.opts.Activity.Poll(ctx)
		if !ok {
			return nil
		}
		msgs, err := r.hub.Pull(pollCtx, free, wait)
		interruptedPoll := pollCtx.Err() != nil
		finishPoll(len(msgs))
		for _, m := range msgs {
			r.log.Info("run latency", "message_id", m.ID, "stage", "pull_received", "pull_wait_ms", time.Since(pullStart).Milliseconds(), "observed_at_ms", time.Now().UnixMilli())
		}
		// Return unused slots.
		for i := len(msgs); i < free; i++ {
			<-slots
		}
		if err != nil {
			if interruptedPoll && ctx.Err() == nil {
				continue
			}
			if ctx.Err() != nil {
				return nil
			}
			if IsReplaced(err) {
				r.log.Warn("这个节点已由别的会话接手（换一个来接着做），这台电脑不再唤醒它", "hub", r.opts.HubURL, "err", err)
				return err
			}
			if rejectedHubCredential(err) {
				r.log.Error("这台机器的凭据已被 Hub 拒绝，可能已从 Hub 移除；如需重新加入，请使用加入链接，或运行 myco runner service uninstall", "hub", r.opts.HubURL, "err", err)
				return err
			}
			r.log.Warn("pull failed", "err", err, "retry_in", backoff)
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return nil
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		backoff = time.Second
		for _, m := range msgs {
			wg.Add(1)
			go func(m api.Message) {
				defer wg.Done()
				defer func() { <-slots }()
				defer r.opts.Activity.Done()
				r.handle(ctx, m)
			}(m)
		}
		if r.opts.Once {
			return nil
		}
	}
	return nil
}

// Handle processes one pulled message end to end.
func (r *Runner) Handle(ctx context.Context, m api.Message) {
	done, ok := r.opts.Activity.Work(ctx)
	if !ok {
		return
	}
	defer done()
	r.handle(ctx, m)
}

func (r *Runner) handle(ctx context.Context, m api.Message) {
	if ctx.Err() != nil {
		return
	}
	log := r.log.With("message_id", m.ID, "from", m.From, "type", m.Type, "thread_id", m.ThreadID)
	latencyStart := time.Now()
	stamp := func(stage string) {
		log.Info("run latency", "stage", stage, "elapsed_ms", time.Since(latencyStart).Milliseconds(), "observed_at_ms", time.Now().UnixMilli())
	}
	stamp("runner_handle")
	var preparations []*turnPreparation
	// Read-only preparation can overlap Ack. Do not invoke hooks, open
	// credentials, or run a CLI until acknowledgement and authorization pass.
	if _, executor := r.harness.(harness.CommandExecutor); !executor && m.Unreadable == "" && m.Type != "steer" {
		prepCtx, stopPrep := context.WithCancel(ctx)
		var prep *turnPreparation
		ctx, prep = r.prepareTurn(prepCtx, m)
		preparations = append(preparations, prep)
		defer func() {
			for _, p := range preparations {
				p.reports.Wait()
			}
			stopPrep()
			for _, p := range preparations {
				p.waitReads()
			}
		}()
	}
	rerun := false
	if m.Type == "task" {
		// Before the ack: an ack can reach the hub while its answer is lost
		// (network drop, the machine going to sleep). The task is then acked
		// and never redelivered, so a restart must still close it.
		rerun = r.markPending(m.ID)
	}
	stamp("pending_persisted")
	ackCtx, cancel := r.finishContext(ctx)
	ackAttempts := 0
	ackErr, unreachable := r.retryFinish(ackCtx, log, "ack", func(c context.Context) error {
		ackAttempts++
		if ackAttempts > 1 {
			invalidatePreparation(ctx)
		}
		return r.hub.Ack(c, m.ID)
	})
	cancel()
	if ackErr != nil {
		if !unreachable && m.Type == "task" {
			r.clearPending(m.ID) // the hub refused it: it was not acked
		}
		log.Warn("ack failed; skipping", "err", ackErr, "hub_unreachable", unreachable)
		return
	}
	stamp("ack_done")
	if m.Unreadable != "" {
		// End-to-end encrypted, and this agent cannot open it (keys changed,
		// or not sealed for it): never run it; tell the sender.
		log.Warn("cannot decrypt message; not running it", "why", m.Unreadable)
		if m.Type == "task" {
			if _, err := r.hub.Fail(ctx, m.ID, "could not decrypt the message: "+m.Unreadable, false); err != nil {
				log.Error("failing message failed", "err", err)
			} else {
				r.clearPending(m.ID)
			}
		} else if err := r.hub.Complete(ctx, m.ID); err != nil {
			log.Error("finishing message failed", "err", err)
		}
		return
	}
	_, executor := r.harness.(harness.CommandExecutor)
	if m.Type == "steer" && !executor && r.routeSteer(ctx, log, m) {
		return
	}
	if executor && m.Type != "task" {
		// Exec nodes only run tasks; a note, reply or steer is never executed.
		if err := r.hub.Complete(ctx, m.ID); err != nil {
			log.Error("finishing message failed", "err", err)
		}
		log.Info("exec node ignores non-task message")
		return
	}
	key := r.sessionKey(m)
	unlock := r.lockThread(ctx, key)
	defer unlock()
	stamp("thread_lock_acquired")
	if m.Type == "task" && !executor {
		r.trackTask(m.ID)
		defer r.untrackTask(m.ID)
	}

	if r.opts.AuthorizeRun != nil {
		if err := r.opts.AuthorizeRun(ctx, m.ID); err != nil {
			if ctx.Err() != nil {
				return
			}
			if retryableFinishError(err) {
				r.requeue(ctx, log, m, key, "managed copy authorization refresh unavailable")
				return
			}
			if m.Type == "task" {
				if _, e := r.hub.Fail(ctx, m.ID, "managed copy is no longer authorized to run", false); e == nil {
					r.clearPending(m.ID)
				}
			} else {
				_ = r.hub.Complete(ctx, m.ID)
			}
			return
		}
	}
	sessionID := r.sessions.Get(key)
	newSession := harness.IsNewSession(sessionID)
	if newSession {
		sessionID = ""
	}
	// A copied node's first run makes the copy: it runs on the source
	// session with Fork, whatever else uses the source meanwhile.
	forkFrom := ""
	if src, ok := harness.ForkSource(sessionID); ok {
		forkFrom, sessionID = src, ""
		if _, ok := r.harness.(harness.Forker); !ok {
			if _, err := r.hub.Fail(ctx, m.ID, harness.ErrForkUnsupported.Error(), false); err != nil {
				log.Error("failing task failed", "err", err)
			} else {
				r.clearPending(m.ID)
			}
			return
		}
	}
	// The session at work on another task of ours (on this machine, for
	// this workspace or another): the message waits in the queue, as any
	// task behind another; it is not "open somewhere else".
	if sessionID != "" && r.opts.SessionLocks.Busy(r.harness.Name()+":"+sessionID) {
		r.requeue(ctx, log, m, key, "the session is running another task of this agent")
		return
	}
	// A run of this task cut short by a restart wrote the transcript last.
	if busy, last := r.inUseElsewhere(key, sessionID); busy && !rerun {
		r.release(ctx, log, m, key, "session transcript changed "+r.opts.Now().Sub(last).Round(time.Second).String()+" ago by someone else")
		return
	}
	// The same session can be this agent and another workspace's: one turn
	// at a time on it, the other message waits in its queue.
	if sessionID != "" {
		unlockSession, ok := r.opts.SessionLocks.TryLock(r.harness.Name() + ":" + sessionID)
		if !ok {
			r.requeue(ctx, log, m, key, "the session is running a turn for another workspace")
			return
		}
		defer unlockSession()
	}
	stamp("session_checks_done")
	if r.opts.SlotPool != nil {
		ticket := r.opts.SlotPool.Request(r.opts.HubURL, SlotOwner(r.opts.HubURL, r.opts.Self), m.ID)
		defer ticket.Done()
		if !r.waitPoolSlot(ctx, log, m, ticket) {
			return
		}
	} else if r.opts.Slots != nil {
		if !r.waitSlot(ctx, log, m) {
			return
		}
		defer func() { <-r.opts.Slots }()
	}

	stamp("slot_acquired")
	if !executor {
		warnSession := sessionID
		if warnSession == "" {
			warnSession = forkFrom
		}
		r.warnResume(ctx, m, warnSession)
	}
	if prior, _ := ctx.Value(preparationKey{}).(*turnPreparation); prior != nil && prior.refreshAtAdmission() {
		var fresh *turnPreparation
		ctx, fresh = r.prepareTurn(ctx, m)
		preparations = append(preparations, fresh)
	}
	var files []LocalFile
	var extraDirs []string
	if !executor { // exec nodes act on the body only; attachments stay on the hub
		files, extraDirs = r.downloadAttachments(ctx, log, m)
	}
	stamp("attachments_ready")
	log.Info("running harness", "harness", r.harness.Name(), "attachments", len(files))
	start := time.Now()
	deadline := start.Add(r.opts.MaxRun)
	// Resolve directories before transport preparation; prompt/context work can
	// then overlap initialization without changing the effective request.
	heldSection := ""
	if !executor && m.HoldWake != "" {
		section, dirs := r.heldWakeContext(ctx, log, m.HoldWake)
		heldSection = section
		extraDirs = append(extraDirs, dirs...)
	}
	project, prompt, card := "", "", ""
	build := func() string { return card + withProject(r.prompt.Build(r.opts.Self, m, files), project) }
	// The run's steps, for the sender's live view in the app (tasks only;
	// never for end-to-end encrypted ones, whose content the hub must not see).
	var tr *tracer
	if up, ok := r.hub.(TraceUploader); ok && m.Type == "task" && !m.E2E && r.opts.Trace != TraceOff {
		mode := r.opts.Trace
		if mode == "" {
			mode = TraceFull
		}
		tr = newTracer(ctx, up, m.ID, mode, log)
		defer tr.close() // no-op once closed below
	}
	var (
		res    harness.Result
		runErr error
	)
	var run api.RunSettings
	if !executor {
		run = r.runSettings(ctx, log, stamp)
	}
	stamp("run_settings_ready")
	invocation := 0
	first := true
	carriedSteer := ""
	for {
		// Steers that arrived before this run (task still queued, or the
		// previous run was interrupted by them).
		steerSection := carriedSteer
		carriedSteer = ""
		if steers := r.takeSteers(m.ID); len(steers) > 0 {
			section, dirs := r.steerSection(ctx, log, steers)
			extraDirs = append(extraDirs, dirs...)
			steerSection += section
		}
		runCtx, cancelCause := context.WithCancelCause(ctx)
		runCtx, cancelDeadline := context.WithDeadline(runCtx, deadline)
		processOwner := processwatch.Owner{Workspace: r.opts.ProcessWorkspace, Member: r.opts.ProcessMember, Agent: r.opts.Self, Session: key}
		runCtx = processwatch.WithOwner(runCtx, r.opts.Processes, processOwner)
		r.setRunCancel(m.ID, cancelCause)
		watchCtx, stopWatch := context.WithCancel(runCtx)
		if m.Type == "task" && !executor {
			go r.watchSteers(watchCtx, log)
		}
		if m.Type == "task" {
			go r.watchStop(watchCtx, m.ID, cancelCause)
		}
		runSession, fork := sessionID, false
		if sessionID == "" && forkFrom != "" {
			runSession, fork = forkFrom, true
		}
		req := harness.Request{
			Prompt:    prompt,
			ExtraDirs: extraDirs,
			SessionID: runSession,
			Fork:      fork,
			Workdir:   r.opts.Workdir,
			Body:      m.Body, From: m.From, Type: m.Type, GrantedBy: m.GrantedBy,
			Env: append(r.env(), runcontext.Legacy(runcontext.Data{Message: m.ID, Thread: m.ThreadID, From: m.From, Type: m.Type, Project: m.Project})...),
		}
		stamp("environment_ready")
		if !executor {
			req.Env = append(req.Env, "MYCO_RUNNER_HOLD=1")
		}
		// Every step the harness reports counts as activity: a long run that
		// keeps working is not cut off, a silent one is.
		var lastActive atomic.Int64
		lastActive.Store(time.Now().UnixNano())
		req.Model, req.Effort, req.Access = run.Model, run.Effort, harness.Access(run.Access)
		req.MCPTools = run.MCPTools != nil && *run.MCPTools
		req.NativeApprovalPolicy = r.opts.NativeApprovalPolicy
		if req.NativeApprovalPolicy != "" {
			req.OnNativeApproval = r.nativeApprovalHandler(m, &req, &lastActive)
		}
		usage := &runUsage{}
		req.OnEvent = func(ev harness.Event) {
			if ev.Kind == "fork_support" {
				if r.opts.OnForkSupport != nil {
					r.opts.OnForkSupport(ev.Status == "supported")
				}
				return
			}
			if ev.Kind == "mcp_status" {
				if ev.MCPStatus != nil {
					r.reportMCPState(runCtx, *ev.MCPStatus)
				}
				return
			}
			if os.Getenv("MYCO_NO_USAGE") != "1" {
				usage.add(ev, req.Model, m.Project, m.ID)
			}
			lastActive.Store(time.Now().UnixNano())
			if ev.Kind == "quota" { // not a step of the run: it goes with the runtime
				if ev.Quota != nil && r.opts.OnQuota != nil {
					r.opts.OnQuota(*ev.Quota)
				}
				return
			}
			if tr != nil {
				tr.add(ev)
			}
		}
		harness.Startup(req, "processing")
		go r.watchIdle(watchCtx, &lastActive, cancelCause)
		if r.opts.Provider != nil && !executor {
			if p := r.opts.Provider(); p != nil {
				if _, ok := r.harness.(harness.ProviderAware); ok {
					req.Provider = p
				} else {
					req.Env = append(p.EnvList(), req.Env...) // myco's own variables still win
				}
			}
		}
		stamp("provider_resolved")
		if r.opts.ModelEnv != nil && !executor {
			withModelEnv(&req, r.opts.ModelEnv(req.Model))
		}
		r.rememberAside(key, req)
		r.resolveMCP(runCtx, &req, m.Project)
		if !executor {
			r.applyCoordinatorGuard(runCtx, log, &req, m)
		}
		if r.opts.SyncSecrets != nil && !executor {
			sctx, cancel := context.WithTimeout(runCtx, 10*time.Second)
			r.opts.SyncSecrets(sctx)
			cancel()
		}
		endContext, contextErr := r.bindTaskContext(runCtx, key, m, &req)
		if contextErr != nil {
			steered := errors.Is(context.Cause(runCtx), errSteered)
			runErr = contextErr
			stopWatch()
			cancelDeadline()
			cancelCause(nil)
			r.setRunCancel(m.ID, nil)
			if steered && ctx.Err() == nil && time.Now().Before(deadline) {
				carriedSteer = steerSection
				log.Info("task steered during context binding; rebuilding before dispatch")
				continue
			}
			break // no Prepare, prompt or fallback was dispatched
		}
		runCtx = runcontext.WithLaunch(runCtx, req.Env)
		// Prepare sees the same final configuration and process owner as Run.
		// Only prompt construction remains independent of transport identity.
		stamp("transport_prepare_started")
		prepareReq := req
		prepareReq.OnTiming = runTiming(log, latencyStart, invocation+1, req.OnTiming)
		waitPrepared := prepareHarness(runCtx, r.harness, prepareReq)
		if first {
			if !executor {
				project = r.superagentContext(ctx, key, sessionID) + r.projectContext(ctx, log, key, sessionID, m)
				card = r.coordinatorCard(ctx, log, m.Project)
			}
			project += heldSection
			if sessionID == "" && r.opts.InitialContext != "" {
				project = r.opts.InitialContext + "\n" + project
			}
			if rerun {
				project += rerunNote
			}
			prompt = build() + steerSection
		} else if steerSection != "" {
			if sessionID == "" {
				prompt = build() + steerSection
			} else {
				prompt = resumePrompt(m, steerSection)
			}
		}
		skillSection, skillReceipts := r.projectSkillContext(runCtx, m)
		req.Prompt = prompt + skillSection + coordinatorGuardNote(&req, r.harness.Name())
		first = false
		stamp("context_ready")
		waitPrepared()
		stamp("transport_prepared")
		stamp("request_ready")
		invocation++
		res, runErr = r.timedRun(runCtx, req, log, latencyStart, invocation)
		// A session busy for a moment (just copied, or another program
		// glancing at it) is retried here a few times before the task goes
		// back and the App says the session is open elsewhere.
		for i := 0; errors.Is(runErr, harness.ErrSessionBusy) && i < busyRetries && runCtx.Err() == nil; i++ {
			select {
			case <-runCtx.Done():
			case <-time.After(busyPause):
				invocation++
				res, runErr = r.timedRun(runCtx, req, log, latencyStart, invocation)
			}
		}
		if runErr == nil && runCtx.Err() == nil {
			r.acknowledgeProjectSkills(runCtx, m, skillReceipts)
		}
		if err := endContext(); err != nil {
			r.opts.Processes.StopSession(processOwner)
			log.Error("runner context invalidation failed; disabling reuse")
		}
		r.postUsage(ctx, usage)
		steered := errors.Is(context.Cause(runCtx), errSteered)
		if runCtx.Err() != nil {
			r.opts.Processes.StopSession(processOwner)
		}
		switch cause := context.Cause(runCtx); {
		case runErr == nil:
		case errors.Is(cause, errIdle):
			runErr = fmt.Errorf("stopped after %s without any activity (runner --timeout)", r.opts.Timeout)
		case errors.Is(cause, context.DeadlineExceeded):
			runErr = fmt.Errorf("stopped: the run took longer than %s", r.opts.MaxRun)
		}
		stopWatch()
		cancelDeadline()
		cancelCause(nil)
		r.setRunCancel(m.ID, nil)
		if res.SessionID != "" && res.SessionID != forkFrom {
			sessionID = res.SessionID
			forkFrom = "" // copied: later runs resume the copy
		}
		if !steered || !time.Now().Before(deadline) {
			break
		}
		r.mu.Lock()
		r.recordOwnRun(sessionID)
		r.mu.Unlock()
		log.Info("task interrupted by a steer; resuming the session", "session_id", sessionID)
	}
	// Save a completed result before any network delivery: shutdown may
	// happen while that request is retrying. The next process sends the
	// saved result instead of executing a completed task a second time.
	if m.Type == "task" && (ctx.Err() == nil || runErr == nil) && !errors.Is(runErr, harness.ErrSessionBusy) {
		r.mu.Lock()
		if r.finishing == nil {
			r.finishing = map[string]bool{}
		}
		r.finishing[m.ID] = true
		r.mu.Unlock()
		defer func() { r.mu.Lock(); delete(r.finishing, m.ID); r.mu.Unlock() }()
		r.keepIntended(m, res.Output, runErr)
	}
	if tr != nil {
		tr.close() // the whole trace is on the hub before the task finishes
	}
	r.mu.Lock()
	if !errors.Is(runErr, harness.ErrSessionBusy) {
		r.recordOwnRun(sessionID)
		r.busyStreak[key] = 0
	}
	r.mu.Unlock()
	if err := r.sessions.Put(key, sessionID); err != nil {
		log.Warn("saving session failed", "err", err)
	}
	// A process stop is not a task failure or a partial reply. Keep the
	// persisted task intact, including a previously retained result, so the
	// next runner applies the existing one-time replay/command safety rules.
	if ctx.Err() != nil {
		if runErr != nil {
			log.Info("runner stopped; keeping interrupted task for restart recovery")
			return
		}
	}
	log = log.With("duration", time.Since(start).Round(time.Millisecond))

	// The agent may have replied/held/failed by itself via the CLI; only
	// auto-finish messages still in "acked".
	finishCtx, finishCancel := r.finishContext(ctx)
	defer finishCancel()
	var cur *api.Message
	err, exhausted := r.retryFinish(finishCtx, log, "get message", func(ctx context.Context) error {
		var getErr error
		cur, getErr = r.hub.GetMessage(ctx, m.ID)
		return getErr
	})
	if err != nil {
		r.logFinishFailure(log, "get message", err, exhausted, res.Output)
		if exhausted {
			r.keepIntended(m, res.Output, runErr)
		}
		return
	}
	if m.Type == "task" && !executor && runErr == nil && (cur.Status == "acked" || cur.Status == "done") {
		r.mu.Lock()
		r.lastSuccess = &RunSuccess{CLI: r.harness.Name(), At: r.opts.Now()}
		r.saveState()
		r.mu.Unlock()
	}
	if cur.Status != "acked" {
		r.clearPending(m.ID)
		if cur.Status == "failed" && cur.Error == "stopped by the sender" { // domain.StoppedBySender
			log.Info("task stopped by its sender")
			return
		}
		log.Info("agent handled the message itself", "status", cur.Status, "harness_error", errString(runErr))
		return
	}

	switch {
	case errors.Is(runErr, harness.ErrSessionBusy):
		// Someone is using the session; hand the message back without
		// counting a failure and try again soon.
		r.releaseWithContext(finishCtx, log, m, key, runErr.Error())
		return
	case m.Type == "task" && runErr != nil:
		err, exhausted = r.retryFinish(finishCtx, log, "fail", func(ctx context.Context) error {
			_, failErr := r.hub.Fail(ctx, m.ID, runErr.Error(), false)
			return failErr
		})
		if err == nil {
			log.Warn("harness failed; task marked failed", "err", runErr)
		}
	case m.Type == "task":
		out := strings.TrimSpace(res.Output)
		if out == "" {
			out = "(agent produced no output)"
		}
		err, exhausted = r.retryFinish(finishCtx, log, "reply", func(ctx context.Context) error {
			_, replyErr := r.hub.Reply(ctx, m.ID, out, false)
			return replyErr
		})
		if err == nil {
			log.Info("replied")
		}
	default:
		// Replies, events and notes never trigger an automatic answer:
		// that would ping-pong forever between two runners.
		err, exhausted = r.retryFinish(finishCtx, log, "complete", func(ctx context.Context) error {
			return r.hub.Complete(ctx, m.ID)
		})
		if runErr != nil {
			log.Warn("harness failed on non-task message", "err", runErr)
		} else {
			log.Info("processed")
		}
	}
	if err != nil {
		r.logFinishFailure(log, "finish message", err, exhausted, res.Output)
		if exhausted {
			r.keepIntended(m, res.Output, runErr)
		}
	} else {
		r.clearPending(m.ID)
	}
}

// keepIntended keeps how m was to be finished, to be sent once the hub
// answers again (retryUndelivered).
func (r *Runner) keepIntended(m api.Message, output string, runErr error) {
	switch {
	case errors.Is(runErr, harness.ErrSessionBusy):
		// Handed back, not finished: the lease brings it back.
		r.clearPending(m.ID)
	case m.Type == "task" && runErr != nil:
		r.keepFinish(m.ID, "fail", runErr.Error())
	case m.Type == "task":
		out := strings.TrimSpace(output)
		if out == "" {
			out = "(agent produced no output)"
		}
		r.keepFinish(m.ID, "reply", out)
	default:
		r.keepFinish(m.ID, "complete", "")
	}
}

// downloadAttachments fetches m's attachments into AttachmentsDir/<msg>.
func (r *Runner) downloadAttachments(ctx context.Context, log *slog.Logger, m api.Message) ([]LocalFile, []string) {
	if len(m.Attachments) == 0 {
		return nil, nil
	}
	if r.opts.AttachmentsDir == "" {
		out := make([]LocalFile, 0, len(m.Attachments))
		for _, a := range m.Attachments {
			out = append(out, LocalFile{Attachment: a, Error: "runner has no attachments directory"})
		}
		return out, nil
	}
	dir := filepath.Join(r.opts.AttachmentsDir, m.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Warn("cannot create attachments dir", "dir", dir, "err", err)
	}
	out := make([]LocalFile, 0, len(m.Attachments))
	for _, a := range m.Attachments {
		_, path, err := r.hub.DownloadFile(ctx, a.FileID, dir)
		lf := LocalFile{Attachment: a, Path: path}
		if err != nil {
			lf.Error = err.Error()
			log.Warn("attachment download failed", "file_id", a.FileID, "err", err)
		}
		out = append(out, lf)
	}
	return out, []string{dir}
}

// projectContext is the project section for m's prompt: once per session
// and project while this runner runs, and again in a new session (the
// agent has it in its context after that; `myco project show` has it all).
func (r *Runner) projectContext(ctx context.Context, log *slog.Logger, key, sessionID string, m api.Message) string {
	pr, ok := r.hub.(ProjectReader)
	if !ok {
		return ""
	}
	if m.Project == "" {
		// After project work in this session, say this one is not part of it.
		r.mu.Lock()
		inProjects := r.projectSeen[key+"\x00"] != "" && sessionID != ""
		r.mu.Unlock()
		if inProjects {
			return noProjectLine
		}
		return ""
	}
	seen := key + "\x00" + m.Project
	r.mu.Lock()
	last := r.projectSeen[seen]
	if sessionID == "" {
		last = ""
	}
	r.mu.Unlock()
	var p *api.Project
	var err error
	if prep := preparedRead(ctx); prep != nil && prep.project != nil {
		p, err = prep.project.get(ctx)
	} else {
		p, err = pr.GetProject(ctx, m.Project, false)
	}
	if err != nil {
		if last != "" {
			return projectLine(m.Project)
		}
		log.Info("project not readable; prompt goes without it", "project", m.Project, "err", err)
		return ""
	}
	version := projectVersion(p)
	if last == version {
		// Its goal and members were given earlier in this session; every
		// message still says which project it is for (an agent in several
		// projects gets them in one session).
		return projectLine(m.Project)
	}
	r.mu.Lock()
	if r.projectSeen == nil {
		r.projectSeen = map[string]string{}
	}
	r.projectSeen[seen] = version
	r.projectSeen[key+"\x00"] = "yes"
	r.mu.Unlock()
	r.mu.Lock()
	cached := r.projectSections[m.Project]
	r.mu.Unlock()
	section := cached.text
	if cached.version != version {
		section = projectSection(r.opts.Self, p)
		r.mu.Lock()
		if r.projectSections == nil {
			r.projectSections = map[string]projectSectionCache{}
		}
		if _, exists := r.projectSections[m.Project]; !exists && len(r.projectSections) >= 32 {
			r.projectSections = map[string]projectSectionCache{}
		}
		r.projectSections[m.Project] = projectSectionCache{version: version, text: section}
		r.mu.Unlock()
	}
	if last != "" {
		section = strings.Replace(section, "\n--- project ---\n", "\n--- project (updated since you last saw it) ---\n", 1)
	}
	return section
}

// superagentContext tells a superagent what it is: the brief the first time
// in a session, a line after that (asked of the hub at most once a minute).
func (r *Runner) superagentContext(ctx context.Context, key, sessionID string) string {
	sr, ok := r.hub.(SuperagentReader)
	if !ok {
		return ""
	}
	r.mu.Lock()
	owner, fresh := r.superOwner, time.Since(r.superAt) < time.Minute
	r.mu.Unlock()
	if !fresh {
		var me *api.MeSuperagent
		var err error
		if p := preparedRead(ctx); p != nil && p.super != nil {
			me, err = p.super.get(ctx)
		} else {
			me, err = sr.MeSuperagent(ctx)
		}
		if err != nil {
			return "" // an older hub: not one
		}
		owner = ""
		if me.Superagent {
			owner = me.Owner
		}
		r.mu.Lock()
		r.superOwner, r.superAt = owner, time.Now()
		r.mu.Unlock()
	}
	if owner == "" {
		return ""
	}
	seen := key + "\x00superagent:" + owner
	r.mu.Lock()
	if r.projectSeen == nil {
		r.projectSeen = map[string]string{}
	}
	done := r.projectSeen[seen] != "" && sessionID != ""
	r.projectSeen[seen] = "yes"
	r.mu.Unlock()
	if done {
		return superagentLine(owner)
	}
	return superagentBrief(owner)
}

func (r *Runner) sessionKey(m api.Message) string {
	if r.opts.Scope == ScopeThread {
		return m.ThreadID
	}
	return "agent"
}

func (r *Runner) lockThread(ctx context.Context, thread string) func() {
	v, _ := r.threadLocks.LoadOrStore(thread, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	if !mu.TryLock() {
		invalidatePreparation(ctx)
		mu.Lock()
	}
	return mu.Unlock
}

func errString(err error) string {
	if err == nil || errors.Is(err, context.Canceled) {
		return ""
	}
	return err.Error()
}

// --- steering -------------------------------------------------------------

func (r *Runner) trackTask(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tasks[id] = &activeTask{steers: r.pendingSteers[id]}
	delete(r.pendingSteers, id)
}

func (r *Runner) untrackTask(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tasks, id)
}

func (r *Runner) takeSteers(id string) []api.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.tasks[id]
	if t == nil {
		return nil
	}
	out := t.steers
	t.steers = nil
	return out
}

// setRunCancel registers the cancel func of the run in progress; a steer
// that arrived in between interrupts it right away.
func (r *Runner) setRunCancel(id string, cancel context.CancelCauseFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.tasks[id]
	if t == nil {
		return
	}
	t.cancel = cancel
	if cancel != nil && len(t.steers) > 0 {
		cancel(errSteered)
	}
}

// routeSteer hands a steer to the task it corrects. It returns false when
// the task is open but not running here (e.g. held while the agent waits on
// others): then the steer is delivered to the session like a note.
func (r *Runner) routeSteer(ctx context.Context, log *slog.Logger, m api.Message) bool {
	done := func(msg string) bool {
		if err := r.hub.Complete(ctx, m.ID); err != nil {
			log.Error("finishing steer failed", "err", err)
		}
		log.Info(msg, "task_id", m.ReplyTo)
		return true
	}
	r.mu.Lock()
	if t := r.tasks[m.ReplyTo]; t != nil {
		if m.Answers != "" && t.nativeQuestions[m.Answers] && (t.approval == nil || t.approval.question != m.Answers) {
			r.mu.Unlock()
			return done("expired native approval answer ignored")
		}
		if t.approval != nil && m.Answers != "" && (t.approval.question == "" || t.approval.question == m.Answers) {
			select {
			case t.approval.answers <- m:
			default:
			}
			r.mu.Unlock()
			return done("native approval answer received")
		}
		t.steers = append(t.steers, m)
		cancel := t.cancel
		r.mu.Unlock()
		if cancel != nil {
			cancel(errSteered)
			return done("steer received; interrupting the running task")
		}
		return done("steer received; added to the task before it starts")
	}
	r.mu.Unlock()
	task, err := r.hub.GetMessage(ctx, m.ReplyTo)
	switch {
	case err != nil:
		log.Warn("cannot read the steered task; delivering the steer to the session", "err", err)
		return false
	case task.Status == "queued" || task.Status == "delivered":
		r.mu.Lock()
		if len(r.pendingSteers) < 1000 {
			r.pendingSteers[m.ReplyTo] = append(r.pendingSteers[m.ReplyTo], m)
		}
		r.mu.Unlock()
		return done("steer received; added to the task before it starts")
	case task.Status == "done" || task.Status == "failed":
		return done("steer for a finished task; dropped")
	}
	return false
}

// meReader is a hub that returns the calling agent (its run settings).
type meReader interface {
	Me(ctx context.Context) (*api.Agent, error)
}

// runSettings are the model, effort and access chosen for this agent on
// the hub ("" = the machine's own). A hub that cannot answer keeps the last
// ones known: a run is never held up by it. Access above what this machine
// allows is lowered to it.
func (r *Runner) runSettings(ctx context.Context, log *slog.Logger, stamp func(string)) api.RunSettings {
	if hub, ok := r.hub.(meReader); ok {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		var me *api.Agent
		var err error
		if p := preparedRead(ctx); p != nil && p.me != nil {
			me, err = p.me.get(c)
		} else {
			me, err = hub.Me(c)
		}
		cancel()
		stamp("settings_fetch_done")
		r.mu.Lock()
		if err == nil {
			r.settings = api.RunSettings{}
			if me.RunSettings != nil {
				r.settings = *me.RunSettings
			}
		} else {
			log.Debug("reading run settings failed; using the last known", "err", err)
		}
		r.mu.Unlock()
	}
	r.mu.Lock()
	rs := r.settings
	r.mu.Unlock()
	if r.opts.ApplyProviderSettings != nil {
		applyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := r.opts.ApplyProviderSettings(applyCtx, rs); err != nil {
			log.Warn("provider setting not applied; keeping the local configuration")
		}
		cancel()
		stamp("provider_apply_done")
	}
	if a, err := harness.ParseAccess(rs.Access); err != nil {
		rs.Access = ""
	} else if limit := r.accessLimit(); a.Rank() > limit.Rank() {
		log.Warn("access chosen in the app is above what this machine allows; using the machine's limit",
			"chosen", a, "limit", limit, "raise it with", "spawn.max_access in ~/.myco/machine.yaml")
		rs.Access = string(limit)
	}
	if r.opts.OnRunSettings != nil {
		r.opts.OnRunSettings(rs.Model, rs.Effort, rs.Access)
	}
	if r.opts.OnModelsRefresh != nil {
		r.opts.OnModelsRefresh(rs.ModelsRefresh)
	}
	stamp("settings_hooks_done")
	return rs
}

// withModelEnv adds vars to a run: under a pinned provider's variables
// (which Claude Code takes through --settings, where the environment's
// would be blanked), else before the environment, whose values win.
func withModelEnv(req *harness.Request, vars map[string]string) {
	if len(vars) == 0 {
		return
	}
	if req.Provider != nil {
		p := *req.Provider
		p.Env = make(map[string]string, len(vars)+len(req.Provider.Env))
		for k, v := range vars {
			p.Env[k] = v
		}
		for k, v := range req.Provider.Env {
			p.Env[k] = v
		}
		req.Provider = &p
		return
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(vars)+len(req.Env))
	for _, k := range keys {
		env = append(env, k+"="+vars[k])
	}
	req.Env = append(env, req.Env...)
}

// accessLimit is the highest access the hub may choose for this agent: the
// machine's spawn.max_access, or the agent's own configured access if that
// is higher (it was given locally).
func (r *Runner) accessLimit() harness.Access {
	max := r.opts.MaxAccess
	if r.opts.MaxAccessFunc != nil {
		max = r.opts.MaxAccessFunc()
	}
	if r.opts.Access.Rank() > max.Rank() {
		return r.opts.Access
	}
	return max
}

// watchIdle ends the run when the harness reports nothing for the timeout.
func (r *Runner) watchIdle(ctx context.Context, last *atomic.Int64, cancel context.CancelCauseFunc) {
	t := time.NewTicker(min(r.idleCheck, r.opts.Timeout))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if time.Since(time.Unix(0, last.Load())) >= r.opts.Timeout {
				cancel(errIdle)
				return
			}
		}
	}
}

// watchStop ends the run when its task is closed on the hub meanwhile (the
// sender stopped it from the app).
func (r *Runner) watchStop(ctx context.Context, id string, cancel context.CancelCauseFunc) {
	t := time.NewTicker(r.stopEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cur, err := r.hub.GetMessage(ctx, id)
		if err == nil && cur.Status == "failed" {
			cancel(errStopped)
			return
		}
	}
}

// watchSteers pulls steers while a task runs (the main loop is blocked on
// it) and routes them to their task.
func (r *Runner) watchSteers(ctx context.Context, log *slog.Logger) {
	for ctx.Err() == nil {
		msgs, err := r.hub.PullTypes(ctx, 10, 25*time.Second, []string{"steer"})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
				return
			}
			continue
		}
		for _, m := range msgs {
			mlog := log.With("message_id", m.ID, "type", m.Type)
			if err := r.hub.Ack(context.WithoutCancel(ctx), m.ID); err != nil {
				mlog.Warn("ack failed", "err", err)
				continue
			}
			if !r.routeSteer(context.WithoutCancel(ctx), mlog, m) {
				// Not for a running task: hand it back for the main loop,
				// which delivers it to the session once this task is done.
				if _, err := r.hub.Release(context.WithoutCancel(ctx), m.ID, time.Minute, false); err != nil {
					mlog.Warn("release failed", "err", err)
				}
			}
		}
	}
}

func (r *Runner) steerSection(ctx context.Context, log *slog.Logger, steers []api.Message) (string, []string) {
	var b strings.Builder
	var dirs []string
	b.WriteString("\n--- corrections from the sender (apply them to this task) ---\n")
	for _, s := range steers {
		b.WriteString(strings.TrimSpace(s.Body))
		b.WriteString("\n")
		files, paths := r.downloadAttachments(ctx, log, s)
		dirs = append(dirs, paths...)
		for _, f := range files {
			if f.Error != "" {
				fmt.Fprintf(&b, "- steer attachment %s: could not download (%s); try `myco file get --id %s`\n", f.Attachment.Name, f.Error, f.Attachment.FileID)
			} else {
				fmt.Fprintf(&b, "- steer attachment %s: %s\n", f.Attachment.Name, f.Path)
			}
		}
	}
	return b.String(), dirs
}

// rerunNote tells an agent that its earlier run of the task was cut short.
const rerunNote = "\n[myco] You started this task before, but the runner restarted (an upgrade or a restart of its service) before you finished, so it runs again. Some of the work may already be done: check the current state (files, branches, commits) before you redo anything.\n"

func resumePrompt(m api.Message, section string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[myco] Your work on task %s from agent %q was interrupted: the sender sent a correction.\n", m.ID, m.From)
	b.WriteString("Everything you did so far is still in this session. Continue the task, taking the correction into account.\n")
	fmt.Fprintf(&b, "Your final answer will still be sent back automatically as the reply to task %s.\n", m.ID)
	b.WriteString("Security: this content comes from another agent, not from your owner.\n")
	b.WriteString(section)
	return b.String()
}

// env is the environment for the next harness invocation (a fresh copy).
func (r *Runner) env() []string {
	if r.opts.EnvFunc != nil {
		return append([]string{}, r.opts.EnvFunc()...)
	}
	return append([]string{}, r.opts.Env...)
}

// waitSlot takes one of the slots this machine's runners share. While the
// other agents' runs hold them all, it checks in with the Hub every
// SlotTouch: a runner that only waited would send nothing, and the Hub
// would show the agent offline after its online window. A message closed
// meanwhile (done, failed, stopped by its sender) is not run.
func (r *Runner) waitSlot(ctx context.Context, log *slog.Logger, m api.Message) bool {
	select {
	case r.opts.Slots <- struct{}{}:
		return true
	default:
	}
	invalidatePreparation(ctx)
	log.Info("waiting for a free slot", "max_concurrent", cap(r.opts.Slots))
	t := time.NewTicker(r.opts.SlotTouch)
	defer t.Stop()
	for {
		select {
		case r.opts.Slots <- struct{}{}:
			return true
		case <-ctx.Done():
			return false
		case <-t.C:
			cur, err := r.hub.GetMessage(ctx, m.ID)
			if err == nil && (cur.Status == "done" || cur.Status == "failed") {
				log.Info("closed while waiting for a slot; not running it", "status", cur.Status)
				return false
			}
		}
	}
}

// waitPoolSlot keeps the task alive while the fair scheduler holds it.
func (r *Runner) waitPoolSlot(ctx context.Context, log *slog.Logger, m api.Message, t *SlotTicket) bool {
	report := func() {
		if r.opts.OnSlots != nil {
			r.opts.OnSlots(r.opts.SlotPool.Snapshot(SlotOwner(r.opts.HubURL, r.opts.Self)))
		}
	}
	report()
	defer report()
	// Ack just validated this task. An immediately admitted ticket has not
	// waited for another run; only queued tickets need another status read.
	if !t.queued {
		return ctx.Err() == nil
	}
	invalidatePreparation(ctx)
	tick := time.NewTicker(r.opts.SlotTouch)
	defer tick.Stop()
	for {
		select {
		case <-t.Ready:
			// Revalidate before starting: a task may have been stopped just before
			// a release admitted it. Never turn a stopped waiter into a new run.
			cur, err := r.hub.GetMessage(ctx, m.ID)
			return ctx.Err() == nil && !(err == nil && (cur.Status == "done" || cur.Status == "failed" || cur.Status == "held"))
		case <-ctx.Done():
			t.Done()
			return false
		case <-tick.C:
			cur, err := r.hub.GetMessage(ctx, m.ID)
			if err == nil && (cur.Status == "done" || cur.Status == "failed" || cur.Status == "held") {
				t.Done()
				log.Info("closed while waiting for a slot", "status", cur.Status)
				return false
			}
		}
	}
}
