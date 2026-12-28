package domain

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Machine is a computer, server or cloud environment that agents run on.
// It is identified by a fingerprint the machine computes from its own
// stable ID (only a hash reaches the hub), so adding the same device again,
// or changing its host name, never creates a second machine.
type Machine struct {
	ID              string
	FingerprintHash string
	Name            string
	Hostname        string
	OS              string
	Arch            string
	MycoVersion     string
	CreatedAt       time.Time
	LastSeenAt      time.Time
	// Owner is the member whose machine this is (from the link it joined with).
	Owner string
	// ConfirmedOwner is the owner the computer itself agreed to: the owner
	// of the link its machine node joined with, or one confirmed there
	// (myco machine owner confirm). An administrator's transfer on the hub
	// changes Owner only; until the computer confirms it, Owner may not
	// widen what the machine exposes (spawn.dirs) or use the other
	// owner-only controls.
	ConfirmedOwner string
	// NodeID is the id of the machine node agent that speaks for this
	// computer: the one that claimed it, which only a node whose join link
	// owner is the machine's owner (or a node of a machine nobody owns)
	// can. Another machine node cannot report it, confirm its owner or
	// become its spawn node. A node re-created under the same name is
	// another agent; once the node is gone, a matching node claims it anew.
	NodeID string
	// ServiceManager is how its runner was set up to run in the background
	// (launchd, systemd, systemd-system, windows-logon, detached, none),
	// and ServiceError why that failed, as the computer last said (at join,
	// or a later install). Both "" when it never said (older myco).
	ServiceManager string
	ServiceError   string
}

// OwnerUnconfirmed reports an owner the computer has not agreed to.
func (m *Machine) OwnerUnconfirmed() bool { return m != nil && m.Owner != m.ConfirmedOwner }

// OwnedBy reports whether member is the machine's owner as the computer
// itself agreed to.
func (m *Machine) OwnedBy(member string) bool {
	return m != nil && member != "" && m.Owner == member && m.ConfirmedOwner == member
}

// MachineReport is what a runner says about its machine.
type MachineReport struct {
	Fingerprint string // already hashed by the machine
	Name        string // suggested display name (the name it joined with)
	Hostname    string
	OS          string
	Arch        string
	MycoVersion string
	// Service, when set, replaces the machine's background-service state;
	// nil leaves it as it was (a runner's report, older myco).
	Service *MachineService
}

// MachineService is the background runner's setup on a computer.
type MachineService struct {
	Manager string
	Error   string
}

// Validate checks a report's sizes and the fingerprint's shape.
func (r MachineReport) Validate() error {
	if len(r.Fingerprint) < 16 || len(r.Fingerprint) > 128 {
		return Errf(CodeInvalidArgument, "machine fingerprint must be 16-128 characters")
	}
	for _, s := range []string{r.Name, r.Hostname, r.OS, r.Arch, r.MycoVersion} {
		if len(s) > 200 || strings.ContainsAny(s, "\x00\n\r") {
			return Errf(CodeInvalidArgument, "machine fields must be single lines under 200 characters")
		}
	}
	if r.Service != nil {
		if len(r.Service.Manager) > 40 || strings.ContainsAny(r.Service.Manager, "\x00\n\r") || len(r.Service.Error) > 1000 || strings.ContainsRune(r.Service.Error, 0) {
			return Errf(CodeInvalidArgument, "machine service fields are too long")
		}
	}
	return nil
}

// MachineRepository persists machines.
type MachineRepository interface {
	Create(ctx context.Context, m *Machine) error
	Save(ctx context.Context, m *Machine) error
	Get(ctx context.Context, id string) (*Machine, error)
	GetByFingerprint(ctx context.Context, hash string) (*Machine, error)
	List(ctx context.Context) ([]*Machine, error)
	Delete(ctx context.Context, id string) error
}

