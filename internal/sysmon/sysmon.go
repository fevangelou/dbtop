package sysmon

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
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

func (c *Collector) sampleProcesses(pids []int, dSysTotal uint64, now time.Time, snap *Snapshot) {
	var totalTicks, totalRSS, totalReadB, totalWriteB uint64
	var totalThreads int
	var anyOK, anyIO bool

	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		ticks, ok := readProcCPU(pid)
		if !ok {
			continue
		}
		anyOK = true
		totalTicks += ticks

		rss, threads := readProcStatus(pid)
		totalRSS += rss
		totalThreads += threads

		if rB, wB, ioOK := readProcIO(pid); ioOK {
			anyIO = true
			totalReadB += rB
			totalWriteB += wB
		}
	}

	if !anyOK {
		return
	}
	snap.Process.Available = true
	snap.Process.PID = pids[0]

	if c.hasPrevProc && dSysTotal > 0 && totalTicks >= c.prevProcCPU {
		dProc := float64(totalTicks - c.prevProcCPU)
		pct := (dProc / float64(dSysTotal)) * 100.0
		if pct > 100 {
			pct = 100
		}
		snap.Process.CPUPercent = pct
	}
	c.prevProcCPU = totalTicks
	c.hasPrevProc = true

	snap.Process.RSSBytes = totalRSS
	snap.Process.Threads = totalThreads
	if snap.System.MemTotal > 0 {
		snap.Process.MemPercent = (float64(totalRSS) / float64(snap.System.MemTotal)) * 100.0
	}

	if anyIO {
		snap.Process.HasIO = true
		if c.hasPrevIO && !c.prevTime.IsZero() {
			dt := now.Sub(c.prevTime).Seconds()
			if dt > 0 {
				if totalReadB >= c.prevReadB {
					snap.Process.ReadBytesPS = float64(totalReadB-c.prevReadB) / dt
				}
				if totalWriteB >= c.prevWriteB {
					snap.Process.WriteBytesPS = float64(totalWriteB-c.prevWriteB) / dt
				}
			}
		}
		c.prevReadB = totalReadB
		c.prevWriteB = totalWriteB
		c.hasPrevIO = true
	}
}

func readSysCPU() (uint64, uint64, error) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "cpu ") {
			fields := strings.Fields(line)
			if len(fields) < 5 {
				return 0, 0, fmt.Errorf("unexpected /proc/stat cpu line")
			}
			var total, idle uint64
			for i := 1; i < len(fields); i++ {
				v, err := strconv.ParseUint(fields[i], 10, 64)
				if err != nil {
					continue
				}
				total += v
				if i == 4 || i == 5 { // idle + iowait
					idle += v
				}
			}
			return total, idle, nil
		}
	}
	return 0, 0, fmt.Errorf("cpu line not found")
}

func readMemInfo(sys *SystemStats) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return
	}
	defer f.Close()

	var memTotal, memAvail, memFree, buffers, cached, swapTotal, swapFree uint64
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		valBytes := val * 1024
		switch fields[0] {
		case "MemTotal:":
			memTotal = valBytes
		case "MemAvailable:":
			memAvail = valBytes
		case "MemFree:":
			memFree = valBytes
		case "Buffers:":
			buffers = valBytes
		case "Cached:":
			cached = valBytes
		case "SwapTotal:":
			swapTotal = valBytes
		case "SwapFree:":
			swapFree = valBytes
		}
	}

	sys.MemTotal = memTotal
	if memAvail == 0 && memTotal > 0 {
		memAvail = memFree + buffers + cached
	}
	if memTotal >= memAvail {
		sys.MemUsed = memTotal - memAvail
	}
	if memTotal > 0 {
		sys.MemPercent = (float64(sys.MemUsed) / float64(memTotal)) * 100.0
	}

	sys.SwapTotal = swapTotal
	if swapTotal >= swapFree {
		sys.SwapUsed = swapTotal - swapFree
	}
	if swapTotal > 0 {
		sys.SwapPercent = (float64(sys.SwapUsed) / float64(swapTotal)) * 100.0
	}
}

func readLoadAvg(sys *SystemStats) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return
	}
	fields := strings.Fields(string(b))
	if len(fields) >= 3 {
		sys.Load1, _ = strconv.ParseFloat(fields[0], 64)
		sys.Load5, _ = strconv.ParseFloat(fields[1], 64)
		sys.Load15, _ = strconv.ParseFloat(fields[2], 64)
	}
}

func readUptime(sys *SystemStats) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return
	}
	fields := strings.Fields(string(b))
	if len(fields) >= 1 {
		secs, err := strconv.ParseFloat(fields[0], 64)
		if err == nil {
			sys.Uptime = time.Duration(secs * float64(time.Second))
		}
	}
}

func readProcCPU(pid int) (uint64, bool) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	// comm can contain spaces and parentheses; find last ')'
	s := string(b)
	idx := strings.LastIndexByte(s, ')')
	if idx < 0 || idx+2 >= len(s) {
		return 0, false
	}
	fields := strings.Fields(s[idx+2:])
	// fields[11] = utime (14th overall), fields[12] = stime (15th overall)
	if len(fields) < 13 {
		return 0, false
	}
	utime, err1 := strconv.ParseUint(fields[11], 10, 64)
	stime, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return utime + stime, true
}

func readProcStatus(pid int) (rssBytes uint64, threads int) {
	f, err := os.Open(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return 0, 0
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, _ := strconv.ParseUint(fields[1], 10, 64)
				rssBytes = kb * 1024
			}
		} else if strings.HasPrefix(line, "Threads:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				threads, _ = strconv.Atoi(fields[1])
			}
		}
	}
	return rssBytes, threads
}

func readProcIO(pid int) (readBytes, writeBytes uint64, ok bool) {
	f, err := os.Open(filepath.Join("/proc", strconv.Itoa(pid), "io"))
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "read_bytes:":
			readBytes, _ = strconv.ParseUint(fields[1], 10, 64)
		case "write_bytes:":
			writeBytes, _ = strconv.ParseUint(fields[1], 10, 64)
		}
	}
	return readBytes, writeBytes, true
}
