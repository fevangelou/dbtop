//go:build freebsd || openbsd || netbsd

package sqlite

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func findOpenHolders(dbPath string) []procHolder {
	selfPID := os.Getpid()
	seen := make(map[int]bool)
	var out []procHolder

	for _, target := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		b, err := exec.Command("fstat", target).Output()
		if err != nil {
			continue
		}
		for i, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if i == 0 {
				continue
			}
			fields := strings.Fields(line)
			// USER CMD PID FD ...
			if len(fields) < 4 {
				continue
			}
			pid, err := strconv.Atoi(fields[2])
			if err != nil || pid <= 0 || pid == selfPID || seen[pid] {
				continue
			}
			seen[pid] = true
			out = append(out, procHolder{
				PID:  pid,
				User: fields[0],
				Comm: fields[1],
				File: target,
			})
		}
	}
	return out
}
