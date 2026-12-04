package cli

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type forkFeatureHarness struct{}

func (forkFeatureHarness) Name() string { return "example" }
func (forkFeatureHarness) Run(context.Context, harness.Request) (harness.Result, error) {
	return harness.Result{}, nil
}

type nativeForkFeatureHarness struct{ forkFeatureHarness }

func (nativeForkFeatureHarness) CanFork() {}

type checkedForkFeatureHarness struct{ nativeForkFeatureHarness }

func (checkedForkFeatureHarness) CheckFork(context.Context, harness.Request) error { return nil }

func TestForkFeaturesNeedInstalledCapability(t *testing.T) {
	for _, tc := range []struct {
		h    harness.Harness
		want string
	}{
		{forkFeatureHarness{}, "fork_unsupported"},
		{nativeForkFeatureHarness{}, "fork"},
		{checkedForkFeatureHarness{}, "fork_pending"},
	} {
		got := runnerFeatures(tc.h)
		if !slices.Contains(got, tc.want) || !slices.Contains(got, "live_max_access") {
			t.Fatalf("features: %v", got)
		}
	}
}
func TestForkCapabilityRefreshPreservesOtherFeatures(t *testing.T) {
	// No network: report state is checked directly. Production flushes the same
	// immutable feature slice asynchronously after each changed observation.
	rep := &runtimeReporter{base: &api.Runtime{Features: []string{"usage", "fork_pending", "live_max_access"}}, stopped: true}
	before := rep.base.Features
	rep.ForkSupport(true)
	want := []string{"usage", "live_max_access", "fork"}
	if !reflect.DeepEqual(rep.base.Features, want) {
		t.Fatalf("got %v", rep.base.Features)
	}
	if before[1] != "fork_pending" {
		t.Fatal("mutated a slice used by an in-flight report")
	}
	rep.ForkSupport(false)
	want[2] = "fork_unsupported"
	if !reflect.DeepEqual(rep.base.Features, want) {
		t.Fatalf("stale positive capability: %v", rep.base.Features)
	}
	rep.ForkSupport(false)
	if !reflect.DeepEqual(rep.base.Features, want) {
		t.Fatal("repeated observation changed capabilities")
	}
}
