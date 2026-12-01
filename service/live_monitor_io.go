package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/shirou/gopsutil/disk"
	"github.com/shirou/gopsutil/net"
)

func fillMonitorHostIO(ctx context.Context, host *LiveMonitorHost) {
	if values, err := net.IOCountersWithContext(ctx, true); err == nil {
		counters := LiveMonitorCounters{}
		for _, v := range values {
			if v.Name == "lo" || strings.HasPrefix(strings.ToLower(v.Name), "loopback") {
				continue
			}
			counters.Read += v.BytesRecv
			counters.Write += v.BytesSent
			host.Network = &counters
		}
	}
	// On Linux sum whole leaf devices only, excluding partitions, software
	// layers, and virtual loop/ram disks that would count the same I/O twice.
	if runtime.GOOS != "linux" {
		return
	}
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
			continue
		}
		slaves, err := os.ReadDir(filepath.Join("/sys/block", name, "slaves"))
		if err == nil && len(slaves) == 0 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return
	}
	if devices, err := disk.IOCountersWithContext(ctx, names...); err == nil && len(devices) > 0 {
		counters := LiveMonitorCounters{}
		for _, device := range devices {
			counters.Read += device.ReadBytes
			counters.Write += device.WriteBytes
		}
		host.Disk = &counters
	}
}
