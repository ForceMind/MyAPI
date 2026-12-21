package common

import (
	"math"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/cpu"
	"github.com/shirou/gopsutil/process"
)

const cpuOverloadHistoryLimit = 16

type cpuOverloadDetails struct {
	executionPercent  *float64
	ProcessCPUPercent *float64 `json:"process_cpu_percent"`
	IOWaitPercent     *float64 `json:"io_wait_percent"`
	ThrottledPeriods  *uint64  `json:"throttled_periods"`
	ThrottledUsec     *uint64  `json:"throttled_usec"`
}

type CPUOverloadEvent struct {
	SampleID      uint64  `json:"sample_id"`
	SampledAt     int64   `json:"sampled_at"`
	FirstRejected int64   `json:"first_rejected_at"`
	LastRejected  int64   `json:"last_rejected_at"`
	Rejected      uint64  `json:"rejected"`
	CPUPercent    float64 `json:"cpu_percent"`
	Threshold     int     `json:"threshold"`
	cpuOverloadDetails
}

type cpuOverloadEntry struct {
	event  CPUOverloadEvent
	logged bool
}

type cpuOverloadHistory struct {
	mu      sync.Mutex
	entries []cpuOverloadEntry
}

var recentCPUOverloads cpuOverloadHistory

// RecordCPUOverload runs only for the existing CPU rejection. It performs no I/O.
func RecordCPUOverload(status SystemStatus, threshold int) {
	recentCPUOverloads.record(status, threshold, time.Now().UnixMilli())
}

func (h *cpuOverloadHistory) record(status SystemStatus, threshold int, now int64) {
	if status.SampleID == 0 || status.SampledAt.IsZero() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.entries {
		event := &h.entries[i].event
		if event.SampleID == status.SampleID {
			event.Rejected++
			if now < event.FirstRejected {
				event.FirstRejected, event.Threshold = now, threshold
			}
			event.LastRejected = max(event.LastRejected, now)
			return
		}
	}
	if len(h.entries) == cpuOverloadHistoryLimit {
		// A delayed rejection from an already evicted sample must not evict a
		// newer record or produce a second log for that sample.
		if status.SampleID < h.entries[0].event.SampleID {
			return
		}
		copy(h.entries, h.entries[1:])
		h.entries = h.entries[:len(h.entries)-1]
	}
	entry := cpuOverloadEntry{event: CPUOverloadEvent{
		SampleID: status.SampleID, SampledAt: status.SampledAt.UnixMilli(),
		FirstRejected: now, LastRejected: now, Rejected: 1,
		CPUPercent: status.AdmissionCPUPercent(), Threshold: threshold,
		cpuOverloadDetails: status.cpuOverload,
	}}
	// Keep sample order even if a request holding an older snapshot finishes late.
	i := len(h.entries)
	h.entries = append(h.entries, entry)
	for i > 0 && h.entries[i-1].event.SampleID > status.SampleID {
		h.entries[i] = h.entries[i-1]
		i--
	}
	h.entries[i] = entry
}

func RecentCPUOverloads() []CPUOverloadEvent {
	recentCPUOverloads.mu.Lock()
	defer recentCPUOverloads.mu.Unlock()
	entries := recentCPUOverloads.entries
	result := make([]CPUOverloadEvent, len(entries))
	for i, entry := range entries {
		result[len(entries)-1-i] = entry.event
	}
	return result
}

func flushCPUOverloadLogs() {
	for _, event := range recentCPUOverloads.unlogged() {
		if data, err := Marshal(event); err == nil {
			SysLog("cpu_overload_sample " + string(data))
		}
	}
}

func (h *cpuOverloadHistory) unlogged() []CPUOverloadEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	var result []CPUOverloadEvent
	for i := range h.entries {
		entry := &h.entries[i]
		if !entry.logged {
			entry.logged = true
			result = append(result, entry.event)
		}
	}
	return result
}

type cpuOverloadCounters struct {
	system          *cpu.TimesStat
	process         *cpu.TimesStat
	cgroup          *cpuThrottleCounters
	ioWaitAvailable bool
}

func readCPUOverloadCounters() cpuOverloadCounters {
	result := cpuOverloadCounters{cgroup: readCPUThrottleCounters(), ioWaitAvailable: runtime.GOOS == "linux"}
	if rows, err := cpu.Times(false); err == nil && len(rows) == 1 {
		result.system = &rows[0]
	}
	entry := process.Process{Pid: int32(os.Getpid())}
	if times, err := entry.Times(); err == nil {
		result.process = times
	}
	return result
}

