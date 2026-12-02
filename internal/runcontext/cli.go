package runcontext

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type cliPin struct {
	source string
	info   os.FileInfo
	binary string
}

// CLI pins a verified, context-aware CLI ahead of user PATH entries. A copied
// executable cannot silently become an old CLI during an in-place downgrade.
// Unsupported CLIs retain the legacy environment and cold-transport behavior.
func (s *Store) CLI(ctx context.Context, env []string) (string, bool) {
	s.pinMu.Lock()
	defer s.pinMu.Unlock()
	// A cancelled turn must not make a transient probe failure sticky.
	defer func() {
		if ctx.Err() != nil && s.pin.binary == "" {
			s.pin = cliPin{}
		}
	}()
	source := EnvValue(env, "MYCO_BIN")
	if source == "" {
		for _, dir := range filepath.SplitList(EnvValue(env, "PATH")) {
			p := filepath.Join(dir, cliName())
			if st, e := os.Stat(p); e == nil && st.Mode().IsRegular() {
				source = p
				break
			}
		}
	}
	if source == "" {
		return "", false
	}
	source, err := filepath.Abs(source)
	if err != nil {
		return "", false
	}
	st, err := os.Stat(source)
	if err != nil || !st.Mode().IsRegular() || runtime.GOOS != "windows" && st.Mode().Perm()&0111 == 0 {
		return "", false
	}
	if p := s.pin; p.binary != "" && p.source == source && p.info != nil && os.SameFile(p.info, st) && p.info.Size() == st.Size() && p.info.ModTime() == st.ModTime() {
		if st, err := os.Stat(p.binary); err == nil && st.Mode().IsRegular() {
			return p.binary, true
		}
	}
	s.pin = cliPin{source: source, info: st}
	// Test executables may treat arbitrary CLI argv as a request to run their
	// entire suite. They are not installed CLIs and must never be probed.
	if info, err := buildinfo.ReadFile(source); err == nil && strings.HasSuffix(info.Path, ".test") {
		return "", false
	}
	cache := filepath.Join(filepath.Dir(s.dir), "cli")
	if privateDir(cache) != nil {
		return "", false
	}
	f, err := os.Open(source)
	if err != nil {
		return "", false
	}
	defer f.Close()
	copy, err := os.CreateTemp(cache, ".cli-*")
	if err != nil {
		return "", false
	}
	tmp := copy.Name()
	defer os.Remove(tmp)
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(copy, h), io.LimitReader(f, 256<<20))
	if err == nil {
		err = copy.Chmod(0700)
	}
	if err == nil {
		err = copy.Sync()
	}
	closeErr := copy.Close()
	if err != nil || closeErr != nil {
		return "", false
	}
	after, err := os.Stat(source)
	if err != nil || !os.SameFile(st, after) || st.Size() != after.Size() || st.ModTime() != after.ModTime() || st.Size() > 256<<20 {
		return "", false
	}
	dir := filepath.Join(cache, hex.EncodeToString(h.Sum(nil)))
	created := false
	if err := os.Mkdir(dir, 0700); err == nil {
		created = true
	}
	if privateDir(dir) != nil {
		return "", false
	}
	bin := filepath.Join(dir, cliName())
	// The private cache is immutable by convention; verify existing bytes too.
	if b, e := os.ReadFile(bin); e == nil {
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != hex.EncodeToString(h.Sum(nil)) {
			return "", false
		}
	} else if !os.IsNotExist(e) || os.Rename(tmp, bin) != nil {
		return "", false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, bin, "runner", "context", "capabilities")
	cmd.Env = append(append([]string{}, env...), Legacy(Data{})...)
	var out limitedOutput
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil {
		return "", false
	}
	var caps struct {
		Protocol int `json:"run_context_protocol"`
	}
	if out.truncated || json.Unmarshal(bytes.TrimSpace(out.b), &caps) != nil || caps.Protocol != Protocol {
		return "", false
	}
	if err := s.retainCLI(cache, filepath.Base(dir), created); err != nil {
		return "", false
	}
	s.pin.binary = bin
	pruneCLIs(cache, filepath.Base(dir))
	return bin, true
}

type limitedOutput struct {
	b         []byte
	truncated bool
}

func (b *limitedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if len(b.b)+len(p) > 1024 {
		b.truncated = true
	}
	if len(b.b) < 1024 {
		remaining := 1024 - len(b.b)
		if len(p) > remaining {
			p = p[:remaining]
		}
		b.b = append(b.b, p...)
	}
	return n, nil
}
func cliName() string {
	if runtime.GOOS == "windows" {
		return "myco.exe"
	}
	return "myco"
}

func PinnedEnvironment(binary string, env []string) []string {
	path := EnvValue(env, "PATH")
	if path == "" {
		path = os.Getenv("PATH")
	}
	return []string{"MYCO_BIN=" + binary, "PATH=" + filepath.Dir(binary) + string(os.PathListSeparator) + path}
}
