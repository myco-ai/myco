// Package harness abstracts the agent CLIs (Claude Code, Codex, any shell
// command) that a runner invokes to process a message. New harnesses plug in
// by implementing Harness and registering a Factory.
package harness

import (
	"context"
	"errors"
	"fmt"
	"github.com/myco-ai/myco/internal/mcp"
	"sort"
	"sync"
	"time"
)

// ErrSessionBusy means the session is in use by another process (typically a
// human in the interactive UI). Runners retry later instead of failing.
var ErrSessionBusy = errors.New("session is busy")

// BusyProber is implemented by harnesses that can tell when a session was
// last written by anyone (e.g. from its transcript file). The runner uses it
// to avoid writing into a session a human is using right now.
type BusyProber interface {
	// LastActivity returns the last time sessionID's transcript changed,
	// and false if the transcript cannot be found.
	LastActivity(sessionID string) (time.Time, bool)
}

// Request is one invocation of a harness.
type Request struct {
	// MCP contains private, per-turn overlays, never serialized in task metadata.
	MCP []mcp.Server `json:"-"`
	// Prompt is the full text handed to the agent CLI.
	Prompt string
	// SessionID resumes a previous conversation when non-empty and the
	// harness supports sessions.
	SessionID string
	// Fork copies SessionID into a new session instead of resuming it (the
	// original is left untouched); Result.SessionID is the copy. Harnesses
	// that cannot fork return ErrForkUnsupported.
	Fork bool
	// EphemeralFork is reserved for isolated, non-persisting AsideRunner calls.
	EphemeralFork bool `json:"-"`
	// Workdir is the working directory for the process.
	Workdir string
	// Env holds extra KEY=VALUE pairs (MYCO_* context) for the process.
	Env []string
	// ExtraDirs are directories the agent must be able to read (e.g.
	// downloaded attachments outside the workdir).
	ExtraDirs []string
	// Body, From and Type are the raw message, for harnesses that act on
	// it directly instead of on a prompt (see CommandExecutor).
	Body string
	From string
	Type string
	// GrantedBy is the message's: why the hub admitted a sender its
	// recipient does not list ("project:<name>"; "" otherwise).
	GrantedBy string
	// Provider, when set, pins the model provider for this run: variables
	// that must win over the CLI's own configuration (Claude Code's
	// settings.json env beats the process environment). Harnesses without a
	// stronger channel add them to the process environment.
	Provider *ProviderSettings
	// Model and Effort, when set, override the harness's configured model
	// and the CLI's reasoning effort for this run (the agent's run settings).
	Model  string
	Effort string
	// Access, when set, replaces the harness's configured access for this
	// run (the owner's choice in the app, already capped by the machine).
	Access Access
	// MCPTools allows configured MCP servers in headless workspace/readonly runs.
	MCPTools bool
	// NativeApprovalPolicy and OnNativeApproval apply only to a runner's current
	// invocation. Each retry must call the handler again; never cache approval.
	NativeApprovalPolicy NativeApprovalPolicy  `json:"-"`
	OnNativeApproval     NativeApprovalHandler `json:"-"`
	// OnEvent, when set, gets the run's steps as they happen (what the
	// agent says, thinks and does), for the live view in the app. Harnesses
	// that cannot tell leave it uncalled. It may be called from several goroutines.
	OnEvent func(Event)
	// OnTiming receives content-free lifecycle milestones, never model text or
	// credentials. A session announcement does not prove history is restored.
	OnTiming func(stage string)
	// RoleGuard, when set, keeps a project coordinator's session from
	// changing the project's code itself (see RoleGuard).
	RoleGuard *RoleGuard `json:"-"`
}

// RoleGuard limits a project coordinator's session: coordinators hand code
// changes to members. Claude Code runs Hook before file edits and Bash and
// refuses what it rejects, with its reason; Codex works in a read-only
// sandbox that can still reach the network (the hub), unless Unlocked.
type RoleGuard struct {
	Project string
	// Hook is the shell command of Claude Code's PreToolUse hook (myco
	// agent runtime coordinator-guard): it reads the tool call on stdin
	// and asks the hub whether the project's owner lifted the limits.
	Hook string
	// Unlocked: the owner lifted the limits when the turn started (Codex
	// cannot ask during a turn).
	Unlocked bool
}