// Runtime is what an agent runs on: its CLI, the CLI's version and model,
// and the permission level, as reported by its runner.
type Runtime struct {
	// QuotaReportedAt is assigned by the Hub use case, never decoded from JSON.
	QuotaReportedAt time.Time `json:"-"`
	// Account is a private, locally reported email identity hint (not authentication).
	Account string `json:"account,omitempty"`
	// AccountIDHash is a private SHA256 stable-ID hint; input only in the API.
	AccountIDHash string `json:"account_id_hash,omitempty"`

	MachineHealth   string    `json:"machine_health,omitempty"`
	RunnerInstance  string    `json:"runner_instance,omitempty"`
	RestartingUntil time.Time `json:"restarting_until,omitzero"`
	// RunnerSlots is JSON, like Models, to keep Runtime comparable.
	RunnerSlots string `json:"runner_slots,omitempty"`
	CLI         string `json:"cli,omitempty"`
	CLIVersion  string `json:"cli_version,omitempty"`
	Model       string `json:"model,omitempty"`
	ModelSource string `json:"model_source,omitempty"` // configured | cli-config | observed | default
	Access      string `json:"access,omitempty"`
	// Provider is the model provider's display name; ProviderSource is
	// pinned | machine | env_file | missing.
	Provider       string `json:"provider,omitempty"`
	ProviderSource string `json:"provider_source,omitempty"`
	// ProviderHost is only the effective endpoint host and port, never URL credentials or a path.
	ProviderHost string `json:"provider_host,omitempty"`
	Providers    string `json:"providers,omitempty"`
	// ProviderVendor is who serves its model: anthropic, openai, or a third
	// party's host name (never a key, path or port); "" from older runners.
	ProviderVendor string `json:"provider_vendor,omitempty"`
	// CLIProviders, from a machine node, is each agent CLI's vendor and
	// known models there, as JSON (EncodeCLIProviders) to stay comparable.
	CLIProviders string `json:"cli_providers,omitempty"`
	// Effort is the reasoning effort the CLI runs with; EffortSource is
	// app (the agent's run settings), self (the agent reported it) or "".
	Effort       string `json:"effort,omitempty"`
	EffortSource string `json:"effort_source,omitempty"`
	// MaxAccess is the highest access its machine lets the hub set.
	MaxAccess string `json:"max_access,omitempty"`
	// Quota is the account's usage limits as the CLI last reported them
	// (nil until a run reported any).
	Quota *Quota `json:"quota,omitempty"`
	// Features are what the agent's runner supports beyond the basics
	//, space-separated, so that the
	// struct stays comparable; "" from runners that predate them.
	Features string `json:"features,omitempty"`
	// Away is why the runner went offline ("stopped"), Env where it runs
	// ("wsl"); see api.Runtime.
	Away string `json:"away,omitempty"`
	Env  string `json:"env,omitempty"`
	// Models are the models its CLI offers on that computer, as JSON
	// (EncodeModels), so that the struct stays comparable; "" when it did
	// not say (Claude Code, older runners).
	Models string `json:"models,omitempty"`
	// ModelsFrom is where Models came from (provider, catalog, cli) and
	// ModelsAt when the provider listed them.
	ModelsFrom string    `json:"models_from,omitempty"`
	ModelsAt   time.Time `json:"models_at,omitzero"`
	// Tools is the secret-free project inventory as JSON; kept comparable
	// like Models because Runtime is compared before database updates.
	Tools string `json:"tools,omitempty"`
}

// RuntimeModel is a model a CLI offers: its id, display name and the
// reasoning efforts it supports.
type RuntimeModel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Efforts []string `json:"efforts,omitempty"`
}

// MaxRuntimeModels bounds the models a runtime keeps.
const MaxRuntimeModels = 100

// EncodeModels keeps a sane list of models (ids and names of at most 80
// characters, at most MaxRuntimeModels) as JSON; "" for none.
func EncodeModels(ms []RuntimeModel) string {
	var keep []RuntimeModel
	seen := map[string]bool{}
	for _, m := range ms {
		m.ID, m.Name = strings.TrimSpace(m.ID), strings.TrimSpace(m.Name)
		if m.ID == "" || len(m.ID) > 80 || len(m.Name) > 80 || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		var ef []string
		for _, e := range m.Efforts {
			if e != "" && len(e) <= 20 && len(ef) < 10 {
				ef = append(ef, e)
			}
		}
		m.Efforts = ef
		keep = append(keep, m)
		if len(keep) == MaxRuntimeModels {
			break
		}
	}
	if len(keep) == 0 {
		return ""
	}
	b, _ := json.Marshal(keep)
	return string(b)
}

// ModelList is Models decoded.
func (r Runtime) ModelList() []RuntimeModel {
	if r.Models == "" {
		return nil
	}
	var out []RuntimeModel
	_ = json.Unmarshal([]byte(r.Models), &out)
	return out
}

