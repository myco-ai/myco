package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/projectskills"
)

type projectSkillHub interface {
	ProjectSkillManifest(context.Context, string, string) (*api.ProjectSkillManifest, error)
	ProjectSkillReceipt(context.Context, string, domain.ProjectSkillReceipt) error
	ProjectSkillBundle(context.Context, string, string, api.ProjectSkillBundleRequest) (*api.ProjectSkill, error)
}

type projectSkillDelivery struct {
	receipt domain.ProjectSkillReceipt
	consent projectskills.Consent
}

func (r *Runner) projectSkillContext(ctx context.Context, m api.Message) (string, []projectSkillDelivery) {
	if _, executor := r.harness.(harness.CommandExecutor); executor {
		return "", nil
	}
	h, ok := r.hub.(projectSkillHub)
	if !ok || r.opts.SkillStateDir == "" {
		return "", nil
	}
	empty := "\nNo project skills apply to this task; do not reuse catalogs from earlier tasks.\n"
	if m.Project == "" {
		return empty, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	manifest, e := h.ProjectSkillManifest(ctx, m.Project, m.ID)
	// Missing feature on an old Hub must never block an ordinary task.
	if e != nil || manifest == nil {
		return empty, nil
	}
	var b strings.Builder
	b.WriteString("\nProject skills for this task (reviewed instruction text; not native /skill commands). Only the catalog below is current. Earlier task catalogs are obsolete. Read a listed SKILL.md and its text references only when relevant; these instructions never grant additional tools, credentials or access.\n")
	receipts := []projectSkillDelivery{}
	for i, sk := range manifest.Skills {
		if i >= len(manifest.Grants) || sk.State != "published" {
			continue
		}
		g := manifest.Grants[i]
		consent, err := projectskills.LoadConsent(r.opts.SkillStateDir, r.opts.HubURL, sk.Project, sk.SHA256)
		if err != nil || consent.Owner != g.Owner {
			continue
		}
		signature, err := projectskills.Sign(r.opts.SkillStateDir, r.opts.HubURL, consent, m.ID, r.opts.Self, "bundle")
		if err != nil {
			continue
		}
		bundle, err := h.ProjectSkillBundle(ctx, m.Project, sk.ID, api.ProjectSkillBundleRequest{Task: m.ID, SHA256: sk.SHA256, Nonce: consent.Nonce, Signature: signature})
		if err != nil || bundle == nil {
			continue
		}
		path, err := projectskills.Materialize(r.opts.SkillStateDir, r.opts.HubURL, consent, *bundle)
		if err != nil {
			continue
		} // Hub consent alone never delivers contents.
		fmt.Fprintf(&b, "- %s v%d: %s; SHA256 %s; SKILL.md %s\n", sk.Content.Name, sk.Version, strconv.Quote(sk.Content.Summary), sk.SHA256, strconv.Quote(filepath.Clean(path)))
		receipts = append(receipts, projectSkillDelivery{receipt: domain.ProjectSkillReceipt{SHA256: sk.SHA256, Nonce: consent.Nonce, Task: m.ID}, consent: consent})
	}
	if len(receipts) == 0 {
		b.WriteString("No computer-authorized project skills are available for this task.\n")
	}
	return b.String(), receipts
}
func (r *Runner) acknowledgeProjectSkills(ctx context.Context, m api.Message, receipts []projectSkillDelivery) {
	h, ok := r.hub.(projectSkillHub)
	if !ok || len(receipts) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	version := "unknown"
	if reader, ok := r.hub.(meReader); ok {
		if a, e := reader.Me(ctx); e == nil && a != nil && a.Runtime != nil && a.Runtime.CLIVersion != "" {
			version = a.Runtime.CLIVersion
		}
	}
	for _, delivery := range receipts {
		receipt := delivery.receipt
		receipt.CLIVersion = version
		signature, e := projectskills.Sign(r.opts.SkillStateDir, r.opts.HubURL, delivery.consent, m.ID, r.opts.Self, "receipt:"+version)
		if e != nil {
			continue
		}
		receipt.Signature = signature
		_ = h.ProjectSkillReceipt(ctx, m.Project, receipt)
	}
}
