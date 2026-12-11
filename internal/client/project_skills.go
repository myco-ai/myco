package client

import (
	"context"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"net/http"
	"net/url"
)

func (c *Client) ProjectSkills(ctx context.Context, project string) (*api.ProjectSkillList, error) {
	var out api.ProjectSkillList
	err := c.do(ctx, http.MethodGet, "/v1/projects/"+esc(project)+"/skills", nil, nil, &out)
	return &out, err
}
func (c *Client) ProposeProjectSkill(ctx context.Context, project string, in api.ProjectSkillContent, dry bool) (*api.ProjectSkill, error) {
	var out api.ProjectSkill
	err := c.do(ctx, http.MethodPost, "/v1/projects/"+esc(project)+"/skills", dryQuery(dry), in, &out)
	return &out, err
}
func (c *Client) ActProjectSkill(ctx context.Context, project, id string, in api.ProjectSkillAction, dry bool) (*api.ProjectSkill, error) {
	var out api.ProjectSkill
	err := c.do(ctx, http.MethodPost, "/v1/projects/"+esc(project)+"/skills/"+esc(id)+"/actions", dryQuery(dry), in, &out)
	return &out, err
}
func (c *Client) SetProjectSkillMaintainers(ctx context.Context, project string, members []string, dry bool) error {
	return c.do(ctx, http.MethodPut, "/v1/projects/"+esc(project)+"/skill-maintainers", dryQuery(dry), api.ProjectSkillMaintainers{Members: members}, nil)
}

func (c *Client) ConsentProjectSkill(ctx context.Context, project, machine string, in api.ProjectSkillConsentRequest, dry bool) error {
	return c.do(ctx, "POST", "/v1/projects/"+url.PathEscape(project)+"/skill-computers/"+url.PathEscape(machine), dryQuery(dry), in, nil)
}

// ConsentProjectSkillWithResult preserves the cleanup status for interactive clients.
func (c *Client) ConsentProjectSkillWithResult(ctx context.Context, project, machine string, in api.ProjectSkillConsentRequest, dry bool) (*api.ProjectSkillConsentResult, error) {
	var out api.ProjectSkillConsentResult
	err := c.do(ctx, "POST", "/v1/projects/"+url.PathEscape(project)+"/skill-computers/"+url.PathEscape(machine), dryQuery(dry), in, &out)
	return &out, err
}
func (c *Client) ProjectSkillManifest(ctx context.Context, project, task string) (*api.ProjectSkillManifest, error) {
	var out api.ProjectSkillManifest
	err := c.do(ctx, "GET", "/v1/projects/"+url.PathEscape(project)+"/skill-manifest", url.Values{"task": {task}}, nil, &out)
	return &out, err
}
func (c *Client) ProjectSkillReceipt(ctx context.Context, project string, in domain.ProjectSkillReceipt) error {
	return c.do(ctx, "POST", "/v1/projects/"+url.PathEscape(project)+"/skill-receipts", nil, in, nil)
}

func (c *Client) GetProjectSkill(ctx context.Context, project, id string) (*api.ProjectSkill, error) {
	var out api.ProjectSkill
	err := c.do(ctx, "GET", "/v1/projects/"+esc(project)+"/skills/"+esc(id), nil, nil, &out)
	return &out, err
}

func (c *Client) ProjectSkillBundle(ctx context.Context, project, id string, in api.ProjectSkillBundleRequest) (*api.ProjectSkill, error) {
	var out api.ProjectSkill
	err := c.do(ctx, "POST", "/v1/projects/"+esc(project)+"/skills/"+esc(id)+"/bundle", nil, in, &out)
	return &out, err
}