// Quota is a CLI account's usage limits at one moment.
type Quota struct {
	ReportedBy string    `json:"-"`
	ReportedAt time.Time `json:"-"`
	Shared     bool      `json:"shared,omitempty"`
	SharedAt   time.Time `json:"shared_at,omitzero"`
	Provider   string    `json:"provider,omitempty"`
	ProfileRef string    `json:"profile_ref,omitempty"`
	MachineID  string    `json:"machine_id,omitempty"`
	SourceKind string    `json:"source_kind,omitempty"`
	Status     string    `json:"status,omitempty"`
	CheckedAt  time.Time `json:"checked_at,omitzero"`
	ErrorCode  string    `json:"error_code,omitempty"`
	Plan       string    `json:"plan,omitempty"`

	// Source is the CLI that reported it: claude or codex.
	Source  string        `json:"source"`
	At      time.Time     `json:"at"`
	Windows []QuotaWindow `json:"windows"`
}

// QuotaMaxAge is how old an observation may be and still be acted on: by
// then the account may have reset, or the session may be gone.
const QuotaMaxAge = time.Hour

// QuotaObservedAt is when the numbers themselves were observed. A runner's
// shared snapshot may keep a weekly window's older observation time on
// purpose, so where it has a profile the collection time is the freshness
// signal; a session report carries the time it observed.
func QuotaObservedAt(q *Quota) time.Time {
	if q.ProfileRef != "" {
		return q.CheckedAt
	}
	return q.At
}

// QuotaStatusAt is the status a reader may act on at now. A snapshot nobody
// refreshed within QuotaMaxAge is unknown, whatever it last said; a status
// that is not ok is kept as it is. Pickers, fork checks and the App all read
// this, so none of them act on an hour-old "ok".
func QuotaStatusAt(q *Quota, now time.Time) string {
	if q == nil {
		return ""
	}
	if q.Status != "" && q.Status != "ok" {
		return q.Status
	}
	at := QuotaObservedAt(q)
	if at.IsZero() || now.Sub(at) > QuotaMaxAge {
		return "unknown"
	}
	return q.Status
}

// QuotaBalance is a key spending allowance, separate from timed windows.
type QuotaBalance struct {
	Currency  string   `json:"currency"`
	Limit     *float64 `json:"limit,omitempty"`
	Remaining *float64 `json:"remaining,omitempty"`
	Unlimited bool     `json:"unlimited,omitempty"`
}

// QuotaWindow is one limit: Used is the share spent (0..1).
type QuotaWindow struct {
	Balance     *QuotaBalance `json:"balance,omitempty"`
	DurationSec int           `json:"duration_sec,omitempty"`
	ModelScope  string        `json:"model_scope,omitempty"`
	// Name: five_hour, seven_day (Claude Code), primary, secondary (Codex).
	Name string `json:"name"`
	// Label describes the window when its name does not, e.g. "5h" or "7d".
	Label    string     `json:"label,omitempty"`
	Used     float64    `json:"used"`
	ResetsAt *time.Time `json:"resets_at,omitempty"`
	// Status: allowed, or why work is refused (e.g. rejected, limit reached).
	Status string `json:"status,omitempty"`
}

// RunSettings choose how an agent's runner starts its CLI; "" follows the
// machine's own settings.
// EncryptedProvider contains only a signed e2e envelope for the target agent.
type EncryptedProvider struct {
	ID   string `json:"id"`
	From string `json:"from"`
	Body string `json:"body"`
}

type RunSettings struct {
	Provider          *string            `json:"provider,omitempty"`
	ProviderEncrypted *EncryptedProvider `json:"provider_encrypted,omitempty"`
	// ProviderHub is a custom provider the hub keeps for the agent (i119,
	// with end-to-end encryption off), until its runner has it.
	ProviderHub *HubProvider `json:"provider_hub,omitempty"`
	Model       string       `json:"model,omitempty"`
	Effort      string       `json:"effort,omitempty"`
	// MCPTools lets headless runs use configured MCP servers outside full access.
	// Only the agent's owner may choose this; false preserves the old behavior.
	MCPTools bool `json:"mcp_tools,omitempty"`
	// Access is the permission level (readonly, workspace or full). Only the
	// agent's owner sets it, and its machine caps it (spawn.max_access).
	Access string `json:"access,omitempty"`
	// ModelsRefresh is the App's last request to list the provider's
	// models again (a time); the runner asks when it changes.
	ModelsRefresh string `json:"models_refresh,omitempty"`
	// ProviderRef is the member's model provider a custom provider came
	// from, and its key's version (i115); zero when none.
	ProviderRef ProviderRef `json:"provider_ref,omitzero"`
}

