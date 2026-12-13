//go:build linux

package sqlite

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

func findOpenHolders(dbPath string) []procHolder {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	targets := map[string]bool{
		dbPath:          true,
		dbPath + "-wal": true,
		dbPath + "-shm": true,
	}

	var out []procHolder
	selfPID := os.Getpid()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 || pid == selfPID {
			continue
		}
		fdDir := filepath.Join("/proc", e.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			if targets[link] {
				commB, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
				cmdB, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
				cmdline := strings.TrimSpace(strings.ReplaceAll(string(cmdB), "\x00", " "))
				out = append(out, procHolder{
					PID:     pid,
					Comm:    strings.TrimSpace(string(commB)),
					User:    procOwner(filepath.Join("/proc", e.Name())),
					File:    link,
					Cmdline: cmdline,
				})
				break
			}
		}
	}
	return out
}

func procOwner(procPath string) string {
	b, err := os.ReadFile(filepath.Join(procPath, "status"))
	if err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "Uid:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					if u, err := user.LookupId(fields[1]); err == nil {
						return u.Username
					}
				}
			}
		}
	}
	return ""
}
