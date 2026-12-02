package mcp

import (
	"bytes"
	"errors"
	"github.com/zalando/go-keyring"
	"strings"
	"testing"
)

func TestMCPNativeSecretChunksAtomicAndNoArgvValues(t *testing.T) {
	entries := map[string]string{}
	fail := false
	native := nativeSecretStore{
		get: func(_, k string) (string, error) {
			v, ok := entries[k]
			if !ok {
				return "", keyring.ErrNotFound
			}
			return v, nil
		},
		set: func(_, k, v string) error {
			if fail && strings.Count(k, ":") < 2 {
				return errors.New("private-native-error")
			}
			if len(v) > 2048 {
				t.Fatal("native command too large")
			}
			if strings.Contains(k, "private-value") {
				t.Fatal("secret in key name")
			}
			entries[k] = v
			return nil
		},
		del: func(_, k string) error { delete(entries, k); return nil },
	}
	original := bytes.Repeat([]byte("private-value"), 1200)
	if e := native.write("hub:tracker", original); e != nil {
		t.Fatal(e)
	}
	got, e := native.read("hub:tracker")
	if e != nil || !bytes.Equal(got, original) {
		t.Fatal("long native credential not preserved")
	}
	count := len(entries)
	fail = true
	if e = native.write("hub:tracker", []byte("replacement")); e != ErrStore {
		t.Fatal("native error not sanitized")
	}
	got, e = native.read("hub:tracker")
	if e != nil || !bytes.Equal(got, original) || len(entries) != count {
		t.Fatal("failed native update damaged old credential")
	}
	fail = false
	if native.remove("hub:tracker") != nil || len(entries) != 0 {
		t.Fatal("native logout retained chunks")
	}
}
