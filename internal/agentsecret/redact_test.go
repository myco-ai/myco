package agentsecret

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"
)

const fake = "fake/Token+value=42-not-real"

func masked(t *testing.T, r *Redactor, chunks ...string) string {
	t.Helper()
	var out bytes.Buffer
	w := r.Writer(&out)
	for _, c := range chunks {
		if _, err := w.Write([]byte(c)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestRedactorMasksAcrossWrites(t *testing.T) {
	r := NewRedactor(map[string][]byte{"API_KEY": []byte(fake)})
	text := "token is " + fake + " ok"
	for cut := 0; cut <= len(text); cut++ {
		got := masked(t, r, text[:cut], text[cut:])
		if got != "token is [redacted:API_KEY] ok" {
			t.Fatalf("cut at %d: %q", cut, got)
		}
	}
	// One byte at a time.
	var chunks []string
	for _, c := range text {
		chunks = append(chunks, string(c))
	}
	if got := masked(t, r, chunks...); strings.Contains(got, fake) || !strings.Contains(got, "[redacted:API_KEY]") {
		t.Fatalf("byte by byte: %q", got)
	}
	// Text that only starts like the value is passed on whole.
	if got := masked(t, r, "fake/Tok", "en other"); got != "fake/Token other" {
		t.Fatalf("near miss: %q", got)
	}
}

func TestRedactorMasksEncodedForms(t *testing.T) {
	r := NewRedactor(map[string][]byte{"API_KEY": []byte(fake)})
	forms := map[string]string{
		"base64":    base64.StdEncoding.EncodeToString([]byte(fake)),
		"base64url": base64.URLEncoding.EncodeToString([]byte(fake)),
		"url":       url.QueryEscape(fake),
		"path":      url.PathEscape(fake),
		"hex":       hex.EncodeToString([]byte(fake)),
		"HEX":       strings.ToUpper(hex.EncodeToString([]byte(fake))),
		// Basic auth: the value inside a longer base64 text, at each alignment.
		"basic1": base64.StdEncoding.EncodeToString([]byte("u:" + fake)),
		"basic2": base64.StdEncoding.EncodeToString([]byte("us:" + fake + "x")),
		"basic3": base64.StdEncoding.EncodeToString([]byte("use:" + fake + "xy")),
	}
	for name, enc := range forms {
		out := string(r.Mask([]byte("Authorization: " + enc + "\n")))
		if !strings.Contains(out, "[redacted:API_KEY]") {
			t.Errorf("%s not masked: %q", name, out)
		}
		for cut := 1; cut < len(enc); cut += 7 {
			got := masked(t, r, "x "+enc[:cut], enc[cut:]+" y")
			if !strings.Contains(got, "[redacted:API_KEY]") {
				t.Errorf("%s cut at %d not masked: %q", name, cut, got)
			}
		}
	}
}

func TestRedactorLeavesShortValuesAndOtherText(t *testing.T) {
	r := NewRedactor(map[string][]byte{"PIN": []byte("1234"), "API_KEY": []byte(fake)})
	if got := string(r.Mask([]byte("pin 1234, nothing else"))); got != "pin 1234, nothing else" {
		t.Fatalf("%q", got)
	}
	empty := NewRedactor(nil)
	if got := masked(t, empty, "plain ", "text"); got != "plain text" {
		t.Fatalf("%q", got)
	}
}
