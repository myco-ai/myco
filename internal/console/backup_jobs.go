package console

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/backup"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/console/notices"
	"github.com/myco-ai/myco/internal/uilocale"
)

type backupJobKey struct {
	hub        string
	credential [32]byte
}

type backupJobs struct {
	sync.Mutex
	jobs map[backupJobKey]api.LocalBackupJob
}

func backupRunning(j api.LocalBackupJob) bool {
	return j.State == "creating" || j.State == "downloading"
}

func (b *Backend) backupJob(h Hub, c *client.Client) *api.LocalBackupJob {
	b.backupJobs.Lock()
	defer b.backupJobs.Unlock()
	j, ok := b.backupJobs.jobs[backupJobKey{h.ID, c.CredentialFingerprint()}]
	if !ok {
		return nil
	}
	return &j
}

func (b *Backend) startBackupJob(w http.ResponseWriter, r *http.Request, c *client.Client, h Hub) {
	// Preserve the remote owner's authorization boundary, including when a
	// different person has since signed in to this saved workspace.
	if _, err := c.Backups(r.Context()); err != nil {
		writeErr(w, err)
		return
	}
	key := backupJobKey{h.ID, c.CredentialFingerprint()}
	b.backupJobs.Lock()
	if b.backupJobs.jobs == nil {
		b.backupJobs.jobs = map[backupJobKey]api.LocalBackupJob{}
	}
	previous := b.backupJobs.jobs[key]
	if backupRunning(previous) {
		b.backupJobs.Unlock()
		writeJSON(w, http.StatusAccepted, previous)
		return
	}
	j := api.LocalBackupJob{ID: "bkj_" + randomHex(12), State: "creating", StartedAt: time.Now()}
	// A failed download retains the backup that was actually made. Retry the
	// copy, rather than making another full archive or treating it as saved.
	if previous.State == "failed" && previous.Name != "" {
		j.Name, j.State = previous.Name, "downloading"
	}
	b.backupJobs.jobs[key] = j
	b.backupJobs.Unlock()
	go b.runBackupJob(key, j, c, h)
	writeJSON(w, http.StatusAccepted, j)
}

func (b *Backend) runBackupJob(key backupJobKey, j api.LocalBackupJob, c *client.Client, h Hub) {
	// A request or dialog going away must not cancel either backup step.
	// The App must remain running; the old per-stage bounds are preserved.
	var err error
	if j.Name == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		var made *api.Backup
		made, err = c.CreateBackup(ctx)
		cancel()
		if err == nil && (made == nil || !backup.ValidName(made.Name)) {
			err = fmt.Errorf("the workspace did not return a valid new backup")
		}
		if err == nil {
			j.Name, j.State = made.Name, "downloading"
			b.backupJobs.Lock()
			b.backupJobs.jobs[key] = j
			b.backupJobs.Unlock()
		}
	}
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
		// Manual creation can reuse a second-resolution archive name. Always
		// download its fresh bytes, rather than trust an older local namesake.
		j.Path, err = b.saveBackupCopy(ctx, c, h, j.Name, true)
		cancel()
	}
	now := time.Now()
	j.FinishedAt = &now
	j.State = "done"
	if err != nil {
		j.State, j.Error = "failed", clipRunes(errText(err), 500)
	}
	b.backupJobs.Lock()
	b.backupJobs.jobs[key] = j
	b.backupJobs.Unlock()
	b.backupJobNotice(j, h)
}

func (b *Backend) backupJobNotice(j api.LocalBackupJob, h Hub) {
	b.callPresenterMu.RLock()
	p := b.callPresenter
	b.callPresenterMu.RUnlock()
	if p == nil {
		return
	}
	language := b.UILang()
	title := uilocale.Text(language, "工作区备份已完成", "Workspace backup complete")
	body := uilocale.Text(language, "备份已存到这台电脑。可在设置 › 工作区查看。", "The backup is saved on this computer. View it in Settings › Workspaces.")
	if j.State == "failed" {
		title = uilocale.Text(language, "工作区备份失败", "Workspace backup failed")
		body = uilocale.Text(language, "未能完成备份或保存。请在设置 › 工作区查看原因并重试。", "The backup or local copy could not finish. Check Settings › Workspaces and retry.")
	}
	// No raw errors, archive paths or credentials in OS notification banners.
	_ = p.Show(notices.Toast{ID: "backup:" + j.ID, Title: title, Subtitle: h.Name, Body: body, Hub: h.ID})
}
