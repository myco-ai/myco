package api

import (
	"github.com/myco-ai/myco/internal/domain"
)

// Project skills are versioned instruction artifacts, not agent capability tags.
type ProjectSkill = domain.ProjectSkill
type ProjectSkillContent = domain.ProjectSkillContent
type ProjectSkillEvent = domain.ProjectSkillEvent
type ProjectSkillList struct {
	Grants       []domain.ProjectSkillGrant   `json:"grants"`
	Receipts     []domain.ProjectSkillReceipt `json:"receipts"`
	Protocol     int                          `json:"protocol"`
	Skills       []ProjectSkill               `json:"skills"`
	Maintainers  []string                     `json:"maintainers"`
	PolicyEvents []ProjectSkillEvent          `json:"policy_events"`
	CanPublish   bool                         `json:"can_publish"`
	CanMaintain  bool                         `json:"can_maintain"`
}
type ProjectSkillAction struct {
	SHA256 string `json:"sha256"`
	Action string `json:"action"`
}
type ProjectSkillMaintainers struct {
	Members []string `json:"members"`
}

const ProjectSkillConsentCLI = "project-skill-consent"

type ProjectSkillConsentRequest struct {
	SHA256 string `json:"sha256"`
	Allow  bool   `json:"allow"`
}

// ProjectSkillConsentResult distinguishes revocation at the Hub from best-effort
// cleanup on the computer. Permission is already removed when cleanup is pending.
type ProjectSkillConsentResult struct {
	Allowed             bool `json:"allowed"`
	LocalCleanupPending bool `json:"local_cleanup_pending,omitempty"`
}

type ProjectSkillManifest struct {
	Skills []ProjectSkill             `json:"skills"`
	Grants []domain.ProjectSkillGrant `json:"grants"`
}

type ProjectSkillComputerConsent = domain.ProjectSkillComputerConsent

// Nonce is a private local-computer proof; never returned by metadata lists.
type ProjectSkillBundleRequest struct {
	Signature string `json:"signature"`
	Task      string `json:"task"`
	SHA256    string `json:"sha256"`
	Nonce     string `json:"nonce"`
}
