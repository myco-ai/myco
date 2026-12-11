package app

import (
	"github.com/myco-ai/myco/internal/domain"
	"gopkg.in/yaml.v3"
	"strings"
)

// ValidateProjectSkill adds strict, data-only frontmatter parsing. In particular,
// allowed-tools/hooks and YAML aliases must never become implicit permissions.
func ValidateProjectSkill(c domain.ProjectSkillContent) error {
	if err := c.Validate(); err != nil {
		return err
	}
	raw := strings.ReplaceAll(c.Files["SKILL.md"], "\r\n", "\n")
	bad := func() error {
		return domain.Errf(domain.CodeInvalidArgument, "SKILL.md must have name/description-only YAML frontmatter matching the artifact")
	}
	if !strings.HasPrefix(raw, "---\n") {
		return bad()
	}
	end := strings.Index(raw[4:], "\n---\n")
	if end < 0 {
		return bad()
	}
	var n yaml.Node
	if yaml.Unmarshal([]byte(raw[4:4+end]), &n) != nil || len(n.Content) != 1 {
		return bad()
	}
	root := n.Content[0]
	if root.Kind != yaml.MappingNode || len(root.Content) != 4 {
		return bad()
	}
	found := map[string]string{}
	for i := 0; i < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if k.Kind != yaml.ScalarNode || v.Kind != yaml.ScalarNode || k.Tag != "!!str" || v.Tag != "!!str" || k.Anchor != "" || v.Anchor != "" {
			return bad()
		}
		if _, ok := found[k.Value]; ok {
			return bad()
		}
		found[k.Value] = v.Value
	}
	if found["name"] != c.Name || found["description"] != c.Summary {
		return bad()
	}
	return nil
}
