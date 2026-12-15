package integration_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
)

func TestPushRegistrationClientLifecycleAndCredentialRevocation(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	me := h.admin()
	tok, e := me.CreateConsoleToken(c, "ios-fixture")
	if e != nil {
		t.Fatal(e)
	}
	phone, e := client.New(h.url, tok.Token)
	if e != nil {
		t.Fatal(e)
	}
	out, e := phone.RegisterPushDevice(c, api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", AlertToken: "aabb", VoIPToken: "ccdd", CallMode: "voip", Locale: "zh-CN"})
	if e != nil {
		t.Fatal(e)
	}
	if !out.Supported || !out.VoIP || out.Configured {
		t.Fatalf("status: %+v", out)
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "aabb") || strings.Contains(string(b), "ccdd") {
		t.Fatal("token response leak")
	}
	if e = phone.RevokePushDevice(c); e != nil {
		t.Fatal(e)
	}
	out, e = phone.PushDevice(c)
	if e != nil || !out.Supported {
		t.Fatal("revoke did not take effect", e)
	}
	if _, e = phone.RegisterPushDevice(c, api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "production", AlertToken: "eeff"}); e != nil {
		t.Fatal(e)
	}
	if _, e = me.RevokeConsoleToken(c, tok.ConsoleToken.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = phone.PushDevice(c); e == nil {
		t.Fatal("revoked console credential still manages push")
	}
}
