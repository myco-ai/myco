// Package readlater holds the shared rules for saving a link to a page made
// from the read-later app (template "myco/read-later"): how a URL is
// normalized, the record id derived from it, and the record a client writes.
//
// The rules must match the app's own model (templates/src/read-later/model.ts
// in myco-ai/apps): a link saved from the phone, the App and an agent ends up
// as one record. Keep the test vectors in readlater_test.go identical to the
// app's.
package readlater

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Template is the app id of read-later pages.
const Template = "myco/read-later"

// Collection is the collection that holds one record per saved link.
const Collection = "articles"

// Sources the app renders for a record's "source" field.
const (
	SourceApp     = "app"
	SourceAgent   = "agent"
	SourceShare   = "share"
	SourceBrowser = "browser"
	SourceDesktop = "desktop"
	SourceChat    = "chat"
	SourceCLI     = "cli"
	SourceImport  = "import"
)

// ErrNotURL is returned for text that is not an http(s) link with a real host.
var ErrNotURL = errors.New("not an http(s) link")

// Links that are not web pages, refused before a missing "https://" would be
// put in front of them.
var pseudoScheme = regexp.MustCompile(`(?i)^(mailto|javascript|data|tel|sms|file|about|blob|ftp|chrome|edge|vbscript):`)

var trackingParam = regexp.MustCompile(`(?i)^(utm_.*|fbclid|gclid|dclid|msclkid|igshid|mc_cid|mc_eid|spm|_hsenc|_hsmktg|ref_src)$`)

// Normalize returns the canonical form of a link used for dedup:
// host (lowercase, no "www.", port only when not 80/443) + path (no trailing
// slash, "/" omitted) + sorted query without tracking parameters. The scheme
// and fragment are dropped. Text without a scheme is read as https.
func Normalize(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ErrNotURL
	}
	if pseudoScheme.MatchString(s) {
		return "", ErrNotURL
	}
	if !hasScheme(s) {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", ErrNotURL
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", ErrNotURL
	}
	if u.User != nil {
		return "", ErrNotURL // a user or password in the link
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || (host != "localhost" && !strings.Contains(host, ".")) {
		return "", ErrNotURL
	}
	if strings.HasPrefix(host, "www.") {
		host = strings.TrimPrefix(host, "www.")
	}
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		host += ":" + port
	}
	path := u.EscapedPath()
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}
	if path == "/" {
		path = ""
	}
	out := host + path
	if q := normalizeQuery(u.RawQuery); q != "" {
		out += "?" + q
	}
	return out, nil
}

func hasScheme(s string) bool {
	i := strings.Index(s, "://")
	if i <= 0 {
		return false
	}
	for _, c := range s[:i] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

type param struct{ k, v string }

// normalizeQuery parses like URLSearchParams ('+' is a space), drops
// tracking parameters, sorts by key (stable) and re-encodes each key and
// value like encodeURIComponent.
func normalizeQuery(raw string) string {
	if raw == "" {
		return ""
	}
	var ps []param
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		k, v = decodeForm(k), decodeForm(v)
		if trackingParam.MatchString(k) {
			continue
		}
		ps = append(ps, param{k, v})
	}
	sort.SliceStable(ps, func(i, j int) bool { return utf16Less(ps[i].k, ps[j].k) })
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = encodeURIComponent(p.k) + "=" + encodeURIComponent(p.v)
	}
	return strings.Join(parts, "&")
}

func decodeForm(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	if d, err := url.PathUnescape(s); err == nil {
		return d
	}
	return s
}

// utf16Less orders strings by UTF-16 code units, as JavaScript compares them.
func utf16Less(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < len(ra) && i < len(rb); i++ {
		if ra[i] == rb[i] {
			continue
		}
		return utf16Unit(ra[i]) < utf16Unit(rb[i])
	}
	return len(ra) < len(rb)
}

func utf16Unit(r rune) rune {
	if r >= 0x10000 {
		return 0xD800 + ((r - 0x10000) >> 10)
	}
	return r
}

