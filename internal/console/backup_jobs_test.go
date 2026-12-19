package console

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/console/notices"
)

type backupSecrets struct{ token string }

func (s *backupSecrets) Get(string) (string, error)       { return s.token, nil }
func (s *backupSecrets) Set(_ string, token string) error { s.token = token; return nil }
func (s *backupSecrets) Delete(string) error              { return nil }

type backupPresenter struct{ shown chan notices.Toast }

func (p *backupPresenter) Show(t notices.Toast) error { p.shown <- t; return nil }
func (*backupPresenter) Withdraw(...string)           {}
func (*backupPresenter) Badge(int)                    {}

func backupJobRequest(t *testing.T, handler http.Handler, method, path string, ctx context.Context) (int, *api.LocalBackupJob) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if ctx != nil {
		req = req.WithContext(ctx)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	var j *api.LocalBackupJob
	if w.Code < 300 && json.Unmarshal(w.Body.Bytes(), &j) != nil {
		t.Fatalf("bad job response: %d %s", w.Code, w.Body.String())
	}
	return w.Code, j
}

func TestBackupJobCreationFailureNotifiesAndNeverDownloads(t *testing.T) {
	for _, badName := range []bool{false, true} {
		t.Run(fmt.Sprint(badName), func(t *testing.T) {
			var downloads atomic.Int32
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" {
					if badName {
						writeJSON(w, 201, api.Backup{})
					} else {
						writeJSON(w, 503, api.Error{Code: "unavailable", Message: "fixture backup creation failed"})
					}
					return
				}
				if strings.HasSuffix(r.URL.Path, ".tar.gz") {
					downloads.Add(1)
				}
				writeJSON(w, 200, api.Backups{Backups: []api.Backup{}})
			}))
			defer remote.Close()
			b := &Backend{Store: NewStore(filepath.Join(t.TempDir(), "hubs.json")), Secrets: &backupSecrets{token: "fixture-console"}, Local: &Local{Home: t.TempDir()}}
			h, _ := b.Store.Add("Workspace", remote.URL)
			p := &backupPresenter{shown: make(chan notices.Toast, 1)}
			b.callPresenter = p
			b.uiLangState().lang = "zh"
			handler := b.Handler()
			path := "/app/hubs/" + h.ID + "/backups/job"
			backupJobRequest(t, handler, "POST", path, nil)
			j := waitBackupJob(t, handler, path, "failed")
			if j.Name != "" || j.Path != "" || downloads.Load() != 0 {
				t.Fatal("creation failure copied an old backup", j)
			}
			select {
			case n := <-p.shown:
				if n.Title != "工作区备份失败" {
					t.Fatal(n)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("missing Chinese failure notification")
			}
		})
	}
}

func waitBackupJob(t *testing.T, handler http.Handler, path, state string) *api.LocalBackupJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		code, j := backupJobRequest(t, handler, "GET", path, nil)
		if code == 200 && j != nil && j.State == state {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("job did not reach %s", state)
	return nil
}

