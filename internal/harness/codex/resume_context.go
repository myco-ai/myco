package codex

import "github.com/myco-ai/myco/internal/harness"

func (c *codex) ResumeContext(id string) harness.ResumeContext {
	return harness.ReadResumeContext(c.TranscriptFinder.Path(id), Name)
}
