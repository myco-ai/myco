package mcp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"

	"github.com/zalando/go-keyring"
)

// Chunked native entries avoid security(1)'s 4096-byte interactive command limit.
// The small manifest is committed last, so failed writes retain the old value.
// Values go through Keychain's stdin or Credential Manager, never argv.
type nativeSecretStore struct {
	get func(string, string) (string, error)
	set func(string, string, string) error
	del func(string, string) error
	// service is the Keychain / Credential Manager service ("myco MCP"
	// when empty).
	service string
}

func (s nativeSecretStore) svc() string {
	if s.service == "" {
		return nativeService
	}
	return s.service
}

var nativeSecrets = nativeSecretStore{get: keyring.Get, set: keyring.Set, del: keyring.Delete}

const nativeService = "myco MCP"
const chunkFormat = "myco-mcp-chunks-v1"
const nativeChunkSize = 1024

type chunkRef struct {
	Format     string `json:"format"`
	Generation string `json:"generation"`
	Chunks     int    `json:"chunks"`
}

var chunkGeneration = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func parseRef(raw string) (chunkRef, bool) {
	var r chunkRef
	e := json.Unmarshal([]byte(raw), &r)
	return r, e == nil && r.Format == chunkFormat && chunkGeneration.MatchString(r.Generation) && r.Chunks > 0 && r.Chunks <= 96
}
func chunkKey(key string, r chunkRef, i int) string {
	return key + ":" + r.Generation + ":" + strconv.Itoa(i)
}
func (s nativeSecretStore) read(key string) ([]byte, error) {
	raw, e := s.get(s.svc(), key)
	if errors.Is(e, keyring.ErrNotFound) {
		return nil, ErrMissing
	}
	if e != nil {
		return nil, ErrStore
	}
	r, ok := parseRef(raw)
	if !ok {
		if len(raw) > 65536 {
			return nil, ErrStore
		}
		return []byte(raw), nil
	}
	encoded := ""
	for i := 0; i < r.Chunks; i++ {
		part, e := s.get(s.svc(), chunkKey(key, r, i))
		if e != nil || len(part) > nativeChunkSize {
			return nil, ErrStore
		}
		encoded += part
	}
	b, e := base64.StdEncoding.DecodeString(encoded)
	if e != nil || len(b) > 65536 {
		return nil, ErrStore
	}
	return b, nil
}
func (s nativeSecretStore) write(key string, b []byte) error {
	if len(b) > 65536 {
		return ErrStore
	}
	old, _ := s.get(s.svc(), key)
	previous, had := parseRef(old)
	encoded := base64.StdEncoding.EncodeToString(b)
	ref := chunkRef{Format: chunkFormat, Generation: nonce(), Chunks: (len(encoded) + nativeChunkSize - 1) / nativeChunkSize}
	if ref.Chunks == 0 {
		ref.Chunks = 1
	}
	written := 0
	committed := false
	defer func() {
		if !committed {
			for i := 0; i < written; i++ {
				_ = s.del(s.svc(), chunkKey(key, ref, i))
			}
		}
	}()
	for i := 0; i < ref.Chunks; i++ {
		end := min(len(encoded), (i+1)*nativeChunkSize)
		if s.set(s.svc(), chunkKey(key, ref, i), encoded[i*nativeChunkSize:end]) != nil {
			return ErrStore
		}
		written++
	}
	manifest, _ := json.Marshal(ref)
	if s.set(s.svc(), key, string(manifest)) != nil {
		return ErrStore
	}
	committed = true
	if had {
		for i := 0; i < previous.Chunks; i++ {
			_ = s.del(s.svc(), chunkKey(key, previous, i))
		}
	}
	return nil
}
func (s nativeSecretStore) remove(key string) error {
	raw, _ := s.get(s.svc(), key)
	ref, ok := parseRef(raw)
	e := s.del(s.svc(), key)
	if e != nil && !errors.Is(e, keyring.ErrNotFound) {
		return ErrStore
	}
	if ok {
		for i := 0; i < ref.Chunks; i++ {
			_ = s.del(s.svc(), chunkKey(key, ref, i))
		}
	}
	return nil
}

// NativeStore is the chunked Keychain / Credential Manager store (macOS and
// Windows) under its own service name, for other private values than MCP
// credentials (agents' secrets). Values go through stdin or the Windows
// API, never argv. Read returns ErrMissing when there is none.
type NativeStore struct{ s nativeSecretStore }

// NewNativeStore returns the native store under service.
func NewNativeStore(service string) NativeStore {
	return NativeStore{nativeSecretStore{get: keyring.Get, set: keyring.Set, del: keyring.Delete, service: service}}
}

func (n NativeStore) Read(key string) ([]byte, error)  { return n.s.read(key) }
func (n NativeStore) Write(key string, b []byte) error { return n.s.write(key, b) }
func (n NativeStore) Remove(key string) error          { return n.s.remove(key) }
