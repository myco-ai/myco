package httpapi_test

import (
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/app"
)

func TestPushHTTPPersonalDeviceOnlyAndNoTokenResponse(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	agent := h.register("worker", nil)
	for _, token := range []string{adminToken, agent} {
		h.do("PUT", "/v1/console/push-device", token, map[string]any{"workspace_id": "workspace-fixture", "environment": "sandbox", "alert_token": "aabb"}).wantErr(t, 403, "permission_denied")
	}
	personal := str(h.do("POST", "/v1/console/tokens", adminToken, map[string]any{"name": "phone"}).want(t, 201).body, "token")
	h.do("PUT", "/v1/console/push-device", personal, map[string]any{"workspace_id": "workspace-fixture", "environment": "sandbox", "alert_token": "aabb", "owner": "somebody-else"}).wantErr(t, 400, "invalid_argument")
	r := h.do("PUT", "/v1/console/push-device", personal, map[string]any{"workspace_id": "workspace-fixture", "environment": "sandbox", "alert_token": "aabb", "voip_token": "ccdd"}).want(t, 200)
	if len(r.body) != 3 || r.body["supported"] != true || r.body["configured"] != false || r.body["voip"] != true {
		t.Fatal("registration status", string(r.raw))
	}
	if strings.Contains(string(r.raw), "aabb") || strings.Contains(string(r.raw), "ccdd") {
		t.Fatal("token leaked in response")
	}
	h.do("PUT", "/v1/console/push-device", personal, map[string]any{"workspace_id": "workspace-fixture", "environment": "other", "alert_token": "aabb"}).wantErr(t, 400, "invalid_argument")
	h.do("PUT", "/v1/console/push-device", personal, map[string]any{"workspace_id": "workspace-fixture", "environment": "sandbox", "alert_token": "invalid"}).wantErr(t, 400, "invalid_argument")
	h.do("DELETE", "/v1/console/push-device", personal, nil).want(t, 200)
	r = h.do("GET", "/v1/console/push-device", personal, nil).want(t, 200)
	if len(r.body) != 3 {
		t.Fatal("revoke failed")
	}
}

func TestPushHTTPVoIPCapabilityLocaleAndTokenRequirements(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	personal := str(h.do("POST", "/v1/console/tokens", adminToken, map[string]any{"name": "voip-phone"}).want(t, 201).body, "token")
	h.do("PUT", "/v1/console/push-device", personal, map[string]any{"workspace_id": "local", "environment": "production", "call_mode": "voip", "locale": "zh-CN"}).wantErr(t, 400, "invalid_argument")
	h.do("PUT", "/v1/console/push-device", personal, map[string]any{"workspace_id": "local", "environment": "production", "call_mode": "voip", "voip_token": "ccdd", "locale": "zh\nBAD"}).wantErr(t, 400, "invalid_argument")
	out := h.do("PUT", "/v1/console/push-device", personal, map[string]any{"workspace_id": "local", "environment": "production", "call_mode": "voip", "voip_token": "ccdd", "locale": "zh-CN"}).want(t, 200)
	if out.body["voip"] != true || strings.Contains(string(out.raw), "ccdd") {
		t.Fatal("VoIP capability missing or token exposed")
	}
}
