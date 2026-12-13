//go:build freebsd || openbsd || netbsd

package sysmon

import (
	"encoding/binary"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func (c *Collector) sampleProcesses(pids []int, _ uint64, _ time.Time, snap *Snapshot) {
	var pidArgs []string
	for _, p := range pids {
		if p > 0 {
			pidArgs = append(pidArgs, strconv.Itoa(p))
		}
	}
	if len(pidArgs) == 0 {
		return
	}

	cols := "pid=,rss=,%cpu="
	if runtime.GOOS == "freebsd" || runtime.GOOS == "netbsd" {
		cols = "pid=,rss=,%cpu=,nlwp="
	}
	out, err := exec.Command("ps", "-p", strings.Join(pidArgs, ","), "-o", cols).Output()
	if err != nil {
		return
	}

	var totalRSS uint64
	var totalCPU float64
	var totalThreads int
	var firstPID int
	anyOK := false

	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		if firstPID == 0 {
			firstPID = pid
		}
		anyOK = true
		rssKB, _ := strconv.ParseUint(fields[1], 10, 64)
		totalRSS += rssKB * 1024
		cpuPct, _ := strconv.ParseFloat(fields[2], 64)
		totalCPU += cpuPct
		if len(fields) >= 4 {
			if nlwp, err := strconv.Atoi(fields[3]); err == nil && nlwp > 0 {
				totalThreads += nlwp
			} else {
				totalThreads++
			}
		} else {
			totalThreads++
		}
	}

	if !anyOK {
		return
	}
	snap.Process.Available = true
	snap.Process.PID = firstPID
	snap.Process.RSSBytes = totalRSS
	snap.Process.Threads = totalThreads
	if snap.System.NumCPU > 0 {
		pct := totalCPU / float64(snap.System.NumCPU)
		if pct > 100 {
			pct = 100
		}
		snap.Process.CPUPercent = pct
	}
	if snap.System.MemTotal > 0 {
		snap.Process.MemPercent = (float64(totalRSS) / float64(snap.System.MemTotal)) * 100.0
	}
}

func readSysCPU() (uint64, uint64, error) {
	if raw, err := unix.SysctlRaw("kern.cp_time"); err == nil && len(raw) >= 20 {
		stride := len(raw) / 5
		if stride == 8 || stride == 4 {
			var total, idle uint64
			for i := 0; i < 5; i++ {
				var v uint64
				if stride == 8 {
					v = binary.LittleEndian.Uint64(raw[i*8 : (i+1)*8])
				} else {
					v = uint64(binary.LittleEndian.Uint32(raw[i*4 : (i+1)*4]))
				}
				total += v
				if i == 4 {
					idle = v
				}
			}
			return total, idle, nil
		}
	}

	out, err := exec.Command("sysctl", "-n", "kern.cp_time").Output()
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(string(out))
	if len(fields) < 5 {
		return 0, 0, fmt.Errorf("unexpected kern.cp_time output")
	}
	var total, idle uint64
	for i := 0; i < 5; i++ {
		v, _ := strconv.ParseUint(fields[i], 10, 64)
		total += v
		if i == 4 {
			idle = v
		}
	}
	return total, idle, nil
}

func readMemInfo(sys *SystemStats) {
	switch runtime.GOOS {
	case "freebsd":
		readMemFreeBSD(sys)
	case "openbsd", "netbsd":
		readMemOpenNetBSD(sys)
	}
}

