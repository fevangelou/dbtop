package sysmon

import (
	"runtime"
	"time"
)

// SystemStats holds Linux system-wide resource metrics.
type SystemStats struct {
	CPUPercent  float64
	MemTotal    uint64 // bytes
	MemUsed     uint64 // bytes
	MemPercent  float64
	SwapTotal   uint64
	SwapUsed    uint64
	SwapPercent float64
	Load1       float64
	Load5       float64
	Load15      float64
	Uptime      time.Duration
	NumCPU      int
}

// ProcessStats holds resource metrics for the monitored database server process.
type ProcessStats struct {
	Available   bool
	PID         int
	CPUPercent  float64 // normalized 0..100% of total system CPU
	RSSBytes    uint64
	MemPercent  float64 // % of system MemTotal
	Threads     int
	ReadBytesPS float64 // disk read bytes/sec (if /proc/<pid>/io readable)
	WriteBytesPS float64
	HasIO       bool
}

// Snapshot combines system-wide and DB-process metrics.
type Snapshot struct {
	System  SystemStats
	Process ProcessStats
}

// Collector tracks previous /proc counters to compute CPU and I/O deltas.
type Collector struct {
	prevSysTotal uint64
	prevSysIdle  uint64
	prevProcCPU  uint64
	prevReadB    uint64
	prevWriteB   uint64
	prevTime     time.Time
	hasPrevSys   bool
	hasPrevProc  bool
	hasPrevIO    bool
}

// NewCollector creates a Linux /proc resource collector.
func NewCollector() *Collector {
	return &Collector{}
}

// Sample reads /proc for system-wide and optional single DB PID metrics.
func (c *Collector) Sample(dbPID int) Snapshot {
	if dbPID > 0 {
		return c.SamplePIDs([]int{dbPID})
	}
	return c.SamplePIDs(nil)
}

// SamplePIDs reads /proc for system-wide and aggregated multi-PID DB process metrics.
func (c *Collector) SamplePIDs(pids []int) Snapshot {
	now := time.Now()
	var snap Snapshot
	snap.System.NumCPU = runtime.NumCPU()

	// 1. System CPU
	sysTotal, sysIdle, err := readSysCPU()
	if err == nil {
		if c.hasPrevSys && sysTotal > c.prevSysTotal {
			dTotal := float64(sysTotal - c.prevSysTotal)
			dIdle := float64(sysIdle - c.prevSysIdle)
			if dTotal > 0 {
				snap.System.CPUPercent = ((dTotal - dIdle) / dTotal) * 100.0
				if snap.System.CPUPercent < 0 {
					snap.System.CPUPercent = 0
				}
			}
		}
		dSysTotal := uint64(0)
		if c.hasPrevSys && sysTotal > c.prevSysTotal {
			dSysTotal = sysTotal - c.prevSysTotal
		}
		c.prevSysTotal = sysTotal
		c.prevSysIdle = sysIdle
		c.hasPrevSys = true

		// 2. System Memory, Load, Uptime
		readMemInfo(&snap.System)
		readLoadAvg(&snap.System)
		readUptime(&snap.System)

		// 3. DB Process Stats (aggregated across all PIDs)
		if len(pids) > 0 {
			c.sampleProcesses(pids, dSysTotal, now, &snap)
		}
	} else {
		readMemInfo(&snap.System)
		readLoadAvg(&snap.System)
		readUptime(&snap.System)
	}

	c.prevTime = now
	return snap
}