// GuardToolMatcher is the PreToolUse matcher of Claude Code's tools that
// RoleGuard.Hook checks.
const GuardToolMatcher = "Edit|MultiEdit|Write|NotebookEdit|Bash"

// Event is one step of a run.
type Event struct {
	MCPStatus *mcp.Status `json:"-"`
	// ObservedAtMS is the runner's source observation time (Unix ms), not
	// the Hub's later ingestion time. Cross-host differences need clock bounds.
	ObservedAtMS int64 `json:"observed_at_ms,omitempty"`
	// Kind: status (a bounded startup phase, see Status), text, thinking, tool, tool_result, usage, error, output (a
	// shell command's output as it runs; Stream says stdout or stderr), task
	// (a background task started or ended, see Status), or turn_end (a session followed from its file ended its turn and waits).
	Kind   string `json:"kind"`
	Stream string `json:"stream,omitempty"`
	// Text: what the agent said or thought, or the error.
	Text string `json:"text,omitempty"`
	// Tool is the tool's name; ID pairs a call with its result.
	Tool string `json:"tool,omitempty"`
	ID   string `json:"id,omitempty"`
	// Input is a short summary of the call (a command, a path, a pattern).
	Input string `json:"input,omitempty"`
	// Output is the result (tool_result), Failed whether it failed.
	Output string `json:"output,omitempty"`
	Failed bool   `json:"failed,omitempty"`
	// Status (kind status): a startup phase code; see Startup. Clients show
	// the latest phase only until model content or the run ends.
	// Status (kind task): a background task the agent started, such as a
	// helper agent or a command left running: "running", then "completed",
	// "failed" or "stopped". ID is the task, Tool its type (local_agent,
	// local_bash, ...), Input what it is for, Output its latest summary.
	Status string `json:"status,omitempty"`
	// Usage (kind usage). InputTokens preserves trace semantics: total input
	// including cache. Cache fields are subdivisions, not extra input.
	Model            string  `json:"model,omitempty"`
	CacheReadTokens  int64   `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64   `json:"cache_write_tokens,omitempty"`
	InputTokens      int64   `json:"input_tokens,omitempty"`
	OutputTokens     int64   `json:"output_tokens,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
	DurationMS       int64   `json:"duration_ms,omitempty"`
	// Quota (kind quota): the account's usage limits as the CLI reports
	// them. Not a step of the run: the runner reports it with the runtime.
	Quota *Quota `json:"-"`
}

// Quota is a CLI account's usage limits.
type Quota struct {
	At time.Time // the observation time; zero for old event sources

	Source  string
	Windows []QuotaWindow
}

// QuotaWindow is one limit; Used is the share used (0..1).
type QuotaWindow struct {
	Name, Label string
	DurationSec int
	Used        float64
	ResetsAt    time.Time // zero if unknown
	Status      string
}

// ErrAsideUnsupported is a persistent installed-capability failure, unlike a
// missing source session or a per-request isolation/configuration failure.
var ErrAsideUnsupported = errors.New("private consultation is unsupported by this installed CLI or OS sandbox")

// ErrForkUnsupported: this source/request cannot be copied safely.
var ErrForkUnsupported = errors.New("this agent CLI or installed version cannot copy (fork) a session")

// Forker marks harnesses that can copy a session (Request.Fork).
type Forker interface{ CanFork() }

// ForkChecker verifies version-dependent fork support without a model turn.
// A negative result must never fall back to resuming the source.
type ForkChecker interface {
	CheckFork(context.Context, Request) error
}

// NegotiatedForker reports its capability through fork_support events after
// initializing the real protocol connection.
type NegotiatedForker interface{ NegotiatesFork() }

// ProviderAware marks harnesses that apply Request.Provider themselves;
// for others the runner adds its variables to Request.Env.
type ProviderAware interface{ AppliesProvider() }

// ProviderSettings are a provider's variables and optional model.
type ProviderSettings struct {
	Env   map[string]string `json:"-"`
	Model string
	// ConfigArgs are CLI arguments that pin the provider (Codex: -c key=value).
	ConfigArgs []string `json:"-"`
}

