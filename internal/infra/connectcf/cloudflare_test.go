package connectcf_test

import (
	"context"
	"github.com/myco-ai/myco/internal/testutil"
	"testing"
)

func TestConnectCloudflareCapacityPagesAndAccountQuota(t *testing.T) {
	for _, omit := range []bool{false, true} {
		t.Run(map[bool]string{true: "without total", false: "with total"}[omit], func(t *testing.T) {
			f := testutil.NewConnectCloudflare(t)
			f.BaseTunnels = 435
			f.OmitCount = omit
			f.NullZoneQuota = true
			got, err := f.Provider(t).Capacity(context.Background())
			if err != nil || got.Tunnels != 435 || got.DNSQuota != 200 {
				t.Fatal(got, err)
			}
		})
	}
}
