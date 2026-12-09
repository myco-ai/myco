package machinenode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/osutil"
)

// files answers FilesCLI (list the folder in sr.Dir), FileThumbsCLI (its
// pictures' thumbnails) and FileReadCLI (read the file in sr.Dir, a
// picture's preview with it): read-only, for the computer's owner, inside the
// folders sessions may start in and outside credentials directories.
func (n *Node) files(ctx context.Context, req harness.Request, sr api.SpawnRequest) api.SpawnResult {
	cli := strings.TrimSpace(sr.CLI)
	read := cli == api.FileReadCLI
	if req.From != AdminSender {
		return denied("only the computer's owner may look at its files")
	}
	// The hub checked its owner; this computer checks it is the owner it
	// accepted.
	if err := n.ownerCheck(ctx); err != nil {
		return denied("%s", err.Error())
	}
	roots := n.fileRoots()
	if len(roots) == 0 {
		return api.SpawnResult{CLI: cli, Error: "this computer has no folder to look in"}
	}
	want := strings.TrimSpace(sr.Dir)
	if want == "" {
		if read {
			return api.SpawnResult{CLI: cli, Error: "name the file to read"}
		}
		want = roots[0].shown
	}
	real, err := n.filePath(want, roots)
	if err != nil {
		return api.SpawnResult{CLI: cli, Error: err.Error()}
	}
	out := &api.MachineFiles{Path: n.tilde(real)}
	for _, r := range roots {
		out.Roots = append(out.Roots, r.shown)
	}
	if read {
		f, err := readFile(real)
		if err != nil {
			return api.SpawnResult{CLI: cli, Error: err.Error()}
		}
		out.File = f
		if imageType(real) != "" {
			// A picture: a preview to look at, when it can be read.
			if img, err := previewImage(real, f.Size, api.MaxFileImage); err == nil {
				out.File.Image, out.File.Binary, out.File.Text, out.File.Truncated = img, true, "", false
			}
		}
	} else {
		out.Entries, out.More, err = listDir(real)
		if err != nil {
			return api.SpawnResult{CLI: cli, Error: err.Error()}
		}
		if cli == api.FileThumbsCLI {
			// Only the pictures: the App has the folder already.
			out.Thumbs, out.Entries, out.More = n.thumbs(real, out.Entries, roots), nil, false
		}
	}
	return api.SpawnResult{CLI: cli, Files: out}
}

type fileRoot struct {
	real  string // resolved
	shown string // as the owner reads it (~ for home)
}

// fileRoots are the folders sessions may start in (spawn.dirs, else home),
// resolved; ones that do not exist are left out.
func (n *Node) fileRoots() []fileRoot {
	dirs := n.Policy.Dirs
	if len(dirs) == 0 {
		dirs = []string{"~"}
	}
	var out []fileRoot
	seen := map[string]bool{}
	for _, d := range dirs {
		real, err := filepath.EvalSymlinks(n.expand(d))
		if err != nil || seen[real] {
			continue
		}
		if st, err := os.Stat(real); err != nil || !st.IsDir() {
			continue
		}
		seen[real] = true
		out = append(out, fileRoot{real: real, shown: n.tilde(real)})
	}
	return out
}

// filePath resolves p (absolute or ~/…) inside one of roots, outside
// credentials directories.
func (n *Node) filePath(p string, roots []fileRoot) (string, error) {
	abs := n.expand(p)
	if !filepath.IsAbs(abs) {
		return "", fmt.Errorf("%q must be absolute or start with ~/", p)
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(abs))
	if err != nil {
		return "", fmt.Errorf("%s does not exist on this computer", p)
	}
	inside := false
	for _, r := range roots {
		if osutil.Within(real, r.real) {
			inside = true
			break
		}
	}
	if !inside {
		shown := make([]string, len(roots))
		for i, r := range roots {
			shown[i] = r.shown
		}
		return "", fmt.Errorf("%s is outside the folders this computer allows (%s)", p, strings.Join(shown, ", "))
	}
	if osutil.InCredentialDir(real) {
		return "", fmt.Errorf("%s is in a credentials directory, which is never shown", p)
	}
	return real, nil
}

// tilde writes p with ~ for the home folder (forward slashes after it).
func (n *Node) tilde(p string) string {
	home := n.Policy.Home
	if home == "" {
		return p
	}
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	rel, err := filepath.Rel(home, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return p
	}
	if rel == "." {
		return "~"
	}
	return "~/" + filepath.ToSlash(rel)
}

// listDir lists a folder: folders first, then by name (case aside), at
// most api.MaxFileEntries (more: some left out).
func listDir(dir string) ([]api.MachineFileEntry, bool, error) {
	st, err := os.Stat(dir)
	if err != nil {
		return nil, false, err
	}
	if !st.IsDir() {
		return nil, false, errors.New("not a folder")
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, fmt.Errorf("cannot read this folder: %v", err)
	}
	out := make([]api.MachineFileEntry, 0, len(ents))
	for _, e := range ents {
		info, err := e.Info()
		if err != nil {
			continue
		}
		ent := api.MachineFileEntry{Name: e.Name(), Dir: info.IsDir(), Size: info.Size(), Modified: info.ModTime().UTC()}
		if info.Mode()&os.ModeSymlink != 0 {
			ent.Link = true
			if t, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				ent.Dir, ent.Size = t.IsDir(), t.Size()
			}
		}
		if ent.Dir {
			ent.Size = 0
		}
		out = append(out, ent)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	more := len(out) > api.MaxFileEntries
	if more {
		out = out[:api.MaxFileEntries]
	}
	return out, more, nil
}

// readFile reads a regular file's text, up to api.MaxFileRead bytes; a
// file that is not text says so, without its bytes.
func readFile(p string) (*api.MachineFileContent, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a file")
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("cannot read this file: %v", err)
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, api.MaxFileRead+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read this file: %v", err)
	}
	out := &api.MachineFileContent{Size: st.Size(), Modified: st.ModTime().UTC()}
	if len(buf) > api.MaxFileRead {
		buf, out.Truncated = buf[:api.MaxFileRead], true
	}
	if out.Truncated {
		// Cut at a whole character.
		for i := 0; i < utf8.UTFMax && len(buf) > 0 && !utf8.Valid(buf); i++ {
			buf = buf[:len(buf)-1]
		}
	}
	if bytes.IndexByte(buf, 0) >= 0 || !utf8.Valid(buf) {
		out.Binary, out.Truncated = true, false
		return out, nil
	}
	out.Text = string(buf)
	return out, nil
}