func readMemFreeBSD(sys *SystemStats) {
	memTotal, _ := sysctlUint64("hw.physmem")
	pageSize, _ := sysctlUint64("vm.stats.vm.v_page_size")
	if pageSize == 0 {
		pageSize = 4096
	}
	freeCnt, _ := sysctlUint64("vm.stats.vm.v_free_count")
	inactCnt, _ := sysctlUint64("vm.stats.vm.v_inactive_count")
	cacheCnt, _ := sysctlUint64("vm.stats.vm.v_cache_count")

	memAvail := (freeCnt + inactCnt + cacheCnt) * pageSize
	sys.MemTotal = memTotal
	if memTotal >= memAvail {
		sys.MemUsed = memTotal - memAvail
	}
	if memTotal > 0 {
		sys.MemPercent = (float64(sys.MemUsed) / float64(memTotal)) * 100.0
	}

	if out, err := exec.Command("swapinfo", "-k").Output(); err == nil {
		for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if i == 0 {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				totKB, _ := strconv.ParseUint(fields[1], 10, 64)
				usedKB, _ := strconv.ParseUint(fields[2], 10, 64)
				sys.SwapTotal += totKB * 1024
				sys.SwapUsed += usedKB * 1024
			}
		}
		if sys.SwapTotal > 0 {
			sys.SwapPercent = (float64(sys.SwapUsed) / float64(sys.SwapTotal)) * 100.0
		}
	}
}

func readMemOpenNetBSD(sys *SystemStats) {
	memTotal, _ := sysctlUint64("hw.physmem64")
	if memTotal == 0 {
		memTotal, _ = sysctlUint64("hw.physmem")
	}
	sys.MemTotal = memTotal

	// Parse vmstat -s for active/free memory and swapctl -sk for swap
	if out, err := exec.Command("vmstat", "-s").Output(); err == nil {
		var pageSize, freePages uint64
		for _, line := range strings.Split(string(out), "\n") {
			low := strings.ToLower(strings.TrimSpace(line))
			fields := strings.Fields(low)
			if len(fields) < 2 {
				continue
			}
			val, err := strconv.ParseUint(fields[0], 10, 64)
			if err != nil {
				continue
			}
			if strings.Contains(low, "bytes per page") {
				pageSize = val
			} else if strings.Contains(low, "pages free") {
				freePages = val
			}
		}
		if pageSize > 0 && memTotal >= freePages*pageSize {
			sys.MemUsed = memTotal - freePages*pageSize
			if memTotal > 0 {
				sys.MemPercent = (float64(sys.MemUsed) / float64(memTotal)) * 100.0
			}
		}
	}

	if out, err := exec.Command("swapctl", "-sk").Output(); err == nil {
		// e.g. "total: 1048576 1K-blocks allocated, 0 used, 1048576 available"
		fields := strings.Fields(string(out))
		for i, f := range fields {
			if f == "total:" && i+1 < len(fields) {
				totKB, _ := strconv.ParseUint(fields[i+1], 10, 64)
				sys.SwapTotal = totKB * 1024
			}
			if f == "used," && i > 0 {
				usedKB, _ := strconv.ParseUint(fields[i-1], 10, 64)
				sys.SwapUsed = usedKB * 1024
			}
		}
		if sys.SwapTotal > 0 {
			sys.SwapPercent = (float64(sys.SwapUsed) / float64(sys.SwapTotal)) * 100.0
		}
	}
}

func sysctlUint64(name string) (uint64, error) {
	if v, err := unix.SysctlUint64(name); err == nil {
		return v, nil
	}
	if v, err := unix.SysctlUint32(name); err == nil {
		return uint64(v), nil
	}
	out, err := exec.Command("sysctl", "-n", name).Output()
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
}

func readLoadAvg(sys *SystemStats) {
	out, err := exec.Command("sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return
	}
	s := strings.NewReplacer("{", "", "}", "").Replace(string(out))
	fields := strings.Fields(s)
	if len(fields) >= 3 {
		sys.Load1, _ = strconv.ParseFloat(fields[0], 64)
		sys.Load5, _ = strconv.ParseFloat(fields[1], 64)
		sys.Load15, _ = strconv.ParseFloat(fields[2], 64)
	}
}

func readUptime(sys *SystemStats) {
	if raw, err := unix.SysctlRaw("kern.boottime"); err == nil && len(raw) >= 8 {
		bootSec := int64(binary.LittleEndian.Uint64(raw[:8]))
		if bootSec > 0 {
			d := time.Since(time.Unix(bootSec, 0))
			if d > 0 {
				sys.Uptime = d
				return
			}
		}
	}
}
