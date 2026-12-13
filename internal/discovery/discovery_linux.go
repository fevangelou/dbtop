//go:build linux

package discovery

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// FindProcessPIDs returns all Linux PIDs whose /proc/<pid>/comm matches any name in names.
func FindProcessPIDs(names []string) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		commBytes, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(commBytes))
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
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, "", ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		commBytes, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(commBytes))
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
		cmdlineBytes, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err == nil {
			parts := bytes.Split(cmdlineBytes, []byte{0})
			for _, part := range parts {
				s := string(part)
				if strings.HasPrefix(s, "--socket=") {
					sock = strings.TrimPrefix(s, "--socket=")
					break
				}
			}
		}
		return pid, comm, sock
	}
	return 0, "", ""
}
