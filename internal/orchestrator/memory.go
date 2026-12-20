package orchestrator

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/maksimyugai/github-runners/internal/runner"
)

const (
	sampleEvery   = 2 * time.Second
	sampleTimeout = 5 * time.Second
)

// sampleMemory records the most memory each running runner used, until ctx is
// canceled. The engine offers no peak without the page cache, which grows up to
// the limit in any job that writes many files. Shorter peaks can be missed.
func (m *Manager) sampleMemory(ctx context.Context) {
	failing := false
	for sleep(ctx, sampleEvery) {
		m.mu.Lock()
		running := m.running // Replaced as a whole, never changed.
		m.mu.Unlock()
		for _, c := range running {
			sampleCtx, cancel := context.WithTimeout(ctx, sampleTimeout)
			used, err := m.containers.Memory(sampleCtx, c.ID)
			cancel()
			if err != nil {
				// Normal for a runner that just ended, so report only a change.
				if !failing && ctx.Err() == nil {
					slog.Debug("cannot read memory use", "runner", c.Name, "err", err)
				}
				failing = true
				continue
			}
			failing = false
			m.mu.Lock()
			m.peaks[c.Name] = max(m.peaks[c.Name], used)
			m.mu.Unlock()
		}
	}
}

// recordPeak reports the peak of a runner that ended. The caller holds m.mu.
func (m *Manager) recordPeak(p *pool, c runner.Container) {
	if peak := m.peaks[c.Name]; p != nil && peak > 0 {
		m.metrics.memory.WithLabelValues(p.key.Repo, p.key.Tier).Observe(float64(peak))
	}
	delete(m.peaks, c.Name)
}

// memInfo shows the host's memory, also inside a container.
const memInfo = "/proc/meminfo"

// hostMemory returns the host's total memory and how much of it programs could
// still get, in bytes.
func hostMemory(path string) (total, available int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	return parseMemInfo(f)
}

func parseMemInfo(r io.Reader) (total, available int64, err error) {
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		name, value, _ := strings.Cut(lines.Text(), ":")
		var into *int64
		switch name {
		case "MemTotal":
			into = &total
		case "MemAvailable":
			into = &available
		default:
			continue
		}
		var kb int64
		if _, err := fmt.Sscanf(value, "%d kB", &kb); err != nil {
			return 0, 0, fmt.Errorf("%s: %w", name, err)
		}
		*into = kb << 10
	}
	if err := lines.Err(); err != nil {
		return 0, 0, err
	}
	if total == 0 || available == 0 {
		return 0, 0, fmt.Errorf("no MemTotal or MemAvailable")
	}
	return total, available, nil
}
