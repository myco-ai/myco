package harness

import (
	"path/filepath"
	"testing"
)

func TestAsideCredentialPathsCoverProviderAndDeveloperStores(t *testing.T) {
	home := t.TempDir()
	seen := map[string]bool{}
	for _, p := range AsideCredentialPaths([]string{"HOME=" + home}) {
		seen[p] = true
	}
	for _, name := range []string{".cc-switch", ".git-credentials", ".config/git/credentials", ".pypirc", ".cargo/credentials", ".cargo/credentials.toml"} {
		if !seen[filepath.Join(home, name)] {
			t.Fatal("credential store omitted", name)
		}
	}
}
