package metrics

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

type channel3Outcome struct {
	status int
	code   string
}

// ObserveChannel3 records the upstream status, outcome and duration of one lookup.
func (m *Metrics) ObserveChannel3(status int, code string, elapsed time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := channel3Outcome{status: status, code: code}
	h := m.channel3[key]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(durationBuckets))}
		m.channel3[key] = h
	}
	d := elapsed.Seconds()
	h.count++
	h.sum += d
	for i, upper := range durationBuckets {
		if d <= upper {
			h.counts[i]++
		}
	}
}

// writeChannel3 runs under the registry lock.
func (m *Metrics) writeChannel3(w io.Writer) {
	const metric = "extract_channel3_lookup_duration_seconds"
	fmt.Fprintln(w, "# HELP "+metric+" Duration and count of Channel3 lookups by upstream HTTP status and failure code.")
	fmt.Fprintln(w, "# TYPE "+metric+" histogram")
	keys := make([]channel3Outcome, 0, len(m.channel3))
	for key := range m.channel3 {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b channel3Outcome) int {
		if a.status != b.status {
			return a.status - b.status
		}
		return strings.Compare(a.code, b.code)
	})
	for _, key := range keys {
		h := m.channel3[key]
		labels := fmt.Sprintf("status=%q,code=%q", strconv.Itoa(key.status), key.code)
		for i, upper := range durationBuckets {
			fmt.Fprintf(w, "%s_bucket{%s,le=%q} %d\n", metric, labels, trimFloat(upper), h.counts[i])
		}
		fmt.Fprintf(w, "%s_bucket{%s,le=\"+Inf\"} %d\n", metric, labels, h.count)
		fmt.Fprintf(w, "%s_sum{%s} %g\n", metric, labels, h.sum)
		fmt.Fprintf(w, "%s_count{%s} %d\n", metric, labels, h.count)
	}
}
