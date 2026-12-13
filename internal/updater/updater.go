package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Manifest describes the latest published dbtop release (hosted at docs/updates/latest.json).
type Manifest struct {
	Version     string            `json:"version"`
	ReleaseDate string            `json:"release_date"`
	URL         string            `json:"url"`
	Notes       string            `json:"notes"`
	Assets      map[string]string `json:"assets"`
	SHA256      map[string]string `json:"sha256"`
}

// Check fetches the update manifest and returns it if a newer version is available.
func Check(ctx context.Context, manifestURL, currentVersion string) (*Manifest, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", "dbtop/"+currentVersion)

	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("update check HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, false, err
	}

	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, false, err
	}
	return &m, IsNewer(m.Version, currentVersion), nil
}

// IsNewer compares major.minor (or major.minor.patch) version strings.
func IsNewer(remote, current string) bool {
	rParts := parseVer(remote)
	cParts := parseVer(current)
	for i := 0; i < 3; i++ {
		if rParts[i] > cParts[i] {
			return true
		}
		if rParts[i] < cParts[i] {
			return false
		}
	}
	return false
}

func parseVer(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		v = v[:idx]
	}
	var out [3]int
	for i, p := range strings.Split(v, ".") {
		if i >= 3 {
			break
		}
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

// CanSelfUpdate reports whether the running binary is writable and not in a package-managed /usr/bin path.
func CanSelfUpdate() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return "", false
	}
	// Avoid overwriting distro-packaged binaries in /usr/bin
	if strings.HasPrefix(exe, "/usr/bin/") || strings.HasPrefix(exe, "/bin/") {
		return exe, false
	}
	// On FreeBSD, pkg installs to /usr/local/bin/dbtop; refuse self-update if pkg owns it
	if runtime.GOOS == "freebsd" {
		if exec.Command("pkg", "which", "-q", exe).Run() == nil {
			return exe, false
		}
	}
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".dbtop-update-*")
	if err != nil {
		return exe, false
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpName)
	return exe, true
}

// Apply downloads the binary for the current architecture, verifies SHA-256, and replaces exePath atomically.
func Apply(ctx context.Context, m *Manifest, exePath string) error {
	if m == nil {
		return fmt.Errorf("no update manifest")
	}
	archKey := runtime.GOOS + "-" + runtime.GOARCH
	dlURL := m.Assets[archKey]
	if dlURL == "" {
		return fmt.Errorf("no release asset for %s", archKey)
	}
	expectedHash := strings.ToLower(strings.TrimSpace(m.SHA256[archKey]))
	if expectedHash == "" {
		return fmt.Errorf("missing SHA-256 checksum for %s in update manifest", archKey)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	dir := filepath.Dir(exePath)
	tmp, err := os.CreateTemp(dir, ".dbtop-new-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 100*1024*1024)); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	actualHash := hex.EncodeToString(h.Sum(nil))
	if actualHash != expectedHash {
		return fmt.Errorf("SHA-256 mismatch: got %s, want %s", actualHash, expectedHash)
	}

	if err := os.Chmod(tmpPath, 0755); err != nil {
		return err
	}
	return os.Rename(tmpPath, exePath)
}
