package tunnel

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const connectLogLimit = 1 << 20

// Child output is untrusted. Buffer whole bounded lines so a secret split
// across Write calls is removed before anything reaches the private log.
type connectLog struct {
	mu           sync.Mutex
	path, secret string
	line         []byte
	dropping     bool
	f            *os.File
	onLine       func(string) // receives only the redacted, bounded line
}

func newConnectLog(dir, secret string) (*connectLog, error) {
	p := filepath.Join(dir, "connect-cloudflared.log")
	if st, err := os.Lstat(p); err == nil && !st.Mode().IsRegular() {
		return nil, fmt.Errorf("Connect log is not a regular file")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, err
	}
	return &connectLog{path: p, secret: secret, f: f}, nil
}

func (l *connectLog) appendLine(line []byte) error {
	if l.f == nil {
		return io.ErrClosedPipe
	}
	text := string(line)
	if l.secret != "" {
		text = strings.ReplaceAll(text, l.secret, "[redacted]")
	}
	// No credential-bearing settings/header lines, even if an unexpected child
	// version emits a token other than the one supplied by this process.
	lower := strings.ToLower(text)
	if strings.Contains(lower, "authorization") || strings.Contains(lower, "token=") || strings.Contains(lower, `"token"`) || strings.Contains(lower, "bearer ") {
		text = "[credential-bearing log line omitted]"
	}
	b := append([]byte(text), '\n')
	if l.onLine != nil {
		l.onLine(text)
	}
	st, err := l.f.Stat()
	if err != nil {
		return err
	}
	if st.Size()+int64(len(b)) > connectLogLimit {
		keep := min(st.Size(), int64(connectLogLimit/2))
		old := make([]byte, keep)
		if _, err = l.f.ReadAt(old, st.Size()-keep); err != nil {
			return err
		}
		if at := bytes.IndexByte(old, '\n'); at >= 0 {
			old = old[at+1:]
		}
		// Keep the existing private descriptor through truncation; no second
		// file or path reopen can retain old credentials or grow without bound.
		if err = l.f.Truncate(0); err != nil {
			return err
		}

		if _, err = l.f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if _, err = l.f.Write(old); err != nil {
			return err
		}
	}
	// Seek under the writer lock: Windows append-only handles cannot truncate.
	if _, err = l.f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	_, err = l.f.Write(b)
	return err
}

func (l *connectLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, ch := range p {
		if ch == '\n' {
			if !l.dropping {
				if err := l.appendLine(l.line); err != nil {
					return 0, err
				}
			}
			l.line = l.line[:0]
			l.dropping = false
			continue
		}
		if l.dropping {
			continue
		}
		if len(l.line) >= 64<<10 {
			l.line = nil
			l.dropping = true
			continue
		}
		l.line = append(l.line, ch)
	}
	return len(p), nil
}

func (l *connectLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	if !l.dropping && len(l.line) > 0 {
		_ = l.appendLine(l.line)
	}
	l.secret = ""
	l.line = nil
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
