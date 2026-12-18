package agentsecret

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/url"
	"sort"
	"strings"
	"sync"
)

// MinMasked is the shortest value masked in output: shorter ones would
// mask ordinary text (a command says so instead).
const MinMasked = 8

type needle struct {
	b     []byte
	label []byte
}

// Redactor masks secrets' values in output, also as they appear encoded
// (base64, base64url, URL-escaped, hex), and across writes: a value cut in
// two by the way a program writes is still masked. It is best effort: a
// program that transforms a value otherwise (splits it, encrypts it) is not
// caught.
type Redactor struct {
	needles []needle
	max     int
}

// NewRedactor masks values (by secret name) with "[redacted:NAME]".
// Values shorter than MinMasked are not masked.
func NewRedactor(values map[string][]byte) *Redactor {
	r := &Redactor{}
	seen := map[string]bool{}
	names := make([]string, 0, len(values))
	for n := range values {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		label := []byte("[redacted:" + name + "]")
		for _, v := range variants(values[name]) {
			if len(v) < MinMasked || seen[v] {
				continue
			}
			seen[v] = true
			r.needles = append(r.needles, needle{b: []byte(v), label: label})
		}
	}
	// Longest first: a value's longer encoding wins over a part of it.
	sort.SliceStable(r.needles, func(i, j int) bool { return len(r.needles[i].b) > len(r.needles[j].b) })
	for _, n := range r.needles {
		r.max = max(r.max, len(n.b))
	}
	return r
}

// variants are the forms a value is masked in.
func variants(v []byte) []string {
	if len(v) < MinMasked {
		return nil
	}
	s := string(v)
	out := []string{s, url.QueryEscape(s), url.PathEscape(s), hex.EncodeToString(v), strings.ToUpper(hex.EncodeToString(v))}
	// Base64 of the value wherever it sits in a longer encoded text: at
	// each of the three byte alignments, the characters that depend on the
	// value alone.
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		for k := 0; k < 3; k++ {
			buf := append(make([]byte, k), v...)
			e := enc.EncodeToString(buf)
			from := (8*k + 5) / 6
			to := (8 * (k + len(v))) / 6 // exclusive: the last whole character
			if to > from && to <= len(e) {
				out = append(out, e[from:to])
			}
		}
		out = append(out, enc.EncodeToString(v))
	}
	return out
}

// Mask masks a whole text at once.
func (r *Redactor) Mask(b []byte) []byte {
	out, _ := r.scan(b, true)
	return out
}

// scan masks b; unless final, it stops where the rest could still be the
// start of a value (returned as rest, to scan with what comes next).
func (r *Redactor) scan(b []byte, final bool) (out, rest []byte) {
	if len(r.needles) == 0 {
		return b, nil
	}
	out = make([]byte, 0, len(b))
	i := 0
scan:
	for i < len(b) {
		tail := b[i:]
		for _, n := range r.needles {
			if bytes.HasPrefix(tail, n.b) {
				out = append(out, n.label...)
				i += len(n.b)
				continue scan
			}
		}
		if !final && len(tail) < r.max {
			for _, n := range r.needles {
				if len(tail) < len(n.b) && bytes.HasPrefix(n.b, tail) {
					break scan // may be a value cut by this write
				}
			}
		}
		out = append(out, b[i])
		i++
	}
	return out, b[i:]
}

// Writer masks what is written through it to w. Close writes what it
// held back.
func (r *Redactor) Writer(w io.Writer) io.WriteCloser {
	return &redactWriter{r: r, w: w}
}

type redactWriter struct {
	mu      sync.Mutex
	r       *Redactor
	w       io.Writer
	pending []byte
}

func (x *redactWriter) Write(p []byte) (int, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.pending = append(x.pending, p...)
	out, rest := x.r.scan(x.pending, false)
	x.pending = append([]byte(nil), rest...)
	if len(out) > 0 {
		if _, err := x.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (x *redactWriter) Close() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	out, _ := x.r.scan(x.pending, true)
	x.pending = nil
	if len(out) > 0 {
		_, err := x.w.Write(out)
		return err
	}
	return nil
}
