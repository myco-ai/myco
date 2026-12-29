package console

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An export the app rendered is saved to Downloads under its name (never
// another kind of file), and shown.
func TestExportSavesToDownloads(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, "Downloads"), 0o755); err != nil {
		t.Fatal(err)
	}
	var shown string
	was := revealExport
	revealExport = func(p string) { shown = p }
	defer func() { revealExport = was }()
	b := &Backend{Store: NewStore(filepath.Join(t.TempDir(), "hubs.json"))}
	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	post := func(body string) (*http.Response, []byte) {
		resp, err := http.Post(srv.URL+"/app/export", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}
	resp, raw := post(`{"name":"和 pm-codex 的对话.md","content":"# 对话导出\n"}`)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, raw)
	}
	want := filepath.Join(home, "Downloads", "和 pm-codex 的对话.md")
	if got, _ := os.ReadFile(want); string(got) != "# 对话导出\n" || shown != want {
		t.Fatalf("saved %q, shown %q", got, shown)
	}
	// Again: a second file, not overwritten.
	if resp, raw := post(`{"name":"和 pm-codex 的对话.md","content":"x"}`); resp.StatusCode != 200 || !strings.Contains(string(raw), "(1).md") {
		t.Fatalf("second: %d %s", resp.StatusCode, raw)
	}
	// A long conversation: past the 1 MB other requests may have.
	long := strings.Repeat("一条很长的消息\n", 300_000)
	in, _ := json.Marshal(map[string]string{"name": "long.md", "content": long})
	if resp, raw := post(string(in)); resp.StatusCode != 200 {
		t.Fatalf("a long one: %d %s", resp.StatusCode, raw)
	}
	if got, _ := os.ReadFile(filepath.Join(home, "Downloads", "long.md")); string(got) != long {
		t.Fatalf("a long one was saved as %d bytes, want %d", len(got), len(long))
	}
	if resp, _ := post(`{"name":"run.sh","content":"x"}`); resp.StatusCode != 400 {
		t.Fatalf("another kind of file: %d", resp.StatusCode)
	}
}

// An export that is called off leaves no file, however far it was; one that
// was saved first says where it is.
func TestExportCanceled(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shown := 0
	was := revealExport
	revealExport = func(string) { shown++ }
	defer func() { revealExport = was }()
	b := &Backend{Store: NewStore(filepath.Join(t.TempDir(), "hubs.json"))}
	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	post := func(path string, in map[string]string) (int, map[string]string) {
		raw, _ := json.Marshal(in)
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(string(raw)))
		if err != nil {
			t.Error(err)
			return 0, nil
		}
		defer resp.Body.Close()
		out := map[string]string{}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	files := func() int {
		ls, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		return len(ls)
	}
	// Before its content has come.
	if code, out := post("/app/export/cancel", map[string]string{"id": "early"}); code != 200 || out["path"] != "" {
		t.Fatalf("early: %d %v", code, out)
	}
	if code, out := post("/app/export", map[string]string{"id": "early", "name": "a.md", "content": "x"}); code != 200 || out["path"] != "" || files() != 0 || shown != 0 {
		t.Fatalf("saved after it was canceled: %d %v, %d files, shown %d", code, out, files(), shown)
	}
	// After it was saved: it stays, and the answer says where.
	_, saved := post("/app/export", map[string]string{"id": "late", "name": "b.md", "content": "x"})
	if code, out := post("/app/export/cancel", map[string]string{"id": "late"}); code != 200 || out["path"] == "" || out["path"] != saved["path"] || files() != 1 {
		t.Fatalf("late: %d %v, saved %v, %d files", code, out, saved, files())
	}
	if code, _ := post("/app/export/cancel", map[string]string{}); code != 400 {
		t.Fatalf("no id: %d", code)
	}
	// At any moment in between: the answer to the cancel, the answer to the
	// export and the folder all say the same.
	content := strings.Repeat("一条很长的消息\n", 20_000)
	canceled, start := 0, time.Now()
	post("/app/export", map[string]string{"id": "timed", "name": "timed.md", "content": content})
	took := time.Since(start)
	for i := range 40 {
		had := files()
		id := fmt.Sprintf("race-%d", i)
		type answer struct {
			code int
			out  map[string]string
		}
		got := make(chan answer, 1)
		go func() {
			code, out := post("/app/export", map[string]string{"id": id, "name": id + ".md", "content": content})
			got <- answer{code, out}
		}()
		time.Sleep(took * time.Duration(i) / 30)
		_, off := post("/app/export/cancel", map[string]string{"id": id})
		after := files()
		a := <-got
		if off["path"] == "" {
			canceled++
			if a.code != 200 || a.out["path"] != "" || after != had || files() != had {
				t.Fatalf("canceled at step %d, but: %d %v, %d files, then %d, before %d", i, a.code, a.out, after, files(), had)
			}
		} else if a.code != 200 || a.out["path"] != off["path"] || files() != had+1 {
			t.Fatalf("saved at step %d, but: %d %v, cancel says %v", i, a.code, a.out, off)
		}
	}
	t.Logf("%d of 40 were canceled in time", canceled)
}

// While it is being written: the half-written file is taken away.
func TestExportCanceledHalfway(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var e exportRuns
	e.mu.Lock()
	r := e.get("x")
	r.started = true
	e.mu.Unlock()
	half := &halfway{then: func() {
		e.mu.Lock()
		r.canceled = true
		e.mu.Unlock()
	}}
	if p, err := writeToDownloads("half.md", io.MultiReader(half, &exportReader{r: strings.NewReader("rest"), e: &e, run: r})); err == nil {
		t.Fatalf("written whole: %s", p)
	}
	if _, err := os.Stat(filepath.Join(home, "half.md")); !half.read || !os.IsNotExist(err) {
		t.Fatalf("half a file is left: %v", err)
	}
}

type halfway struct {
	read bool
	then func()
}

func (h *halfway) Read(p []byte) (int, error) {
	if h.read {
		return 0, io.EOF
	}
	h.read = true
	h.then()
	return copy(p, "half"), nil
}

// A page saves its video (视频剪辑's export) to Downloads, past the 20 MB a
// document may have; programs are still refused.
func TestPageDownloadSavesVideo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, "Downloads"), 0o755); err != nil {
		t.Fatal(err)
	}
	was := revealExport
	revealExport = func(string) {}
	defer func() { revealExport = was }()
	b := &Backend{Store: NewStore(filepath.Join(t.TempDir(), "hubs.json"))}
	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	post := func(name string, body io.Reader) (int, string) {
		resp, err := http.Post(srv.URL+"/app/page-download?name="+name, "application/octet-stream", body)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	big := strings.Repeat("v", maxPageDownload+1024)
	if code, raw := post("cut.mp4", strings.NewReader(big)); code != 200 || !strings.Contains(raw, "cut.mp4") {
		t.Fatalf("video: %d %s", code, raw)
	}
	if st, err := os.Stat(filepath.Join(home, "Downloads", "cut.mp4")); err != nil || st.Size() != int64(len(big)) {
		t.Fatalf("saved video: %v %v", st, err)
	}
	if code, _ := post("report.pdf", strings.NewReader(big)); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a document past 20 MB: %d", code)
	}
	if _, err := os.Stat(filepath.Join(home, "Downloads", "report.pdf")); !os.IsNotExist(err) {
		t.Fatalf("a refused file is not left behind: %v", err)
	}
	if code, _ := post("tool.exe", strings.NewReader("MZ")); code != 400 {
		t.Fatalf("a program: %d", code)
	}
}
