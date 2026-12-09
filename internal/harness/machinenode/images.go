package machinenode

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // decoders for previews
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/myco-ai/myco/internal/api"
)

// Pictures in the Files view: a preview of one, and thumbnails of a
// folder's. They travel in a message, so they are scaled down here first.

var imageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".bmp": "image/bmp",
}

const (
	previewSide   = 1600     // longest side of a preview
	thumbSide     = 192      // of a thumbnail
	thumbBytes    = 6 << 10  // one thumbnail at most
	maxImageFile  = 64 << 20 // larger files are not decoded
	maxPixels     = 60e6     // nor larger pictures
	thumbsTimeout = 12 * time.Second
)

// imageType is the MIME type of a picture by its name, or "".
func imageType(name string) string {
	return imageTypes[strings.ToLower(filepath.Ext(name))]
}

// previewImage is a picture to look at: as it is when small enough, else
// scaled to fit previewSide within budget bytes.
func previewImage(p string, size int64, budget int) (*api.MachineImage, error) {
	return scaledImage(p, size, previewSide, budget)
}

func scaledImage(p string, size int64, side, budget int) (*api.MachineImage, error) {
	typ := imageType(p)
	if typ == "" {
		return nil, errors.New("not a picture")
	}
	if size > maxImageFile {
		return nil, errors.New("too large to show")
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, errors.New("not a picture this computer can read")
	}
	if float64(cfg.Width)*float64(cfg.Height) > maxPixels {
		return nil, errors.New("too large to show")
	}
	// Small enough as it is (keeps transparency and animation); BMP is
	// re-encoded, browsers show it poorly.
	if typ != "image/bmp" && size <= int64(budget) && cfg.Width <= side && cfg.Height <= side {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(f, int64(budget)+1))
		if err == nil && len(b) <= budget {
			return &api.MachineImage{Type: typ, Data: b, Width: cfg.Width, Height: cfg.Height}, nil
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, errors.New("not a picture this computer can read")
	}
	data, err := fitJPEG(src, side, budget)
	if err != nil {
		return nil, err
	}
	return &api.MachineImage{Type: "image/jpeg", Data: data, Width: cfg.Width, Height: cfg.Height}, nil
}

// fitJPEG scales src to fit side and encodes it as a JPEG within budget,
// lowering the quality, then the size, until it fits.
func fitJPEG(src image.Image, side, budget int) ([]byte, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("an empty picture")
	}
	for try := 0; try < 4; try++ {
		tw, th := fit(w, h, side)
		dst := image.NewRGBA(image.Rect(0, 0, tw, th))
		// Transparent parts on white, as a viewer shows them.
		draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		xdraw.BiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)
		for _, q := range []int{82, 70, 58} {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: q}); err != nil {
				return nil, err
			}
			if buf.Len() <= budget {
				return buf.Bytes(), nil
			}
		}
		side = side * 3 / 4
	}
	return nil, errors.New("too large to show")
}

// fit scales w×h down (never up) so its longest side is at most side.
func fit(w, h, side int) (int, int) {
	if w <= side && h <= side {
		return w, h
	}
	if w >= h {
		return side, max(1, h*side/w)
	}
	return max(1, w*side/h), side
}

// thumbs makes thumbnails of the pictures among entries in dir, in their
// order: at most api.MaxThumbs, api.MaxThumbBytes in all, for as long as
// thumbsTimeout allows; ones that cannot be read, or links that lead
// outside roots, are left out.
func (n *Node) thumbs(dir string, entries []api.MachineFileEntry, roots []fileRoot) map[string]api.MachineImage {
	out := map[string]api.MachineImage{}
	total := 0
	deadline := time.Now().Add(thumbsTimeout)
	for _, e := range entries {
		if e.Dir || imageType(e.Name) == "" {
			continue
		}
		if len(out) >= api.MaxThumbs || total+thumbBytes > api.MaxThumbBytes || time.Now().After(deadline) {
			break
		}
		p := filepath.Join(dir, e.Name)
		if e.Link {
			real, err := n.filePath(p, roots)
			if err != nil {
				continue
			}
			p = real
		}
		img, err := scaledImage(p, e.Size, thumbSide, thumbBytes)
		if err != nil {
			continue
		}
		out[e.Name] = *img
		total += len(img.Data) + len(e.Name)
	}
	return out
}
