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
