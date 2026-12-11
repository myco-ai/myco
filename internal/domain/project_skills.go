package domain

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ProjectSkillContent is the immutable, portable P1 artifact. Source is provenance,
// never a URL fetched by the Hub. Files are text, not installation instructions.
type ProjectSkillContent struct {
	Name    string            `json:"name"`
	Summary string            `json:"summary"`
	Source  string            `json:"source"`
	Files   map[string]string `json:"files"`
}
type ProjectSkillEvent struct {
	Action string    `json:"action"`
	Actor  string    `json:"actor"`
	At     time.Time `json:"at"`
}
type ProjectSkill struct {
	ID        string              `json:"id"`
	Project   string              `json:"project"`
	Version   int                 `json:"version"`
	Content   ProjectSkillContent `json:"content"`
	SHA256    string              `json:"sha256"`
	State     string              `json:"state"`
	CreatedBy string              `json:"created_by"`
	Events    []ProjectSkillEvent `json:"events"`
}

// SkillRepository uses optimistic revisions so independent Hub writers cannot
// overwrite another approval, revision, or audit entry.
type ProjectSkillStore struct {
	PolicyGeneration int64                 `json:"policy_generation"`
	Grants           []ProjectSkillGrant   `json:"grants"`
	Receipts         []ProjectSkillReceipt `json:"receipts"`
	PolicyEvents     []ProjectSkillEvent   `json:"policy_events"`
	Generation       int64                 `json:"-"`
	Skills           []ProjectSkill        `json:"skills"`
	Maintainers      []string              `json:"maintainers"`
}
type ProjectSkillRepository interface {
	Get(context.Context, string) (*ProjectSkillStore, error)
	Save(context.Context, string, *ProjectSkillStore, int64) error
}

var projectSkillPath = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,179}$`)
var projectSkillName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
var skillURLCredentials = regexp.MustCompile(`(?i)(https?|ssh)://[^/\s]+@`)
var skillDeviceName = regexp.MustCompile(`^(COM|LPT)[0-9]$`)
var skillCredential = regexp.MustCompile(`(?im)(-----BEGIN[^\r\n]*PRIVATE KEY-----|\bBearer[ \t]+[A-Za-z0-9._~-]{12,}|\b(?:AKIA|ASIA)[A-Z0-9]{16}\b|\bmyco_[A-Za-z0-9_-]{20,}|\b(?:sk-(?:proj-|ant-)?|gh[pousr]_)[A-Za-z0-9_-]{16,}|\b(?:[A-Za-z0-9_-]*(?:api[_-]?key|private[_-]?key|token|password|secret)[A-Za-z0-9_-]*)["']?\s*[:=]\s*["']?[^\s"'<>$]+)`)

// Validate rejects active formats and unsafe names before persistence AND before
// local materialization. Secret detection is a guardrail, not a security proof.
func (c ProjectSkillContent) Validate() error {
	bad := func() error {
		return Errf(CodeInvalidArgument, "project skills require bounded UTF-8 Markdown/text resources, safe paths and no credentials or active configuration")
	}
	if !utf8.ValidString(c.Summary+c.Source) || !projectSkillName.MatchString(c.Name) || c.Name == "myco" || strings.TrimSpace(c.Summary) == "" || strings.TrimSpace(c.Source) == "" || len(c.Summary) > 512 || len(c.Source) > 512 || len(c.Files) == 0 || len(c.Files) > 32 {
		return bad()
	}
	for _, r := range c.Summary + c.Source {
		if unicode.IsControl(r) {
			return bad()
		}
	}
	if skillURLCredentials.MatchString(c.Source) || skillURLCredentials.MatchString(c.Summary) {
		return bad()
	}
	total := len(c.Name) + len(c.Summary) + len(c.Source)
	seen := map[string]bool{}
	for name, body := range c.Files {
		if !projectSkillPath.MatchString(name) || len(name) > 180 || name != path.Clean(name) || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
			return bad()
		}
		for _, part := range strings.Split(name, "/") {
			if strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part || strings.TrimRight(part, ". ") != part {
				return bad()
			}
			stem := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
			if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || skillDeviceName.MatchString(stem) {
				return bad()
			}
		}
		lower := strings.ToLower(name)
		if seen[lower] || !(strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".txt")) || strings.HasPrefix(lower, "scripts/") {
			return bad()
		}
		for other := range seen {
			if strings.HasPrefix(lower, other+"/") || strings.HasPrefix(other, lower+"/") {
				return bad()
			}
		}
		seen[lower] = true
		if !utf8.ValidString(body) || len(body) > 64<<10 || skillURLCredentials.MatchString(body) || skillCredential.MatchString(body) {
			return bad()
		}
		for _, r := range body {
			if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
				return bad()
			}
		}
		// Claude dynamic context injection is executable even inside SKILL.md.
		if strings.Contains(body, "!`") || strings.HasPrefix(strings.TrimSpace(body), "#!") {
			return bad()
		}
		total += len(body) + len(name)
	}
	if total > 128<<10 || skillCredential.MatchString(c.Summary+"\n"+c.Source) {
		return bad()
	}
	if _, ok := c.Files["SKILL.md"]; !ok {
		return bad()
	}
	return nil
}
func (c ProjectSkillContent) Digest() string {
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ProjectSkillGrant binds a reviewed digest to a confirmed computer owner and a
// nonce also persisted on that computer. Neither half alone distributes a skill.
type ProjectSkillGrant struct {
	PublicKey string    `json:"public_key,omitempty"`
	Machine   string    `json:"machine"`
	Owner     string    `json:"owner"`
	SHA256    string    `json:"sha256"`
	Nonce     string    `json:"nonce"`
	At        time.Time `json:"at"`
}
type ProjectSkillReceipt struct {
	Signature  string    `json:"signature,omitempty"`
	Agent      string    `json:"agent"`
	Machine    string    `json:"machine"`
	SHA256     string    `json:"sha256"`
	Nonce      string    `json:"nonce"`
	Task       string    `json:"task"`
	CLIVersion string    `json:"cli_version"`
	At         time.Time `json:"at"`
}

type ProjectSkillComputerConsent struct {
	PublicKey string `json:"public_key,omitempty"`
	Project   string `json:"project"`
	Owner     string `json:"owner"`
	SHA256    string `json:"sha256"`
	Nonce     string `json:"nonce"`
	Allow     bool   `json:"allow"`
}

// ProjectSkillProofPayload is deliberately shared with the private local signer.
// An approval key is scoped to this exact project, owner, digest and generation;
// request signatures additionally bind the task, recipient and purpose.
func ProjectSkillProofPayload(project, owner, digest, nonce, task, agent, purpose string) []byte {
	b, _ := json.Marshal([]string{"myco-project-skill-v1", project, owner, digest, nonce, task, agent, purpose})
	return b
}
func ValidProjectSkillPublicKey(key string) bool {
	b, e := base64.RawStdEncoding.DecodeString(key)
	return e == nil && len(b) == ed25519.PublicKeySize
}
func VerifyProjectSkillProof(g ProjectSkillGrant, project, task, agent, purpose, signature string) bool {
	pub, e := base64.RawStdEncoding.DecodeString(g.PublicKey)
	if e != nil || len(pub) != ed25519.PublicKeySize {
		return false
	}
	sig, e := base64.RawStdEncoding.DecodeString(signature)
	if e != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pub), ProjectSkillProofPayload(project, g.Owner, g.SHA256, g.Nonce, task, agent, purpose), sig)
}
