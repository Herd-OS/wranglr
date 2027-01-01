package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Observe child launch errors while forwarding the original bounded streams.
// Keep only enough overlap to recognize a diagnostic split across writes.
type composeTaskStream struct {
	io.Writer
	tail      []byte
	exhausted bool
}

func (s *composeTaskStream) Write(p []byte) (int, error) {
	if !s.exhausted {
		data := bytes.ToLower(append(s.tail, p...))
		for _, marker := range []string{"resource temporarily unavailable", "eagain", "cannot fork", "can't fork", "failed to create new os thread", "newosproc"} {
			if bytes.Contains(data, []byte(marker)) {
				s.exhausted = true
				break
			}
		}
		s.tail = append(s.tail[:0], data[max(0, len(data)-32):]...)
	}
	return s.Writer.Write(p)
}

type composeDiagnosticKey struct{}

const (
	composeTaskFile          = "task-metrics"
	composeTaskEvidenceLimit = 512
)

// A single independent item per check. Never include it in a stream digest,
// the proof log, or an artifact inventory.
type composeTaskEvidence string

func (m composeTaskEvidence) complete() bool {
	return len(m) <= composeTaskEvidenceLimit && strings.HasPrefix(string(m), "\nchecker process capacity: pids.max=") &&
		(strings.HasSuffix(string(m), " source=local\n") || strings.HasSuffix(string(m), " source=unknown\n"))
}

func (m composeTaskEvidence) retain(dir string, attempt, position int) {
	if !m.complete() {
		return
	}
	name := fmt.Sprintf("attempt-%d-%s", attempt, implementationLog(position, "tasks"))
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	n, err := f.WriteString(string(m))
	if f.Close() != nil || err != nil || n != len(m) {
		_ = os.Remove(path)
	}
}

type composeTaskSample struct {
	limit, peak, events, local string
}

func taskMetric(path string, counter bool) string {
	f, err := os.Open(path)
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1024))
	if err != nil || len(b) == 1024 {
		return "unknown"
	}
	v := strings.TrimSpace(string(b))
	if counter {
		lines := v
		v = ""
		for line := range strings.SplitSeq(lines, "\n") {
			if n, ok := strings.CutPrefix(line, "max "); ok {
				v = n
				break
			}
		}
	} else if v == "max" {
		return v
	}
	if _, err := strconv.ParseUint(v, 10, 64); err != nil {
		return "unknown"
	}
	return v
}

// Only use the unified hierarchy rooted at the checker's own cgroup.
// Never substitute a host-wide or ancestor counter.
func composeTaskRoot() (string, bool) {
	f, err := os.Open("/proc/self/cgroup")
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64))
	if err != nil || string(b) != "0::/\n" {
		return "", false
	}
	// Require a namespace-rooted cgroup2 mount. With pids_localevents a
	// denied fork may be counted at the caller even for an ancestor limit.
	mounts, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "", false
	}
	defer mounts.Close()
	scanner := bufio.NewScanner(io.LimitReader(mounts, 64<<10))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 10 && fields[3] == "/" && fields[4] == "/sys/fs/cgroup" && fields[len(fields)-3] == "cgroup2" {
			return fields[4], !strings.Contains(fields[len(fields)-1], "pids_localevents")
		}
	}
	return "", false
}

func sampleComposeTasks(root string, localEvents bool) composeTaskSample {
	if root == "" {
		return composeTaskSample{"unknown", "unknown", "unknown", "unknown"}
	}
	local := "unknown"
	if localEvents {
		local = taskMetric(filepath.Join(root, "pids.events.local"), true)
	}
	return composeTaskSample{
		taskMetric(filepath.Join(root, "pids.max"), false),
		taskMetric(filepath.Join(root, "pids.peak"), false),
		taskMetric(filepath.Join(root, "pids.events"), true),
		local,
	}
}

func taskDelta(before, after string) string {
	old, oldErr := strconv.ParseUint(before, 10, 64)
	now, nowErr := strconv.ParseUint(after, 10, 64)
	if oldErr != nil || nowErr != nil || now < old {
		return "unknown"
	}
	return strconv.FormatUint(now-old, 10)
}

func (s composeTaskSample) diagnostic(before composeTaskSample) string {
	// An aggregate event or a peak at the cap alone cannot identify the
	// limiting cgroup. No ancestor counters are visible in this namespace.
	source := "unknown"
	delta := taskDelta(before.events, s.events)
	local := taskDelta(before.local, s.local)
	if local != "unknown" && local != "0" && delta != "unknown" && delta != "0" &&
		s.limit == before.limit && s.limit != "unknown" && s.limit != "max" && s.peak == s.limit {
		source = "local"
	}
	return fmt.Sprintf("\nchecker process capacity: pids.max=%s pids.peak=%s pids.events.max=%s delta=%s pids.events.local.max=%s local_delta=%s source=%s\n", s.limit, s.peak, s.events, delta, s.local, local, source)
}