// HubProvider is a custom provider the hub keeps for an agent, with the
// workspace's end-to-end encryption off (i119). Its runner fetches it from
// the hub (GET /v1/me/provider-material) and acknowledges it like a sealed
// one; the agent's settings never show the key, nor this.
type HubProvider struct {
	// ID names the request (acknowledged when applied).
	ID string `json:"id"`
	// From is who set it: "@console:<the agent's owner>".
	From string `json:"from"`
	// Ref: the settings are this model provider's (its key now); else
	// Sealed holds them (an address and key given for this agent alone),
	// sealed with the workspace's key for this agent and request.
	Ref    ProviderRef `json:"ref,omitzero"`
	Model  string      `json:"model,omitempty"`
	Sealed string      `json:"sealed,omitempty"`
}

// HubProviderPurpose binds a provider sealed by the hub for an agent to
// that agent and request.
func HubProviderPurpose(agent, id string) string { return "agent-provider|" + agent + "|" + id }

// ProviderRef points at a model provider and a version of its key.
type ProviderRef struct {
	ID         string `json:"id,omitempty"`
	KeyVersion int    `json:"key_version,omitempty"`
}

// Accesses are the permission levels, lowest first.
var Accesses = []string{"readonly", "workspace", "full"}

// Efforts are the reasoning efforts each CLI takes.
var Efforts = map[string][]string{
	"claude": {"low", "medium", "high", "xhigh", "max"},
	"codex":  {"minimal", "low", "medium", "high", "xhigh"},
}

// Validate checks the settings for an agent on harness h.
func (rs RunSettings) Validate(h string) error {
	if rs.Provider != nil {
		p := *rs.Provider
		if h != "claude" && h != "codex" {
			return Errf(CodeInvalidArgument, "provider settings require Claude Code or Codex")
		}
		if len(p) > 200 || strings.ContainsAny(p, "\x00\r\n\t ") || (p != "" && p != "clear" && p != "custom" && !(strings.HasPrefix(p, "cc-switch:") && len(p) > 10)) {
			return Errf(CodeInvalidArgument, "invalid provider reference")
		}
	}
	if rs.ProviderEncrypted != nil {
		e := rs.ProviderEncrypted
		if rs.Provider == nil || *rs.Provider != "custom" || len(e.ID) < 16 || len(e.ID) > 80 || len(e.From) > 200 || !strings.HasPrefix(e.From, "@console:") || len(e.Body) > 65536 || !strings.HasPrefix(e.Body, "myco-e2e:v1:") {
			return Errf(CodeInvalidArgument, "invalid encrypted provider request")
		}
		for _, v := range []string{e.ID, e.From} {
			if strings.ContainsAny(v, "\r\n\x00") {
				return Errf(CodeInvalidArgument, "invalid encrypted provider request")
			}
		}
	}
	if rs.ProviderHub != nil {
		e := rs.ProviderHub
		bad := rs.Provider == nil || *rs.Provider != "custom" || rs.ProviderEncrypted != nil || len(e.ID) < 16 || len(e.ID) > 80 ||
			len(e.From) > 200 || !strings.HasPrefix(e.From, "@console:") || strings.ContainsAny(e.ID+e.From+e.Model+e.Ref.ID, "\r\n\x00 \t") ||
			len(e.Model) > 80 || len(e.Sealed) > 65536 || (e.Ref.ID == "") == (e.Sealed == "") ||
			(e.Sealed != "" && !strings.HasPrefix(e.Sealed, "myco-hub:v1:")) || (e.Ref.ID != "" && e.Ref.KeyVersion < 1)
		if bad {
			return Errf(CodeInvalidArgument, "invalid provider request")
		}
	}
	for _, s := range []string{rs.Model, rs.Effort} {
		if len(s) > 80 || strings.ContainsAny(s, "\x00\n\r \t") {
			return Errf(CodeInvalidArgument, "model and effort must be single words under 80 characters")
		}
	}
	if rs.Access != "" && !slices.Contains(Accesses, rs.Access) {
		return Errf(CodeInvalidArgument, "access %q is not one of %s", rs.Access, strings.Join(Accesses, ", "))
	}
	if rs.Effort == "" {
		return nil
	}
	allowed, ok := Efforts[h]
	if !ok {
		return Errf(CodeInvalidArgument, "%s agents have no reasoning effort setting", orNone(h)).
			WithSuggestion("set only the model, or leave the effort empty")
	}
	if !slices.Contains(allowed, rs.Effort) {
		return Errf(CodeInvalidArgument, "effort %q is not one of %s for %s", rs.Effort, strings.Join(allowed, ", "), h)
	}
	return nil
}

