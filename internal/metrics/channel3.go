package metrics

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

type lookupOutcome struct {
	platform string
	status   int
	code     string
}

// ObserveChannel3 records the upstream status, outcome and duration of one lookup.
func (m *Metrics) ObserveChannel3(status int, code string, elapsed time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	recordLookup(m.channel3, lookupOutcome{status: status, code: code}, elapsed)
}

// ObserveUnwrangle records one provider lookup by retailer platform.
func (m *Metrics) ObserveUnwrangle(platform string, status int, code string, elapsed time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	recordLookup(m.unwrangle, lookupOutcome{platform: platform, status: status, code: code}, elapsed)
}

func recordLookup(metrics map[lookupOutcome]*histogram, key lookupOutcome, elapsed time.Duration) {
	h := metrics[key]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(durationBuckets))}
		metrics[key] = h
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

// writeLookups runs under the registry lock.
func writeLookups(w io.Writer, metric, help string, outcomes map[lookupOutcome]*histogram) {
	fmt.Fprintln(w, "# HELP "+metric+" "+help)
	fmt.Fprintln(w, "# TYPE "+metric+" histogram")
	keys := make([]lookupOutcome, 0, len(outcomes))
	for key := range outcomes {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b lookupOutcome) int {
		if a.platform != b.platform {
			return strings.Compare(a.platform, b.platform)
		}
		if a.status != b.status {
			return a.status - b.status
		}
		return strings.Compare(a.code, b.code)
	})
	for _, key := range keys {
		h := outcomes[key]
		labels := fmt.Sprintf("status=%q,code=%q", strconv.Itoa(key.status), key.code)
		if key.platform != "" {
			labels = fmt.Sprintf("platform=%q,%s", key.platform, labels)
		}
		for i, upper := range durationBuckets {
			fmt.Fprintf(w, "%s_bucket{%s,le=%q} %d\n", metric, labels, trimFloat(upper), h.counts[i])
		}
		fmt.Fprintf(w, "%s_bucket{%s,le=\"+Inf\"} %d\n", metric, labels, h.count)
		fmt.Fprintf(w, "%s_sum{%s} %g\n", metric, labels, h.sum)
		fmt.Fprintf(w, "%s_count{%s} %d\n", metric, labels, h.count)
	}
}
