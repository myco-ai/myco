package tunnel

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConnectLogRedactsSplitSecretsAndBoundsHistory(t *testing.T) {
	dir := t.TempDir()
	w, err := newConnectLog(dir, "fixture-run-secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"starting\nfixture-run-", "secret\nAuthorization: Bearer other-secret\n", strings.Repeat("x", 70<<10) + "fixture-run-secret\n", "readyConnections=4\n"} {
		if _, err = w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "connect-cloudflared.log")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "fixture-run") || strings.Contains(string(b), "other-secret") || !strings.Contains(string(b), "readyConnections=4") {
		t.Fatal("unsafe or missing diagnostics")
	}
	if st, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	w, err = newConnectLog(dir, "fixture-run-secret")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1400; i++ {
		if _, err = w.Write([]byte(strings.Repeat("a", 1023) + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	w.Write([]byte("newest diagnostic\n"))
	w.Close()
	b, err = os.ReadFile(path)
	if err != nil || len(b) > connectLogLimit || !strings.HasSuffix(string(b), "newest diagnostic\n") {
		t.Fatal(len(b), err)
	}
}
