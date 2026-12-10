package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// RenderBar renders a compact btop-style percentage bar.
func RenderBar(pct float64, width int, fillColor lipgloss.Color) string {
	if width < 4 {
		width = 4
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int(math.Round((pct / 100.0) * float64(width)))
	if filled > width {
		filled = width
	}
	empty := width - filled

	fillStyle := lipgloss.NewStyle().Foreground(fillColor)
	emptyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	return fillStyle.Render(strings.Repeat("█", filled)) + emptyStyle.Render(strings.Repeat("░", empty))
}

// RenderBrailleLineGraph renders a high-precision btop-style Unicode Braille line graph.
// Each character cell encodes 2 horizontal points x 4 vertical levels.
func RenderBrailleLineGraph(values []float64, width, height int, color lipgloss.Color) []string {
	if width <= 0 || height <= 0 {
		return nil
	}

	// Braille dot bitmasks: [col 0..1][row 0..3 from top to bottom]
	dotBits := [2][4]rune{
		{0x01, 0x02, 0x04, 0x40},
		{0x08, 0x10, 0x20, 0x80},
	}

	totalCols := width * 2
	totalRows := height * 4

	// Align recorded samples to the right edge; -1 means no sample yet
	samples := make([]float64, totalCols)
	hasSample := make([]bool, totalCols)
	n := len(values)
	if n > totalCols {
		values = values[n-totalCols:]
		n = totalCols
	}
	offset := totalCols - n
	maxVal := 0.0
	for i := 0; i < n; i++ {
		samples[offset+i] = values[i]
		hasSample[offset+i] = true
		if values[i] > maxVal {
			maxVal = values[i]
		}
	}
	if maxVal <= 0 {
		maxVal = 1
	}

	// Grid of braille bitmasks [charRow][charCol]
	grid := make([][]rune, height)
	for r := 0; r < height; r++ {
		grid[r] = make([]rune, width)
	}

	prevY := -1
	for x := 0; x < totalCols; x++ {
		if !hasSample[x] {
			continue
		}
		v := samples[x]
		if v < 0 {
			v = 0
		}
		norm := v / maxVal
		if norm > 1 {
			norm = 1
		}
		// y = 0 is top, totalRows-1 is bottom
		y := totalRows - 1 - int(math.Round(norm*float64(totalRows-1)))
		if y < 0 {
			y = 0
		}
		if y >= totalRows {
			y = totalRows - 1
		}

		// Connect vertically to previous point for a continuous line
		yStart, yEnd := y, y
		if prevY >= 0 {
			if prevY < y {
				yStart, yEnd = prevY, y
			} else if prevY > y {
				yStart, yEnd = y, prevY
			}
		}
		charCol := x / 2
		subCol := x % 2
		for py := yStart; py <= yEnd; py++ {
			charRow := py / 4
			subRow := py % 4
			grid[charRow][charCol] |= dotBits[subCol][subRow]
		}
		prevY = y
	}

	style := lipgloss.NewStyle().Foreground(color)
	rows := make([]string, height)
	for r := 0; r < height; r++ {
		var sb strings.Builder
		sb.Grow(width * 3)
		for c := 0; c < width; c++ {
			if grid[r][c] == 0 {
				sb.WriteRune(' ')
			} else {
				sb.WriteRune(0x2800 + grid[r][c])
			}
		}
		rows[r] = style.Render(sb.String())
	}
	return rows
}

// FormatBytes formats byte counts into human-readable units.
func FormatBytes(b uint64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
		TB = 1024 * GB
	)
	switch {
	case b >= TB:
		return fmt.Sprintf("%.1fT", float64(b)/TB)
	case b >= GB:
		return fmt.Sprintf("%.1fG", float64(b)/GB)
	case b >= MB:
		return fmt.Sprintf("%.1fM", float64(b)/MB)
	case b >= KB:
		return fmt.Sprintf("%.0fK", float64(b)/KB)
	default:
		return fmt.Sprintf("%dB", b)
	}
}

// FormatRate formats bytes/sec.
func FormatRate(bps float64) string {
	if bps < 0 {
		bps = 0
	}
	return FormatBytes(uint64(bps)) + "/s"
}

// FormatShort formats large counts like 12.4k, 3.1M.
func FormatShort(n uint64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fG", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// FormatDuration formats uptime like classic `uptime` (e.g. "14d 03:22" or "42m").
func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %02d:%02d", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %02dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

// Truncate clips s to maxLen runes with an ellipsis.
func Truncate(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen == 1 {
		return "…"
	}
	return string(runes[:maxLen-1]) + "…"
}

// PadRight pads or truncates a string to an exact rune width.
func PadRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	t := Truncate(s, width)
	rLen := len([]rune(t))
	if rLen < width {
		return t + strings.Repeat(" ", width-rLen)
	}
	return t
}
