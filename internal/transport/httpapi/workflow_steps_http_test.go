package httpapi_test

import (
	"testing"

	"github.com/myco-ai/myco/internal/app"
)

func TestWorkflowStepActionsHTTP(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	h.register("worker", nil)
	def := map[string]any{"name": "step-actions", "steps": []any{map[string]any{"id": "work", "agent": "worker", "prompt": "work"}}, "edges": []any{map[string]any{"from": "work", "to": "$end"}}}
	h.do("POST", "/v1/workflows", adminToken, map[string]any{"definition": def}).want(t, 201)
	r := h.do("POST", "/v1/workflows/step-actions/runs", adminToken, map[string]any{}).want(t, 201)
	id := r.body["id"].(string)
	st := r.body["steps"].([]any)[0].(map[string]any)["id"].(string)
	p := "/v1/workflow-runs/" + id + "/steps/"
	h.do("POST", p+st+"/retry", adminToken, nil).wantErr(t, 409, "invalid_state")
	h.do("POST", p+"missing/cancel", adminToken, nil).wantErr(t, 404, "not_found")
	h.do("POST", p+st+"/cancel", "", nil).wantErr(t, 401, "unauthenticated")
	outsider := h.register("outsider", nil)
	h.do("POST", "/v1/members", adminToken, map[string]any{"name": "other"}).want(t, 201)
	h.do("PUT", "/v1/agents/outsider/owner", adminToken, map[string]any{"owner": "other"}).want(t, 200)
	h.do("POST", p+st+"/cancel", outsider, nil).wantErr(t, 404, "not_found")
	h.do("POST", p+st+"/cancel", adminToken, nil).want(t, 200)
	h.do("POST", p+st+"/cancel", adminToken, nil).want(t, 200)
	r = h.do("POST", p+st+"/retry", adminToken, nil).want(t, 200)
	if r.body["status"] != "running" || len(r.body["steps"].([]any)) != 2 {
		t.Fatal(string(r.raw))
	}
	h.do("POST", p+st+"/cancel", adminToken, nil).wantErr(t, 409, "invalid_state")
	h.do("POST", p+st+"/retry", adminToken, nil).wantErr(t, 409, "invalid_state")
}
