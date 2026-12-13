//go:build freebsd || openbsd || netbsd

package discovery

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// FindProcessPIDs returns all BSD PIDs whose process name matches any pattern in names.
func FindProcessPIDs(names []string) []int {
	out, err := exec.Command("ps", "-ax", "-o", "pid=,comm=").Output()
	if err != nil {
		return nil
	}
	var pids []int
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		comm := filepath.Base(fields[1])
		for _, n := range names {
			if matchProcName(comm, n) {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

func findProcess(names []string) (int, string, string) {
	out, err := exec.Command("ps", "-ax", "-o", "pid=,comm=,args=").Output()
	if err != nil {
		return 0, "", ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		comm := filepath.Base(fields[1])
		matched := false
		for _, n := range names {
			if matchProcName(comm, n) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}

		sock := ""
		for _, arg := range fields[2:] {
			if strings.HasPrefix(arg, "--socket=") {
				sock = strings.TrimPrefix(arg, "--socket=")
				break
			}
		}
		return pid, comm, sock
	}
	return 0, "", ""
}