func TestBackupJobSurvivesClosedRequestAndCompletesBothSteps(t *testing.T) {
	create, download := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-create:
		default:
			close(create)
		}
		select {
		case <-download:
		default:
			close(download)
		}
	}()
	var creates atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST":
			creates.Add(1)
			select {
			case <-create:
			case <-r.Context().Done():
				t.Error("closing App request cancelled backup")
				return
			}
			writeJSON(w, 201, api.Backup{Name: "myco-backup-hub-20261219-073500.tar.gz"})
		case strings.HasSuffix(r.URL.Path, ".tar.gz"):
			select {
			case <-download:
			case <-r.Context().Done():
				t.Error("closing dialog cancelled download")
				return
			}
			io.WriteString(w, "complete archive fixture")
		default:
			writeJSON(w, 200, api.Backups{Backups: []api.Backup{}})
		}
	}))
	t.Cleanup(remote.Close)
	b := &Backend{Store: NewStore(filepath.Join(t.TempDir(), "hubs.json")), Secrets: &backupSecrets{token: "fixture-console"}, Local: &Local{Home: t.TempDir()}}
	h, err := b.Store.Add("Workspace", remote.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.localBackupDir(h), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.localBackupDir(h), "myco-backup-hub-20261219-073500.tar.gz"), []byte("old archive"), 0600); err != nil {
		t.Fatal(err)
	}
	p := &backupPresenter{shown: make(chan notices.Toast, 4)}
	b.callPresenter = p
	handler := b.Handler()
	path := "/app/hubs/" + h.ID + "/backups/job"
	ctx, cancel := context.WithCancel(context.Background())
	code, first := backupJobRequest(t, handler, "POST", path, ctx)
	cancel()
	if code != 202 || first == nil || first.State != "creating" {
		t.Fatal(code, first)
	}
	code, duplicate := backupJobRequest(t, handler, "POST", path, nil)
	if code != 202 || duplicate.ID != first.ID {
		t.Fatal("did not deduplicate running backup")
	}
	close(create)
	j := waitBackupJob(t, handler, path, "downloading")
	if j.Path != "" || j.FinishedAt != nil || j.Name == "" {
		t.Fatal("claimed saved before download", j)
	}
	select {
	case <-p.shown:
		t.Fatal("announced before local copy")
	default:
	}
	close(download)
	j = waitBackupJob(t, handler, path, "done")
	data, err := os.ReadFile(j.Path)
	if err != nil || string(data) != "complete archive fixture" || creates.Load() != 1 {
		t.Fatal("missing local backup", err, creates.Load())
	}
	select {
	case n := <-p.shown:
		if n.Title != "Workspace backup complete" || n.Hub != h.ID || strings.Contains(n.Body, j.Path) {
			t.Fatal(n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing success notification")
	}
}

func TestBackupJobFailureNotifiesAndRetriesOnlyFailedDownload(t *testing.T) {
	var creates atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST":
			creates.Add(1)
			writeJSON(w, 201, api.Backup{Name: "myco-backup-hub-20261219-073501.tar.gz"})
		case strings.HasSuffix(r.URL.Path, ".tar.gz"):
			if fail.Load() {
				writeJSON(w, 503, api.Error{Code: "unavailable", Message: "fixture interrupted copy"})
				return
			}
			io.WriteString(w, "complete archive fixture")
		default:
			writeJSON(w, 200, api.Backups{Backups: []api.Backup{}})
		}
	}))
	defer remote.Close()
	secrets := &backupSecrets{token: "fixture-console"}
	b := &Backend{Store: NewStore(filepath.Join(t.TempDir(), "hubs.json")), Secrets: secrets, Local: &Local{Home: t.TempDir()}}
	h, _ := b.Store.Add("Workspace", remote.URL)
	p := &backupPresenter{shown: make(chan notices.Toast, 4)}
	b.callPresenter = p
	handler := b.Handler()
	path := "/app/hubs/" + h.ID + "/backups/job"
	backupJobRequest(t, handler, "POST", path, nil)
	j := waitBackupJob(t, handler, path, "failed")
	if j.Name == "" || j.Path != "" || !strings.Contains(j.Error, "interrupted") {
		t.Fatal(j)
	}
	select {
	case n := <-p.shown:
		if n.Title != "Workspace backup failed" || strings.Contains(n.Body, "fixture") {
			t.Fatal(n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing failure notification")
	}
	// A new credential sees none of the prior identity's local results.
	secrets.token = "fixture-other-console"
	_, other := backupJobRequest(t, handler, "GET", path, nil)
	if other != nil {
		t.Fatal("job crossed credential boundary")
	}
	secrets.token = "fixture-console"
	fail.Store(false)
	backupJobRequest(t, handler, "POST", path, nil)
	waitBackupJob(t, handler, path, "done")
	if creates.Load() != 1 {
		t.Fatal("retry made another archive", creates.Load())
	}
	select {
	case <-p.shown:
	case <-time.After(5 * time.Second):
		t.Fatal("missing retry completion notification")
	}
}

func TestBackupJobRequiresOwnerBeforeStarting(t *testing.T) {
	var creates atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			creates.Add(1)
		}
		writeJSON(w, 403, api.Error{Code: "permission_denied", Message: "owner required"})
	}))
	defer remote.Close()
	b := &Backend{Store: NewStore(filepath.Join(t.TempDir(), "hubs.json")), Secrets: &backupSecrets{token: "fixture-agent"}}
	h, _ := b.Store.Add("Workspace", remote.URL)
	handler := b.Handler()
	path := "/app/hubs/" + h.ID + "/backups/job"
	if code, _ := backupJobRequest(t, handler, "POST", path, nil); code != 403 {
		t.Fatal(code)
	}
	if _, j := backupJobRequest(t, handler, "GET", path, nil); j != nil || creates.Load() != 0 {
		t.Fatal("unauthorized backup started")
	}
}