// EnvList returns p's variables as KEY=VALUE pairs (nil-safe).
func (p *ProviderSettings) EnvList() []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, len(p.Env))
	for k, v := range p.Env {
		out = append(out, k+"="+v)
	}
	return out
}

// CommandExecutor marks harnesses that execute the message body itself
// (the "exec" harness) rather than handing a prompt to an agent. The runner
// only passes them tasks and refuses to start them unless the agent
// restricts its senders.
type CommandExecutor interface {
	ExecutesBody() bool
}

// Result is the outcome of an invocation.
type Result struct {
	// Output is the agent's final answer.
	Output string
	// SessionID identifies the conversation for later resumption ("" if
	// unsupported).
	SessionID string
}

// Harness runs an agent CLI.
// UnifiedMCPSupporter identifies harnesses that consume per-turn MCP overlays.
// Template harness names may look like a supported CLI without implementing it.
type UnifiedMCPSupporter interface{ UnifiedMCP() }

type Harness interface {
	Name() string
	Run(ctx context.Context, req Request) (Result, error)
}

// Preparer can initialize a transport while the runner builds the prompt.
// The request must already have the final environment, provider, permissions
// and process owner. It must not start a model turn or modify a conversation.
// Run remains responsible for reporting startup errors and choosing fallbacks.
type Preparer interface {
	Prepare(context.Context, Request) error
}

// Options configures a harness instance.
type Options struct {
	// ClientVersion is the host CLI version advertised by protocol adapters.
	// It is captured per instance so concurrent runners share no mutable metadata.
	ClientVersion string
	// ACPTransport overrides the ACP transport (stdio or streamable-http).
	ACPTransport string
	// Binary overrides the executable (e.g. a full path to claude).
	Binary string
	// Args are extra arguments appended to the harness invocation.
	Args []string
	// Command is the shell command line for the "shell" harness.
	Command string
	// Model selects the model, in the CLI's own naming ("" = CLI default).
	Model string
	// Access is the permission level; each harness maps it to CLI flags.
	Access Access
	// Template describes a CLI declaratively (the "template" harness and
	// the built-in presets).
	Template *TemplateSpec
	// Exec configures the "exec" harness.
	Exec *ExecSpec
}

// ExecSpec configures an exec node, which runs each task's body as a shell
// command and replies with an api.ExecResult.
type ExecSpec struct {
	// Allow restricts commands: each entry is an exact command or a prefix
	// ending in " *" (e.g. "git status", "systemctl status *"). When set,
	// shell metacharacters (; & | ` $ < > ( ) { } newline) are rejected so a
	// prefix cannot be chained into another command. Empty = any command.
	Allow []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	// Timeout per command (default 60s).
	Timeout string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	// MaxOutput caps stdout and stderr each, in bytes (default 64 KiB).
	MaxOutput int `yaml:"max_output,omitempty" json:"max_output,omitempty"`
	// Shell runs the command with "-c" (default /bin/sh).
	Shell string `yaml:"shell,omitempty" json:"shell,omitempty"`
	// InheritEnv lists variables copied from the runner's environment
	// (default PATH HOME USER LANG LC_ALL TZ). Nothing else is inherited:
	// in particular never the agent token.
	InheritEnv []string `yaml:"inherit_env,omitempty" json:"inherit_env,omitempty"`
	// Senders is the set of agents allowed to send commands, re-checked on
	// every message (filled from the agent's allow_from at start).
	Senders []string `yaml:"-" json:"-"`
	// CurrentSenders, if set, returns the current authorized senders, including
	// an exec node owner's console identity confirmed by the Hub. Senders is
	// the original allow_from only, used without an owner exception on failure.
	CurrentSenders func() ([]string, error) `yaml:"-" json:"-"`
	// AuditLog is a JSONL file recording every command (set by the runner).
	AuditLog string `yaml:"-" json:"-"`
}

// Access is a harness-independent permission level.
type Access string

const (
	// AccessDefault leaves the CLI's own headless defaults untouched.
	AccessDefault Access = ""
	// AccessReadonly: read files, no edits, no shell side effects.
	AccessReadonly Access = "readonly"
	// AccessWorkspace: edit inside the working directory (sandboxed where
	// the CLI supports it).
	AccessWorkspace Access = "workspace"
	// AccessFull: no approvals and no sandbox. Only for isolated machines.
	AccessFull Access = "full"
)