// AdmissionCPUPercent leaves the raw system monitor reading intact. The
// independent cpu.Percent sample may span a different interval, so never
// subtract an I/O percentage from that reading.
func (s SystemStatus) AdmissionCPUPercent() float64 {
	if p := s.cpuOverload.executionPercent; p != nil {
		return *p
	}
	return s.CPUUsage
}

// Linux user and nice already include guest time. Steal remains occupied
// capacity. A reset in any counter invalidates the whole interval.
func linuxExecutionPercent(prev, cur *cpu.TimesStat) *float64 {
	busy := 0.0
	for _, delta := range [...]float64{
		cur.User - prev.User, cur.Nice - prev.Nice, cur.System - prev.System,
		cur.Irq - prev.Irq, cur.Softirq - prev.Softirq, cur.Steal - prev.Steal,
	} {
		if delta < 0 {
			return nil
		}
		busy += delta
	}
	idle, wait := cur.Idle-prev.Idle, cur.Iowait-prev.Iowait
	if idle < 0 || wait <= 0 {
		return nil
	}
	return cpuCounterShare(busy, busy+idle+wait)
}

func (current cpuOverloadCounters) since(previous cpuOverloadCounters) cpuOverloadDetails {
	var details cpuOverloadDetails
	if current.system != nil && previous.system != nil {
		total := current.system.Total() - previous.system.Total()
		if current.ioWaitAvailable && previous.ioWaitAvailable {
			details.IOWaitPercent = cpuCounterShare(current.system.Iowait-previous.system.Iowait, total)
			details.executionPercent = linuxExecutionPercent(previous.system, current.system)
		}
		if current.process != nil && previous.process != nil {
			user := current.process.User - previous.process.User
			system := current.process.System - previous.process.System
			if user >= 0 && system >= 0 {
				details.ProcessCPUPercent = cpuCounterShare(user+system, total)
			}
		}
	}
	if a, b := current.cgroup, previous.cgroup; a != nil && b != nil && a.file == b.file && a.periods >= b.periods && a.usec >= b.usec {
		periods, usec := a.periods-b.periods, a.usec-b.usec
		details.ThrottledPeriods, details.ThrottledUsec = &periods, &usec
	}
	return details
}

func cpuCounterShare(delta, total float64) *float64 {
	if total <= 0 || delta < 0 || delta > total || math.IsNaN(delta) || math.IsNaN(total) || math.IsInf(total, 0) {
		return nil
	}
	percent := 100 * (delta / total)
	return &percent
}

type cpuThrottleCounters struct {
	file    string
	periods uint64
	usec    uint64
}

func readCPUThrottleCounters() *cpuThrottleCounters {
	if runtime.GOOS != "linux" {
		return nil
	}
	cgroups, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil
	}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	file := cpuCgroupStatPath(string(cgroups), string(mounts))
	if file == "" {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	return parseCPUThrottleCounters(file, string(data))
}

// Resolve the current v2 cgroup under the conventional Linux mount. Reject
// relative, escaped or out-of-mount paths instead of reading another group.
func cpuCgroupStatPath(cgroups, mounts string) string {
	var group string
	for _, line := range strings.Split(cgroups, "\n") {
		if value, ok := strings.CutPrefix(line, "0::"); ok {
			group = value
			break
		}
	}
	if !path.IsAbs(group) || path.Clean(group) != group || strings.Contains(group, "\\") {
		return ""
	}
	for _, line := range strings.Split(mounts, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields := strings.Fields(left)
		if !ok || !strings.HasPrefix(right, "cgroup2 ") || len(fields) < 5 || fields[4] != "/sys/fs/cgroup" {
			continue
		}
		root := fields[3]
		if !path.IsAbs(root) || path.Clean(root) != root || strings.Contains(root, "\\") {
			continue
		}
		if root == group {
			return path.Join(fields[4], "cpu.stat")
		}
		if relative, found := strings.CutPrefix(group, strings.TrimSuffix(root, "/")+"/"); found {
			return path.Join(fields[4], relative, "cpu.stat")
		}
	}
	return ""
}

func parseCPUThrottleCounters(file, raw string) *cpuThrottleCounters {
	result := cpuThrottleCounters{file: file}
	var hasPeriods, hasUsec bool
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		switch fields[0] {
		case "nr_throttled":
			value, err := strconv.ParseUint(fields[1], 10, 64)
			result.periods, hasPeriods = value, err == nil
		case "throttled_usec":
			value, err := strconv.ParseUint(fields[1], 10, 64)
			result.usec, hasUsec = value, err == nil
		}
	}
	if !hasPeriods || !hasUsec {
		return nil
	}
	return &result
}