func encodeURIComponent(s string) string {
	const keep = "-_.!~*'()"
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
	}
	return b.String()
}

// ArticleID is the record id of a link: "rl-" + the first 10 hex characters
// of the SHA-1 of its normalized form.
func ArticleID(raw string) (string, error) {
	n, err := Normalize(raw)
	if err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(n))
	return "rl-" + hex.EncodeToString(sum[:])[:10], nil
}

var urlInText = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"'“”‘’（）【】]+`)

// FindURL returns the first http(s) link in shared text ("Look at this
// https://example.com/a, great"), trimmed of trailing punctuation.
func FindURL(text string) (string, bool) {
	m := urlInText.FindString(text)
	if m == "" {
		t := strings.TrimSpace(text)
		if !strings.ContainsAny(t, " \t\n") {
			if _, err := Normalize(t); err == nil && strings.Contains(t, ".") {
				return t, true
			}
		}
		return "", false
	}
	m = strings.TrimRight(m, ".,;:!?。，；：！？)]}》」")
	return m, true
}

// Save is what a client knows when it saves a link.
type Save struct {
	URL     string
	Title   string   // optional: the title the share sheet or browser had
	Note    string   // optional: other text shared with the link
	Tags    []string // optional
	Source  string   // one of the Source* constants
	AddedBy string   // the person (or agent) saving it
	Now     time.Time
}

// NewRecord is the record written when the link is not on the page yet.
func NewRecord(s Save) map[string]any {
	rec := map[string]any{
		"url":      strings.TrimSpace(s.URL),
		"status":   "inbox",
		"process":  "queued",
		"source":   s.Source,
		"added_at": s.Now.UTC().Format(time.RFC3339),
	}
	if s.AddedBy != "" {
		rec["added_by"] = s.AddedBy
	}
	if t := strings.TrimSpace(s.Title); t != "" {
		rec["title"] = t
	}
	if n := strings.TrimSpace(s.Note); n != "" {
		rec["note"] = n
	}
	if len(s.Tags) > 0 {
		rec["tags"] = s.Tags
	}
	return rec
}

// Resave returns the record to write when the link is already saved, or
// nil when nothing needs to change: an archived link goes back to the inbox,
// anything else is already waiting and is left alone.
func Resave(existing map[string]any) map[string]any {
	if existing["status"] != "archive" {
		return nil
	}
	out := make(map[string]any, len(existing))
	for k, v := range existing {
		out[k] = v
	}
	out["status"] = "inbox"
	return out
}

// PrivateHost reports whether a link points at this computer or a private
// network rather than the public web: localhost, .local/.internal names,
// loopback, private, link-local (cloud metadata) and shared addresses, and
// numeric hosts written in the shorthand forms resolvers accept ("127.1",
// "0x7f.1"). Text that is not a web link counts as private. Such a link is
// still saved, but it is not handed to an agent on someone else's behalf:
// the agent would fetch it from its own computer (SSRF). Names are not
// resolved, so a public name pointing at a private address is not caught.
func PrivateHost(raw string) bool {
	s := strings.TrimSpace(raw)
	if _, err := Normalize(s); err != nil {
		return true
	}
	if !hasScheme(s) {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" {
		return true
	}
	for _, suffix := range []string{".localhost", ".local", ".internal", ".lan", ".home.arpa", ".intranet", ".corp"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		return !publicIP(ip)
	}
	// A numeric last label is never a real top-level domain: an address in
	// a shorthand form (127.1, 0x7f.0.0.1, 017700000001.1) that resolvers
	// still reach.
	labels := strings.Split(host, ".")
	last := labels[len(labels)-1]
	return numericLabel(last)
}

var sharedAddresses = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func publicIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		if v4[0] == 0 || sharedAddresses.Contains(v4) {
			return false
		}
	}
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified())
}

func numericLabel(s string) bool {
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "0x") {
		return true
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
