package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/ForceMind/MyAPI/common"
	"github.com/shirou/gopsutil/cpu"
	"github.com/shirou/gopsutil/disk"
	"github.com/shirou/gopsutil/load"
	"github.com/shirou/gopsutil/mem"
	"github.com/shirou/gopsutil/process"
)

type LiveMonitorCounters struct {
	Read  uint64 `json:"read"`
	Write uint64 `json:"write"`
}

type LiveMonitorProcess struct {
	PID       int32    `json:"pid"`
	Name      string   `json:"name"`
	StartedAt int64    `json:"started_at"`
	CPUTime   *float64 `json:"cpu_time"`
	RSS       *uint64  `json:"rss"`
}

type LiveMonitorHost struct {
	CPUTotal           *float64             `json:"cpu_total"`
	CPUBusy            *float64             `json:"cpu_busy"`
	MemoryUsed         *uint64              `json:"memory_used"`
	MemorySize         *uint64              `json:"memory_size"`
	DiskFree           *uint64              `json:"disk_free"`
	Load               *float64             `json:"load"`
	Disk               *LiveMonitorCounters `json:"disk"`
	Network            *LiveMonitorCounters `json:"network"`
	Processes          []LiveMonitorProcess `json:"processes"`
	ProcessesTruncated bool `json:"processes_truncated"`
}

type LiveMonitorSnapshot struct {
	Scope        string                    `json:"scope"`
	SampledAt    int64                     `json:"sampled_at"`
	Host         *LiveMonitorHost          `json:"host"`
	Process      LiveMonitorProcess        `json:"process"`
	CPUTotal     *float64                  `json:"cpu_total"`
	Inbound      *int64                    `json:"inbound"`
	Upstream     *int64                    `json:"upstream"`
	CPUOverloads []common.CPUOverloadEvent `json:"cpu_overloads"`
}

var liveMonitorInbound atomic.Int64

// TrackLiveMonitorHTTPConnection counts connections managed by net/http,
// including keep-alives. Hijacked connections leave that server's ownership.
func TrackLiveMonitorHTTPConnection(_ net.Conn, state http.ConnState) {
	switch state {
	case http.StateNew:
		liveMonitorInbound.Add(1)
	case http.StateClosed, http.StateHijacked:
		liveMonitorInbound.Add(-1)
	}
}

func ReadLiveMonitor(ctx context.Context, actorID int) (LiveMonitorSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return LiveMonitorSnapshot{}, err
	}
	sample := LiveMonitorSnapshot{Scope: "host", CPUOverloads: common.RecentCPUOverloads()}
	if common.IsRunningInContainer() {
		sample.Scope = "container"
	}
	entry := &process.Process{Pid: int32(os.Getpid())}
	sample.Process = readMonitorProcess(ctx, entry, "MyAPI")
	inbound := liveMonitorInbound.Load()
	sample.Inbound = &inbound
	total, busy := readMonitorCPU(ctx)
	sample.CPUTotal = total

	if sample.Scope == "host" {
		sample.Host = readMonitorHost(ctx, total, busy)
	} else if os.Getenv("MYAPI_OPERATIONS_SOCKET") != "" {
		// A daemon that is absent, disabled or outdated must not hide the
		// local process sample. Keep its deadline within the snapshot budget.
		hostCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		raw, err := OperationsBridge(hostCtx, actorID, "live-monitor", "", "")
		cancel()
		if err == nil {
			host, decodeErr := decodeLiveMonitorHost(raw)
			if decodeErr == nil {
				sample.Scope = "host"
				sample.Host = &host
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return LiveMonitorSnapshot{}, err
	}
	sample.SampledAt = time.Now().UnixMilli()
	return sample, nil
}

func readMonitorCPU(ctx context.Context) (total, busy *float64) {
	stats, err := cpu.TimesWithContext(ctx, false)
	if err != nil || len(stats) == 0 {
		return nil, nil
	}
	s := stats[0]
	active := s.User + s.Nice + s.System + s.Irq + s.Softirq + s.Steal
	all := active + s.Idle + s.Iowait
	return &all, &active
}

func readMonitorProcess(ctx context.Context, p *process.Process, name string) LiveMonitorProcess {
	row := LiveMonitorProcess{PID: p.Pid, Name: name}
	row.StartedAt, _ = p.CreateTimeWithContext(ctx)
	if value, err := p.TimesWithContext(ctx); err == nil && value != nil && row.StartedAt > 0 {
		used := value.User + value.System
		row.CPUTime = &used
	}
	if memory, err := p.MemoryInfoWithContext(ctx); err == nil && memory != nil {
		row.RSS = &memory.RSS
	}
	return row
}

func readMonitorHost(ctx context.Context, total, busy *float64) *LiveMonitorHost {
	host := &LiveMonitorHost{CPUTotal: total, CPUBusy: busy}
	if m, err := mem.VirtualMemoryWithContext(ctx); err == nil && m != nil {
		host.MemoryUsed, host.MemorySize = &m.Used, &m.Total
	}
	root := "/"
	if runtime.GOOS == "windows" {
		root = os.Getenv("SystemDrive") + `\`
	}
	if d, err := disk.UsageWithContext(ctx, root); err == nil && d != nil {
		host.DiskFree = &d.Free
	}
	if l, err := load.AvgWithContext(ctx); err == nil && l != nil && runtime.GOOS != "windows" {
		host.Load = &l.Load1
	}
	fillMonitorHostIO(ctx, host)
	if entries, err := process.ProcessesWithContext(ctx); err == nil {
		host.ProcessesTruncated = len(entries) > 512
		host.Processes = make([]LiveMonitorProcess, 0, min(512, len(entries)))
		slices.SortFunc(entries, func(a, b *process.Process) int { return int(a.Pid) - int(b.Pid) })
		for _, p := range entries[:min(512, len(entries))] {
			if ctx.Err() != nil {
				break
			}
			if name, err := p.NameWithContext(ctx); err == nil && name != "" {
				name = strings.Map(func(r rune) rune {
					if unicode.IsControl(r) {
						return ' '
					}
					return r
				}, name)
				host.Processes = append(host.Processes, readMonitorProcess(ctx, p, name))
			}
		}
	}
	return host
}

func decodeLiveMonitorHost(raw []byte) (LiveMonitorHost, error) {
	var host LiveMonitorHost
	if err := common.Unmarshal(raw, &host); err != nil {
		return host, err
	}
	if len(host.Processes) > 512 || host.CPUTotal == nil || host.CPUBusy == nil || *host.CPUBusy < 0 ||
		*host.CPUTotal <= 0 || *host.CPUBusy > *host.CPUTotal {
		return host, errors.New("invalid live monitor snapshot")
	}
	for _, row := range host.Processes {
		if row.PID <= 0 || len(row.Name) == 0 || len(row.Name) > 256 || row.StartedAt < 0 ||
			(row.CPUTime != nil && (*row.CPUTime < 0 || row.StartedAt == 0)) {
			return host, errors.New("invalid live monitor process")
		}
	}
	return host, nil
}
