package domain

import (
	"encoding/json"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Which vendor actually serves an agent's model, and whether a model asked
// for is there. A Claude Code agent whose ANTHROPIC_BASE_URL points at
// another vendor (DeepSeek, Kimi, a gateway) still says "claude", and its
// "opus" alias maps to whatever that vendor maps it to: a coordinator that
// asks for opus must be told it is not there.

// Vendors a CLI reaches without a third party.
const (
	VendorAnthropic = "anthropic"
	VendorOpenAI    = "openai"
)

// CLIProvider is what one agent CLI on a machine goes through, as its
// machine node reports it: the vendor ("anthropic", "openai", or the third
// party's host name, never a key, path or port) and the models known to be
// there (the third party's list; empty when official or unknown).
type CLIProvider struct {
	CLI    string   `json:"cli"`
	Vendor string   `json:"vendor"`
	Models []string `json:"models,omitempty"`
}

// MaxCLIProviders bounds a machine's report.
const MaxCLIProviders = 16

// EncodeCLIProviders keeps a sane report as JSON ("" for none).
func EncodeCLIProviders(in []CLIProvider) string {
	var keep []CLIProvider
	seen := map[string]bool{}
	for _, p := range in {
		p.CLI, p.Vendor = strings.TrimSpace(p.CLI), NormalizeVendor(p.Vendor)
		if p.CLI == "" || len(p.CLI) > 40 || p.Vendor == "" || seen[p.CLI] {
			continue
		}
		seen[p.CLI] = true
		var ms []string
		for _, m := range p.Models {
			if m = strings.TrimSpace(m); m != "" && len(m) <= 80 && !strings.ContainsAny(m, "\x00\n\r") && len(ms) < MaxRuntimeModels {
				ms = append(ms, m)
			}
		}
		p.Models = ms
		keep = append(keep, p)
		if len(keep) == MaxCLIProviders {
			break
		}
	}
	if len(keep) == 0 {
		return ""
	}
	b, _ := json.Marshal(keep)
	return string(b)
}

// CLIProviderList is the runtime's machine-level report (nil when none).
func (r Runtime) CLIProviderList() []CLIProvider {
	if r.CLIProviders == "" {
		return nil
	}
	var out []CLIProvider
	_ = json.Unmarshal([]byte(r.CLIProviders), &out)
	return out
}

// CLIProviderOf is the machine-level report for cli, if any.
func (r Runtime) CLIProviderOf(cli string) (CLIProvider, bool) {
	for _, p := range r.CLIProviderList() {
		if p.CLI == cli {
			return p, true
		}
	}
	return CLIProvider{}, false
}

var vendorUnsafe = regexp.MustCompile(`[^a-z0-9.\-]`)

// NormalizeVendor is a vendor as the hub keeps it: lower case, a host name
// without port, credentials or path; "" when it cannot be one.
func NormalizeVendor(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if _, rest, ok := strings.Cut(v, "://"); ok {
		v = rest
	}
	if i := strings.IndexAny(v, "/?#"); i >= 0 {
		v = v[:i]
	}
	if i := strings.LastIndex(v, "@"); i >= 0 {
		v = v[i+1:]
	}
	if h, _, err := net.SplitHostPort(v); err == nil {
		v = h
	}
	v = strings.Trim(v, "[]")
	if v == "" || len(v) > 120 || vendorUnsafe.MatchString(v) {
		return ""
	}
	return v
}

// officialHost: hosts that are the CLI's own vendor.
func officialHost(host string) (string, bool) {
	switch host {
	case "api.anthropic.com":
		return VendorAnthropic, true
	case "api.openai.com", "chatgpt.com":
		return VendorOpenAI, true
	}
	return "", false
}

// cliVendor is the vendor a CLI reaches with no base URL of its own.
func cliVendor(cli string) string {
	switch cli {
	case "claude", "claude-cloud":
		return VendorAnthropic
	case "codex", "codex-cloud":
		return VendorOpenAI
	}
	return ""
}

// VendorFor is the vendor of a CLI given its effective endpoint host ("" when
// none is set): the official one, or the host itself.
func VendorFor(cli, host string) string {
	host = NormalizeVendor(host)
	if host == "" {
		return cliVendor(cli)
	}
	if v, ok := officialHost(host); ok {
		return v
	}
	return host
}

// IsThirdParty: vendor is not the CLI's own (nor unknown).
func IsThirdParty(cli, vendor string) bool {
	if vendor == "" {
		return false
	}
	if _, ok := officialHost(vendor); ok {
		return false
	}
	return vendor != VendorAnthropic && vendor != VendorOpenAI
}

// AgentVendor is the vendor an agent's model comes from: what its runner
// said (from v0.25.26), else its endpoint host, else what its binding says
// (a claude.ai cloud session is Anthropic). "" when it cannot be told (an
// older runner on its machine's own sign-in): unknown, never assumed.
func AgentVendor(a *Agent) string {
	if v := NormalizeVendor(a.Runtime.ProviderVendor); v != "" {
		if o, ok := officialHost(v); ok {
			return o
		}
		return v
	}
	cli := a.Runtime.CLI
	if cli == "" || cli == "inbox" {
		cli = a.Binding.Harness
	}
	if a.Runtime.ProviderHost != "" {
		return VendorFor(cli, a.Runtime.ProviderHost)
	}
	if strings.HasSuffix(a.Binding.Harness, "-cloud") || cli == "claude-cloud" {
		return cliVendor(cli)
	}
	return ""
}

// AgentCLI is the agent's CLI (its runner's report, else its binding).
func AgentCLI(a *Agent) string {
	if a.Runtime.CLI != "" && a.Runtime.CLI != "inbox" {
		return a.Runtime.CLI
	}
	return a.Binding.Harness
}

// ProviderLabel is how a third party is shown next to its CLI ("claude →
// api.deepseek.com"); "" for the CLI's own vendor or an unknown one.
func ProviderLabel(cli, vendor string) string {
	if !IsThirdParty(cli, vendor) {
		return ""
	}
	if cli == "" {
		cli = "?"
	}
	return cli + " → " + vendor
}

// firstPartyModel: a model name only the CLI's own vendor serves (a Claude
// alias or claude-*, an OpenAI gpt-/o-series/codex name).
var openAIModel = regexp.MustCompile(`^(gpt-|o[0-9]|codex)`)

func firstPartyModel(cli, want string) bool {
	w := strings.ToLower(strings.TrimSpace(want))
	base, _, _ := strings.Cut(w, "[")
	switch cliVendor(cli) {
	case VendorAnthropic:
		switch base {
		case "opus", "sonnet", "haiku", "fable", "opusplan", "best":
			return true
		}
		return strings.HasPrefix(w, "claude")
	case VendorOpenAI:
		return openAIModel.MatchString(w)
	}
	return false
}

// ModelVerdict says whether a model asked for is there.
type ModelVerdict struct {
	// Known is false when the hub cannot tell (an older runner, nothing
	// reported): then nothing is refused.
	Known     bool
	Available bool
	Vendor    string
	// Models are the models known to be there (third parties only).
	Models []string
}

// CheckModel says whether want (part of a model's name, as agent pick
// takes it, or a CLI model name) is served on cli through vendor, given
// the models known there. Official vendors serve their own models (their
// CLI checks the exact name). A third party serves what its list has; with
// no list, a first-party name (opus, claude-*, gpt-*) is refused and
// anything else is left to the CLI.
func CheckModel(cli, vendor string, models []string, want string) ModelVerdict {
	v := ModelVerdict{Vendor: vendor, Available: true}
	want = strings.TrimSpace(want)
	if want == "" || vendor == "" {
		return v
	}
	if !IsThirdParty(cli, vendor) {
		v.Known = true
		return v
	}
	v.Models = models
	w := strings.ToLower(want)
	if len(models) > 0 {
		v.Known = true
		v.Available = false
		for _, m := range models {
			if strings.Contains(strings.ToLower(m), w) {
				v.Available = true
				break
			}
		}
		return v
	}
	if firstPartyModel(cli, want) {
		v.Known, v.Available = true, false
	}
	return v
}

// AgentModelVerdict is CheckModel for an agent, from what its runner said.
func AgentModelVerdict(a *Agent, want string) ModelVerdict {
	vendor := AgentVendor(a)
	var models []string
	if IsThirdParty(AgentCLI(a), vendor) {
		for _, m := range a.Runtime.ModelList() {
			models = append(models, m.ID)
		}
	}
	return CheckModel(AgentCLI(a), vendor, models, want)
}

// ModelUnavailable is the error for a model that is not there.
func ModelUnavailable(where, cli string, v ModelVerdict, want string) *Error {
	have := "its list is unknown"
	if len(v.Models) > 0 {
		ms := append([]string(nil), v.Models...)
		sort.Strings(ms)
		if len(ms) > 20 {
			ms = append(ms[:20], "…")
		}
		have = "models there: " + strings.Join(ms, ", ")
	}
	e := Errf(CodeModelUnavailable, "%s on %s goes through %s, which has no model %q (%s)", cli, where, v.Vendor, want, have)
	return e.WithSuggestion("pick one of the models there, choose an agent or machine whose %s reaches %s, or change that machine's provider", cli, cliVendor(cli))
}

// QuotaRecoversAt is when a blocked quota recovers: the latest reset among
// the windows that block it now. Zero when it is not blocked or no blocking
// window says when it resets.
func QuotaRecoversAt(q *Quota, now time.Time) time.Time {
	if q == nil || QuotaAvailability(q, now) != "blocked" {
		return time.Time{}
	}
	var at time.Time
	for _, w := range q.Windows {
		if w.ResetsAt == nil || !w.ResetsAt.After(now) {
			continue
		}
		blocking := false
		switch w.Status {
		case "blocked", "rejected", "limit_reached", "rate_limit", "rate_limited":
			blocking = true
		default:
			blocking = w.Used >= 1 && w.Status != "allowed" && w.Status != "allowed_warning" && w.Status != "warning"
		}
		if blocking && w.ResetsAt.After(at) {
			at = *w.ResetsAt
		}
	}
	return at
}
