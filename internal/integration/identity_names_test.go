package integration_test

import (
	"bytes"
	"github.com/myco-ai/myco/internal/hubserver"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"github.com/myco-ai/myco/internal/testutil"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
)

func TestIdentityNamesHTTP(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()
	conflict := func(err error) {
		t.Helper()
		e, ok := client.AsError(err)
		if !ok || e.Status != 409 || e.Code != "conflict" || e.Suggestion == "" || e.Retryable {
			t.Fatalf("want 409 conflict/suggestion/non-retryable, got %+v", err)
		}
	}
	if _, err := admin.UpdateMember(c, "owner", api.MemberUpdateRequest{Name: "Person"}); err != nil {
		t.Fatal(err)
	}
	_, err := admin.Register(c, api.RegisterRequest{Name: "person"}, false)
	conflict(err)
	_, err = admin.Register(c, api.RegisterRequest{Name: "person"}, true)
	conflict(err)
	h.register(api.RegisterRequest{Name: "bot"})
	_, err = admin.InviteMember(c, api.InviteRequest{Name: "BOT"})
	conflict(err)
	if _, err := admin.SetAlias(c, "bot-alias", "bot", false); err != nil {
		t.Fatal(err)
	}
	_, err = admin.InviteMember(c, api.InviteRequest{Name: "BOT-ALIAS"})
	conflict(err)
	_, err = admin.UpdateMember(c, "person", api.MemberUpdateRequest{Name: "BOT"})
	conflict(err)
	_, err = admin.UpdateMember(c, "person", api.MemberUpdateRequest{Name: "BOT-ALIAS"})
	conflict(err)
	_, err = admin.SetAlias(c, "person", "bot", false)
	conflict(err)
	enr, err := admin.CreateEnrollment(c, api.CreateEnrollmentRequest{NamePrefix: "per", MaxUses: 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.client(enr.Token).Enroll(c, api.EnrollRequest{Name: "person", Binding: api.Binding{Harness: "claude-cloud", SessionID: "session-names", Environment: "claude-cloud_default"}}, false)
	conflict(err)
	// Rejected attempts leave the original identity and ordinary usage intact.
	who, err := admin.Members(c, false)
	if err != nil || len(who) != 1 || who[0].Name != "person" {
		t.Fatalf("members changed: %+v %v", who, err)
	}
	h.register(api.RegisterRequest{Name: "another-bot"})
}

func TestIdentityNamesHubStartupWarnsOnLegacyCollisions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DROP TRIGGER agent_member_name_insert; DROP TRIGGER alias_member_name_insert;
 INSERT INTO members(id,name,role,created_at) VALUES ('legacy-member','Legacy','owner',0);
 INSERT INTO agents(id,name,token_hash,created_at) VALUES ('legacy-agent','legacy','legacy-hash',0),('target','target','target-hash',0);
 INSERT INTO aliases(name,target,created_at,updated_at) VALUES ('LEGACY','target',0,0);`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	built, err := hubserver.Build(hubserver.Options{DBPath: path, AdminToken: adminToken, Policy: app.DefaultMessagePolicy(), OfficialDir: testutil.OfficialDir(t), OnlineWindow: time.Minute, Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if err != nil {
		t.Fatalf("legacy hub refused startup: %v", err)
	}
	defer built.Close()
	if strings.Count(logs.String(), "plain audit names are ambiguous") != 2 {
		t.Fatalf("startup omitted collision warnings: %s", logs.String())
	}
}
