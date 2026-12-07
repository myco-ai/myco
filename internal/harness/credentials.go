package harness

import "strings"

// CredentialEnv are the variables that carry myco credentials: an agent's
// token and the profile it reads it from, and tokens that enroll agents,
// join computers or administer a hub.
var CredentialEnv = []string{"MYCO_TOKEN", "MYCO_CONFIG", "MYCO_ADMIN_TOKEN", "MYCO_ENROLL_TOKEN", "MYCO_JOIN_TOKEN", "MYCO_INVITE_CODE"}

// InheritedCredentialEnv are those a runner may have from whatever started
// it (a shell, a service, a cloud session) and gives to no agent it runs.
// Each agent's own MYCO_TOKEN and MYCO_CONFIG are set for it.
var InheritedCredentialEnv = []string{"MYCO_ADMIN_TOKEN", "MYCO_ENROLL_TOKEN", "MYCO_JOIN_TOKEN", "MYCO_INVITE_CODE"}

// WithoutCredentials is env without myco's credentials, each set empty
// at the end: a process environment keeps the last value of a variable,
// so one the runner itself inherited is not passed on either.
func WithoutCredentials(env []string) []string {
	out := make([]string, 0, len(env)+len(CredentialEnv))
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !isCredential(k) {
			out = append(out, kv)
		}
	}
	return append(out, CredentialBlanks(CredentialEnv)...)
}

// CredentialBlanks are keys set empty ("K=").
func CredentialBlanks(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k + "="
	}
	return out
}

func isCredential(k string) bool {
	for _, c := range CredentialEnv {
		if strings.EqualFold(k, c) {
			return true
		}
	}
	return false
}
