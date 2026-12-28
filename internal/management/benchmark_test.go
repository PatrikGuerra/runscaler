package management

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/ysya/runscaler/internal/health"
)

func BenchmarkVisibleStatus(b *testing.B) {
	for _, count := range []int{1, 5} {
		b.Run(fmt.Sprintf("%d-groups", count), func(b *testing.B) {
			var sample health.HealthResponse
			api := ReadAPI{Snapshot: func() health.HealthResponse { return sample }}
			for i := range count {
				name := fmt.Sprintf("group-%d", i)
				api.Config.ScaleSets = append(api.Config.ScaleSets, ScaleSet{Name: name, MinRunners: "auto", MaxRunners: 2})
				sample.ScaleSets = append(sample.ScaleSets, health.ScaleSetStatus{Name: name, Ready: true, Busy: 1})
			}
			grants := Grants{Actions: []string{"status:read", "config:read"}, Groups: []string{"*"}, Fields: []string{"min_runners", "max_runners"}}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := json.Marshal(api.visibleStatus(grants)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
