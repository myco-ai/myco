package harness

import (
	"context"
	"fmt"
)

// NativeApprovalPolicy is opt-in. Empty preserves the CLI's existing policy.
type NativeApprovalPolicy string

const (
	NativeApprovalDeny NativeApprovalPolicy = "deny"
	NativeApprovalAsk  NativeApprovalPolicy = "ask"
)

func ParseNativeApprovalPolicy(s string) (NativeApprovalPolicy, error) {
	switch NativeApprovalPolicy(s) {
	case "", NativeApprovalDeny, NativeApprovalAsk:
		return NativeApprovalPolicy(s), nil
	}
	return "", fmt.Errorf("native approval policy must be deny or ask (or empty for the existing behavior)")
}

// NativeApproval describes one protocol request, never a reusable grant. Display
// fields must not contain whole file contents or provider credentials.
type NativeApproval struct {
	ID             string
	Tool           string
	Operation      string
	Delta          string
	RequiredAccess Access
	// RejectReason is an adapter's failed post-approval validation. It can only
	// deny the request, never create a wider permission or another approval.
	RejectReason string
}
type NativeApprovalHandler func(context.Context, NativeApproval) bool

// OwnerSentTask requires the Hub's current owner identity and a personally
// authored task. A peer's FromOwner provenance never grants authorization.
func OwnerSentTask(ownerID, owner, taskType, from string) bool {
	return ownerID != "" && owner != "" && taskType == "task" && from == "@console:"+owner
}
