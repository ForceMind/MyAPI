//go:build linux

package middleware

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/shirou/gopsutil/cpu"
	"github.com/stretchr/testify/require"
)

func TestLinuxCPUOverloadAccountingEvidence(t *testing.T) {
	const initialStat = "cpu 1000 0 1000 1000 1000 0 0 0 0 0\n"
	config := common.PerformanceMonitorConfig{Enabled: true, CPUThreshold: 90}

	for _, sample := range []struct {
		name        string
		running     int
		ioWait      int
		wantReading float64
		wantReject  bool
	}{
		{name: "cpu_busy", running: 94, wantReading: 94, wantReject: true},
		{name: "io_wait_in_cpu_reading", running: 59, ioWait: 35, wantReading: 94, wantReject: true},
		{name: "same_cpu_work_without_io_wait", running: 59, wantReading: 59},
	} {
		t.Run(sample.name, func(t *testing.T) {
			proc := t.TempDir()
			stat := filepath.Join(proc, "stat")
			// Percent(0, false) stores the last sample for this process.
			// Restore its host baseline after t.Setenv has restored HOST_PROC.
			t.Cleanup(func() { _, _ = cpu.Percent(0, false) })
			t.Setenv("HOST_PROC", proc)
			require.NoError(t, os.WriteFile(stat, []byte(initialStat), 0o600))
			_, err := cpu.Percent(0, false)
			require.NoError(t, err)

			// Each pair adds 100 ticks across execution, idle, and I/O wait.
			idle := 100 - sample.running - sample.ioWait
			nextStat := fmt.Sprintf("cpu %d 0 1000 %d %d 0 0 0 0 0\n",
				1000+sample.running, 1000+idle, 1000+sample.ioWait)
			require.NoError(t, os.WriteFile(stat, []byte(nextStat), 0o600))
			reading, err := cpu.Percent(0, false)
			require.NoError(t, err)
			require.Len(t, reading, 1)
			require.InDelta(t, sample.wantReading, reading[0], 0.000001)

			rejection := checkPerformanceStatus(config, common.SystemStatus{CPUUsage: reading[0]})
			if sample.wantReject {
				require.NotNil(t, rejection)
				require.Equal(t, http.StatusServiceUnavailable, rejection.StatusCode)
				require.Equal(t, "system_cpu_overloaded", string(rejection.GetErrorCode()))
				t.Logf("execution=%d%% io_wait=%d%% guard_reading=%.1f%% status=%d",
					sample.running, sample.ioWait, reading[0], rejection.StatusCode)
				return
			}
			require.Nil(t, rejection)
			t.Logf("execution=%d%% io_wait=%d%% guard_reading=%.1f%% decision=allow",
				sample.running, sample.ioWait, reading[0])
		})
	}
}
