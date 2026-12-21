package claude

import "github.com/myco-ai/myco/internal/harness"

func (c *claude) ResumeContext(id string) harness.ResumeContext {
	return harness.ReadResumeContext(c.TranscriptFinder.Path(id), Name)
}