// AccessOr is the run's access: req.Access when set, else def.
func (r Request) AccessOr(def Access) Access {
	if r.Access != AccessDefault {
		return r.Access
	}
	return def
}

// Rank orders access levels: default 0, readonly 1, workspace 2, full 3.
func (a Access) Rank() int {
	switch a {
	case AccessReadonly:
		return 1
	case AccessWorkspace:
		return 2
	case AccessFull:
		return 3
	}
	return 0
}

// ParseAccess validates an access level.
func ParseAccess(s string) (Access, error) {
	switch a := Access(s); a {
	case AccessDefault, AccessReadonly, AccessWorkspace, AccessFull:
		return a, nil
	}
	return "", fmt.Errorf("invalid access %q (use readonly, workspace or full)", s)
}

// TemplateSpec declares how to drive a CLI without writing an adapter.
// Placeholders in Args/ResumeArgs: {prompt}, {session}, {workdir}, {model}.
// If no argument contains {prompt}, the prompt is written to stdin.
type TemplateSpec struct {
	Binary string `yaml:"binary,omitempty" json:"binary,omitempty"`
	// Args start a new session; ResumeArgs continue {session} (optional:
	// without it every message starts a fresh session).
	Args       []string `yaml:"args,omitempty" json:"args,omitempty"`
	ResumeArgs []string `yaml:"resume_args,omitempty" json:"resume_args,omitempty"`
	// ForkArgs must create a distinct session using {session}, never resume it.
	ForkArgs []string `yaml:"fork_args,omitempty" json:"fork_args,omitempty"`
	// ModelArgs are appended when a model is set, e.g. ["--model","{model}"].
	ModelArgs []string `yaml:"model_args,omitempty" json:"model_args,omitempty"`
	// AccessArgs maps an access level to extra arguments.
	AccessArgs map[Access][]string `yaml:"access_args,omitempty" json:"access_args,omitempty"`
	// Output is text (stdout is the answer), json (one object) or jsonl.
	Output string `yaml:"output,omitempty" json:"output,omitempty"`
	// Extraction rules for json/jsonl output.
	Text    *Extract `yaml:"text,omitempty" json:"text,omitempty"`
	Session *Extract `yaml:"session,omitempty" json:"session,omitempty"`
	Error   *Extract `yaml:"error,omitempty" json:"error,omitempty"`
	// SessionPattern extracts the session id from text output (regexp
	// with one group), e.g. "session: (\\S+)".
	SessionPattern string `yaml:"session_pattern,omitempty" json:"session_pattern,omitempty"`
	// VersionArgs prints the version for `myco doctor` (default --version).
	VersionArgs []string `yaml:"version_args,omitempty" json:"version_args,omitempty"`
	// Transcripts are glob patterns (with %s = session id, ~ = home) used
	// to detect a session being used elsewhere.
	Transcripts []string `yaml:"transcripts,omitempty" json:"transcripts,omitempty"`
}

// Extract picks a value from JSON events. Path is dotted (a.b.c); a value
// that is an array of content blocks is reduced to their text. When lists
// field=value conditions an event must satisfy. Append concatenates matches
// instead of keeping the last one.
type Extract struct {
	Path   string            `yaml:"path" json:"path"`
	When   map[string]string `yaml:"when,omitempty" json:"when,omitempty"`
	Append bool              `yaml:"append,omitempty" json:"append,omitempty"`
}

// Factory constructs a harness from options.
type Factory func(Options) (Harness, error)

// Registry maps harness names to factories.
type Registry struct {
	mu        sync.RWMutex
	factories map[string]Factory
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{factories: map[string]Factory{}} }

// Register adds a factory under name.
func (r *Registry) Register(name string, f Factory) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.factories[name] = f
}

// New builds the named harness.
func (r *Registry) New(name string, opts Options) (Harness, error) {
	r.mu.RLock()
	f, ok := r.factories[name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown harness %q (available: %v)", name, r.Names())
	}
	return f(opts)
}

// Names lists registered harness names, sorted.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.factories))
	for n := range r.factories {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
