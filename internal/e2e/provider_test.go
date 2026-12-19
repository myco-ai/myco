package e2e

import (
	"encoding/json"
	"testing"
)

func TestProviderEnvelopeTargetAndSignature(t *testing.T) {
	sender, _ := NewIdentity()
	target, _ := NewIdentity()
	other, _ := NewIdentity()
	h := Header{From: "@console:owner", To: "agent", Type: ProviderSettingsType, ReplyTo: "request-identifier"}
	body, err := Seal(sender, h, []byte(`{"api_key":"secret-only-at-endpoints"}`), []string{target.Public().Enc})
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyProvider(body, h, sender.Public().Sign, target.Public().Enc); err != nil {
		t.Fatal(err)
	}
	wrong := h
	wrong.To = "other-agent"
	if VerifyProvider(body, wrong, sender.Public().Sign, target.Public().Enc) == nil {
		t.Fatal("rerouted envelope accepted")
	}
	if VerifyProvider(body, h, other.Public().Sign, target.Public().Enc) == nil {
		t.Fatal("wrong signer accepted")
	}
	if VerifyProvider(body, h, sender.Public().Sign, other.Public().Enc) == nil {
		t.Fatal("wrong recipient accepted")
	}
	multi, _ := Seal(sender, h, []byte("secret"), []string{target.Public().Enc, other.Public().Enc})
	if VerifyProvider(multi, h, sender.Public().Sign, target.Public().Enc) == nil {
		t.Fatal("extra recipient accepted")
	}
	raw, _ := b64.DecodeString(body[len(Prefix):])
	var doc map[string]any
	json.Unmarshal(raw, &doc)
	doc["api_key"] = "plaintext-side-channel"
	raw, _ = json.Marshal(doc)
	if VerifyProvider(Prefix+b64.EncodeToString(raw), h, sender.Public().Sign, target.Public().Enc) == nil {
		t.Fatal("unrecognized plaintext envelope fields accepted")
	}
}

// A secret's value sealed by the iOS app (MycoCrypto Envelope.seal, its
// SecretsTests.aVectorForGo) for TestVector's identity: the hub accepts it
// for that agent's receiving key, and the agent's computer opens it.
func TestSealedOnIOS(t *testing.T) {
	reader, err := ParseIdentity("A9B0xMRtqEYZTbLjwjjBEIUSp4S5blHx8PApOWwE_2A.NwenZwz40Et2j2IYVqCTG5IV3QYWn_dSY2-rGgMUW6o")
	if err != nil {
		t.Fatal(err)
	}
	const signKey = "vPsQDPCkokOiPpF317zg7p9YwX02un7Dj1YktZuksLg"
	const sealed = "myco-e2e:v1:eyJrIjpbeyJ3ayI6IjhMV3BqTmNJZmRQLThaM2RJaC02UGhpc3lFcTBZTTRtLXUzRkFfbGlhREZHOE45aWxQNjBGd3FGLURiYWRWcG4iLCJpZCI6IjRjZGU3YWU3MzllNmFlZDgifV0sIm4iOiJ2UUZLTGh5Vl9KcXJxUERmIiwiZXBrIjoiQWZQMWtVbWJnNHA5Q0dKRzBUQ2lKc0RjRXJaR2dRaWMyLXpFMjlvZUJCYyIsImN0IjoiX0ZNZldOQWkxN0tEMDZFdHZEMHNWalVLTWtnM3RhWTVJYm1FT3VFIiwiZnJvbSI6Ijk3ZWI2NTlhZmMyODgxZjUiLCJzaWciOiJScjV2bU44R0g4b25QbUJJRnBVeEhqNjdkQkUxaE5Lbzl4R3l0TmpzWXhZX2JBdUphRG42Y1Rvc2x2ZG5ZVjVtNHV0WkhfckoxSzhfVGhpVXFLbTdDQSJ9"
	h := SecretHeader("mem_owner", "studio-codex-7f3a", "sec_vector", 1)
	if err := VerifyProvider(sealed, h, signKey, reader.Public().Enc); err != nil {
		t.Fatalf("verify: %v", err)
	}
	pt, err := Open(reader, h, sealed, signKey)
	if err != nil || string(pt) != "sealed on iOS" {
		t.Fatalf("open: %v %q", err, pt)
	}
	if _, err := Open(reader, SecretHeader("mem_owner", "studio-codex-7f3a", "sec_vector", 2), sealed, signKey); err != ErrBadSignature {
		t.Fatalf("another version: %v", err)
	}
}