func orNone(h string) string {
	if h == "" {
		return "these"
	}
	return h
}

// Validate keeps runtime fields short single lines.
func (r Runtime) Validate() error {
	if r.AccountIDHash != "" && !regexpAccountHash.MatchString(r.AccountIDHash) {
		return Errf(CodeInvalidArgument, "invalid account identity hash")
	}
	if len(r.Account) > 320 || strings.ContainsAny(r.Account, "\x00\n\r\t") {
		return Errf(CodeInvalidArgument, "invalid runtime account")
	}

	if err := r.Quota.Validate(); err != nil {
		return err
	}
	if len(r.MachineHealth) > 32768 {
		return Errf(CodeInvalidArgument, "machine health report is too large")
	}
	if r.MachineHealth != "" {
		var h MachineHealth
		if err := json.Unmarshal([]byte(r.MachineHealth), &h); err != nil {
			return Errf(CodeInvalidArgument, "invalid machine health report")
		}
		if err := h.Validate(); err != nil {
			return err
		}
	}

	if len(r.Providers) > 32768 {
		return Errf(CodeInvalidArgument, "provider inventory too large")
	}
	for _, s := range []string{r.CLI, r.CLIVersion, r.Model, r.ModelSource, r.Access, r.Provider, r.ProviderSource, r.ProviderHost, r.ProviderVendor, r.Effort, r.EffortSource, r.MaxAccess, r.Away, r.Env, r.RunnerInstance} {
		if len(s) > 120 || strings.ContainsAny(s, "\x00\n\r") {
			return Errf(CodeInvalidArgument, "runtime fields must be single lines under 120 characters")
		}
	}
	if len(r.Features) > 400 || strings.ContainsAny(r.Features, "\x00\n\r\t") {
		return Errf(CodeInvalidArgument, "runtime features must be short names")
	}
	if len(r.CLIProviders) > 65536 {
		return Errf(CodeInvalidArgument, "runtime provider report is too large")
	}
	if len(r.RunnerSlots) > 32768 {
		return Errf(CodeInvalidArgument, "runtime slot report is too large")
	}
	if len(r.Tools) > 65536 {
		return Errf(CodeInvalidArgument, "runtime tool inventory is too large")
	}
	return nil
}

// FeatureList is the runtime's features as a list (nil when none).
func (r Runtime) FeatureList() []string {
	if r.Features == "" {
		return nil
	}
	return strings.Fields(r.Features)
}

// JoinFeatures keeps the feature names that look like names (lower case
// letters, digits and underscores, at most 40 characters), each once, in
// order, joined by spaces.
func JoinFeatures(names []string) string {
	var out []string
	seen := map[string]bool{}
	for _, n := range names {
		ok := n != "" && len(n) <= 40
		for _, c := range n {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
				ok = false
			}
		}
		if ok && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return strings.Join(out, " ")
}

// Agent kinds, derived from the harness.
const (
	KindAgent   = "agent"   // an AI agent session (claude, codex, ...)
	KindShell   = "shell"   // exec / shell nodes
	KindHuman   = "human"   // a person (no harness)
	KindMachine = "machine" // a machine's node for starting sessions: not a node to people
)

// Kind classifies the agent by its harness.
func (a *Agent) Kind() string {
	switch a.Binding.Harness {
	case "machine":
		return KindMachine
	case "exec", "shell":
		return KindShell
	case "":
		return KindHuman
	}
	return KindAgent
}

// InCloud reports whether the agent is a hosted cloud session (claude.ai,
// Codex cloud, ...): it runs in a temporary sandbox, not on a machine the
// network knows, and nothing else can be started there.
func (a *Agent) InCloud() bool {
	return strings.HasSuffix(a.Binding.Harness, "-cloud") || strings.HasPrefix(a.Binding.Environment, "claude-cloud")
}

// RestartLease bounds planned outages even if a service never returns.
const RestartLease = 90 * time.Second

func (r Runtime) Updating(now time.Time) bool {
	return r.Away == "updating" && r.RestartingUntil.After(now) && !r.RestartingUntil.After(now.Add(RestartLease))
}
