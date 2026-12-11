// Package projectskills stores digest-specific computer consent and immutable
// text artifacts. It never writes native CLI skill directories or changes access.
package projectskills

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
var digestRE = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Consent = domain.ProjectSkillComputerConsent

func root(state, hub string) string {
	h := sha256.Sum256([]byte(strings.TrimRight(hub, "/")))
	return filepath.Join(state, "project-skills", hex.EncodeToString(h[:]))
}
func consentPath(state, hub string, c Consent) (string, error) {
	if !safeID.MatchString(c.Project) || !safeID.MatchString(c.Owner) || !digestRE.MatchString(c.SHA256) || !safeID.MatchString(c.Nonce) {
		return "", errors.New("invalid skill consent binding")
	}
	return filepath.Join(root(state, hub), "consents", c.Project, c.SHA256+".json"), nil
}
func Approve(state, hub string, c Consent) error {
	p, e := consentPath(state, hub, c)
	if e != nil {
		return e
	}
	if !c.Allow {
		e = os.Remove(p)
		if os.IsNotExist(e) {
			return nil
		}
		return e
	}
	pub, private, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return e
	}
	c.PublicKey = base64.RawStdEncoding.EncodeToString(pub)
	b, _ := json.Marshal(privateConsent{Consent: c, PrivateKey: base64.RawStdEncoding.EncodeToString(private)})
	return atomicFile(p, b)
}
func Approved(state, hub string, c Consent) bool {
	p, e := consentPath(state, hub, c)
	if e != nil {
		return false
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return false
	}
	var got Consent
	return json.Unmarshal(b, &got) == nil && got.Allow && got.Project == c.Project && got.Owner == c.Owner && got.SHA256 == c.SHA256 && got.Nonce == c.Nonce
}
func atomicFile(p string, b []byte) error {
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(p), ".skill-")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(tmp, p)
}

// Materialize rechecks local approval and content, then creates a fresh private
// directory. A receipt must never refer to an older, locally modified cache.
func Materialize(state, hub string, c Consent, sk domain.ProjectSkill) (string, error) {
	if sk.Project != c.Project || sk.SHA256 != c.SHA256 || sk.Content.Validate() != nil || sk.Content.Digest() != c.SHA256 || !Approved(state, hub, c) {
		return "", errors.New("skill digest is not approved on this computer")
	}
	base := filepath.Join(root(state, hub), "artifacts", c.Project, c.SHA256)
	if e := os.MkdirAll(base, 0700); e != nil {
		return "", e
	}
	// Normal tasks reuse only byte-for-byte verified artifacts; inventory is not trust.
	entries, _ := os.ReadDir(base)
	for _, entry := range entries {
		p := filepath.Join(base, entry.Name())
		if entry.IsDir() && validArtifact(p, sk.Content.Files) && Approved(state, hub, c) {
			return filepath.Join(p, "SKILL.md"), nil
		}
		if info, e := entry.Info(); e == nil && time.Since(info.ModTime()) > 7*24*time.Hour {
			_ = os.RemoveAll(p)
		}
	}
	dir, e := os.MkdirTemp(base, "turn-")
	if e != nil {
		return "", e
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	for name, body := range sk.Content.Files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			return "", e
		}
		if e = os.WriteFile(p, []byte(body), 0400); e != nil {
			return "", e
		}
	}
	if !Approved(state, hub, c) {
		return "", fmt.Errorf("skill approval changed while preparing this turn")
	}
	ok = true
	return filepath.Join(dir, "SKILL.md"), nil
}

func validArtifact(dir string, files map[string]string) bool {
	count := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("symbolic link in artifact")
		}
		if d.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(dir, p)
		if e != nil {
			return e
		}
		want, ok := files[filepath.ToSlash(rel)]
		if !ok {
			return errors.New("unexpected artifact file")
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() != int64(len(want)) {
			return errors.New("changed artifact")
		}
		got, e := os.ReadFile(p)
		if e != nil || string(got) != want {
			return errors.New("changed artifact")
		}
		count++
		return nil
	})
	return err == nil && count == len(files)
}

// LoadConsent reads the private computer proof. Catalogs never carry this nonce.
func LoadConsent(state, hub, project, digest string) (Consent, error) {
	var c Consent
	if !safeID.MatchString(project) || !digestRE.MatchString(digest) {
		return c, errors.New("invalid skill reference")
	}
	p := filepath.Join(root(state, hub), "consents", project, digest+".json")
	b, e := os.ReadFile(p)
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return c, e
	}
	if c.Project != project || c.SHA256 != digest || !c.Allow {
		return c, errors.New("skill consent does not match")
	}
	if _, e = consentPath(state, hub, c); e != nil {
		return c, e
	}
	return c, nil
}

// privateConsent never crosses an API/harness boundary. Only the public half
// travels in the machine-node confirmation, which may be kept as a task record.
type privateConsent struct {
	Consent
	PrivateKey string `json:"private_key"`
}

func Sign(state, hub string, c Consent, task, agent, purpose string) (string, error) {
	p, e := consentPath(state, hub, c)
	if e != nil {
		return "", e
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return "", e
	}
	var stored privateConsent
	if json.Unmarshal(b, &stored) != nil || !stored.Allow || stored.Project != c.Project || stored.Owner != c.Owner || stored.SHA256 != c.SHA256 || stored.Nonce != c.Nonce {
		return "", errors.New("computer approval changed")
	}
	key, e := base64.RawStdEncoding.DecodeString(stored.PrivateKey)
	if e != nil || len(key) != ed25519.PrivateKeySize {
		return "", errors.New("computer approval key unavailable")
	}
	private := ed25519.PrivateKey(key)
	if base64.RawStdEncoding.EncodeToString(private.Public().(ed25519.PublicKey)) != stored.PublicKey {
		return "", errors.New("computer approval key mismatch")
	}
	sig := ed25519.Sign(private, domain.ProjectSkillProofPayload(c.Project, c.Owner, c.SHA256, c.Nonce, task, agent, purpose))
	return base64.RawStdEncoding.EncodeToString(sig), nil
}
