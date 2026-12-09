package machinenode

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

// writePNG writes a w×h picture of noise (so it does not compress away).
func writePNG(t *testing.T, p string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rnd := rand.New(rand.NewSource(1))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(rnd.Intn(256)), uint8(x), uint8(y), 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFileReadPreviewsAPicture(t *testing.T) {
	r := filesRig(t)
	writePNG(t, filepath.Join(r.home, "code/app/small.png"), 40, 30)
	writePNG(t, filepath.Join(r.home, "code/app/photo.png"), 2400, 1200)

	// Small: sent as it is.
	res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileReadCLI, Dir: "~/code/app/small.png"})
	f := res.Files.File
	if f == nil || f.Image == nil || f.Image.Type != "image/png" || f.Image.Width != 40 || !f.Binary || f.Text != "" {
		t.Fatalf("small: %+v", res)
	}
	// Large: scaled down to fit, as a JPEG within the budget.
	res = r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileReadCLI, Dir: "~/code/app/photo.png"})
	img := res.Files.File.Image
	if img == nil || img.Type != "image/jpeg" || img.Width != 2400 || img.Height != 1200 || len(img.Data) > api.MaxFileImage {
		t.Fatalf("photo: %+v", res.Files.File)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(img.Data))
	if err != nil || cfg.Width > previewSide || cfg.Width < cfg.Height {
		t.Fatalf("photo preview %+v %v", cfg, err)
	}
	// Not really a picture: no preview, still "binary".
	res = r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileReadCLI, Dir: "~/code/app/logo.png"})
	if res.Files.File.Image != nil || !res.Files.File.Binary {
		t.Fatalf("broken png: %+v", res.Files.File)
	}
}

func TestFileThumbs(t *testing.T) {
	r := filesRig(t)
	writePNG(t, filepath.Join(r.home, "code/app/a.png"), 800, 600)
	writePNG(t, filepath.Join(r.home, "code/app/b.png"), 20, 20)
	res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileThumbsCLI, Dir: "~/code/app"})
	if res.Error != "" || res.Files == nil || res.Files.Entries != nil {
		t.Fatalf("thumbs: %+v", res)
	}
	th := res.Files.Thumbs
	if len(th) != 2 || th["a.png"].Type != "image/jpeg" || th["a.png"].Width != 800 || len(th["a.png"].Data) > thumbBytes || th["b.png"].Type != "image/png" {
		t.Fatalf("thumbs: %d %+v", len(th), th)
	}
	if _, ok := th["logo.png"]; ok {
		t.Fatal("an unreadable picture has no thumbnail")
	}
	// Only its owner.
	if res := r.run(t, "@someone", api.SpawnRequest{CLI: api.FileThumbsCLI, Dir: "~/code/app"}); !res.Denied {
		t.Fatalf("not owner: %+v", res)
	}
	// A link to a picture outside the allowed folders is left out.
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		writePNG(t, filepath.Join(outside, "x.png"), 10, 10)
		if err := os.Symlink(filepath.Join(outside, "x.png"), filepath.Join(r.home, "code/app/x.png")); err != nil {
			t.Fatal(err)
		}
		res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileThumbsCLI, Dir: "~/code/app"})
		if _, ok := res.Files.Thumbs["x.png"]; ok {
			t.Fatal("a link outside the allowed folders has no thumbnail")
		}
	}
}
