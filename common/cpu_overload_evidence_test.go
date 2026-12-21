package common

import (
	"sync"
	"testing"
	"time"

	"github.com/shirou/gopsutil/cpu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCPUOverloadSamplesCoalesceAndKeepNewest(t *testing.T) {
	var history cpuOverloadHistory
	status := SystemStatus{CPUUsage: 94.4, SampleID: 1, SampledAt: time.UnixMilli(5000)}
	history.record(status, 90, 5100)
	var callers sync.WaitGroup
	for i := int64(0); i < 4; i++ {
		callers.Add(1)
		go func(now int64) {
			defer callers.Done()
			history.record(status, 90, now)
		}(5200 + i)
	}
	callers.Wait()
	logs := history.unlogged()
	require.Len(t, logs, 1)
	event := logs[0]
	assert.Equal(t, uint64(5), event.Rejected)
	assert.Equal(t, int64(5000), event.SampledAt)
	assert.Equal(t, int64(5100), event.FirstRejected)
	assert.Equal(t, int64(5203), event.LastRejected)
	assert.Equal(t, 94.4, event.CPUPercent)
	assert.Equal(t, 90, event.Threshold)
	assert.Empty(t, history.unlogged())

	for id := uint64(2); id <= uint64(cpuOverloadHistoryLimit+1); id++ {
		sample := status
		sample.SampleID = id
		history.record(sample, 90, 5300)
	}
	history.record(status, 90, 5400)
	logs = history.unlogged()
	require.Len(t, logs, cpuOverloadHistoryLimit)
	assert.Equal(t, uint64(2), logs[0].SampleID)
	assert.Equal(t, uint64(cpuOverloadHistoryLimit+1), logs[len(logs)-1].SampleID)
}

func TestAdmissionCPULinuxIOWait(t *testing.T) {
	prev := cpuOverloadCounters{system: &cpu.TimesStat{User: 100, Idle: 100, Iowait: 100}, ioWaitAvailable: true}
	for _, tc := range []struct {
		name string
		now  cpu.TimesStat
		want float64
	}{
		{"observed_mix", cpu.TimesStat{User: 7769, Idle: 120, Iowait: 2411}, 76.69},
		{"execution_still_high", cpu.TimesStat{User: 194, Idle: 101, Iowait: 105}, 94},
		{"all_wait", cpu.TimesStat{User: 100, Idle: 100, Iowait: 200}, 0},
		{"guest_already_in_user", cpu.TimesStat{User: 175, Guest: 25, Idle: 105, Iowait: 120}, 75},
		{"wait_reset", cpu.TimesStat{User: 180, Idle: 110, Iowait: 99}, 99.8},
		{"user_reset", cpu.TimesStat{User: 99, System: 60, Idle: 110, Iowait: 130}, 99.8},
		{"idle_reset", cpu.TimesStat{User: 180, Idle: 99, Iowait: 120}, 99.8},
		{"empty_interval", *prev.system, 99.8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cur := cpuOverloadCounters{system: &tc.now, ioWaitAvailable: true}
			s := SystemStatus{CPUUsage: 99.8, cpuOverload: cur.since(prev)}
			assert.InDelta(t, tc.want, s.AdmissionCPUPercent(), 0.000001)
			assert.Equal(t, 99.8, s.CPUUsage)
			s.cpuOverload = cur.since(cpuOverloadCounters{})
			assert.Equal(t, 99.8, s.AdmissionCPUPercent())
			cur.ioWaitAvailable = false
			s.cpuOverload = cur.since(prev)
			assert.Equal(t, 99.8, s.AdmissionCPUPercent())
		})
	}
}

func TestCPUOverloadDetailsDistinguishZeroAndUnavailable(t *testing.T) {
	old := cpuOverloadCounters{
		system:          &cpu.TimesStat{User: 5, Idle: 15, Iowait: 2},
		process:         &cpu.TimesStat{User: 2, System: 1},
		cgroup:          parseCPUThrottleCounters("/cpu.stat", "nr_throttled 0\nthrottled_usec 0\n"),
		ioWaitAvailable: true,
	}
	updated := cpuOverloadCounters{
		system:          &cpu.TimesStat{User: 15, Idle: 25, Iowait: 2},
		process:         &cpu.TimesStat{User: 3, System: 2},
		cgroup:          parseCPUThrottleCounters("/cpu.stat", "nr_throttled 0\nthrottled_usec 0\n"),
		ioWaitAvailable: true,
	}
	known := updated.since(old)
	require.NotNil(t, known.ProcessCPUPercent)
	require.NotNil(t, known.IOWaitPercent)
	require.NotNil(t, known.ThrottledPeriods)
	require.NotNil(t, known.ThrottledUsec)
	assert.Equal(t, float64(10), *known.ProcessCPUPercent)
	assert.Zero(t, *known.IOWaitPercent)
	assert.Zero(t, *known.ThrottledPeriods)
	assert.Zero(t, *known.ThrottledUsec)

	missing := updated.since(cpuOverloadCounters{})
	assert.Nil(t, missing.ProcessCPUPercent)
	assert.Nil(t, missing.IOWaitPercent)
	assert.Nil(t, missing.ThrottledPeriods)
	assert.Nil(t, missing.ThrottledUsec)
	updated.cgroup = parseCPUThrottleCounters("/another/cpu.stat", "nr_throttled 4\nthrottled_usec 500\n")
	assert.Nil(t, updated.since(old).ThrottledUsec)
	assert.Nil(t, parseCPUThrottleCounters("/cpu.stat", "nr_throttled 0\n"))
}

func TestCPUOverloadCgroupV2NamespacePaths(t *testing.T) {
	const private = "55 50 0:55 / /sys/fs/cgroup rw - cgroup2 cgroup rw"
	const subtree = "55 50 0:55 /my-group /sys/fs/cgroup rw - cgroup2 cgroup rw"
	assert.Equal(t, "/sys/fs/cgroup/cpu.stat", cpuCgroupStatPath("0::/\n", private))
	assert.Equal(t, "/sys/fs/cgroup/worker/cpu.stat", cpuCgroupStatPath("0::/my-group/worker\n", subtree))
	assert.Empty(t, cpuCgroupStatPath("0::/my-group-other/worker\n", subtree))
	assert.Empty(t, cpuCgroupStatPath("0::/../other\n", private))
	assert.Empty(t, cpuCgroupStatPath("2:cpu:/system.slice\n", private))
}
