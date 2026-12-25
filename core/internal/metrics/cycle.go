package metrics

import (
	"strings"
	"sync"
	"time"
)

var cycleDurationBuckets = []float64{1, 5, 15, 60, 300, 900, 1800, 3600, 7200, 21600}

type Cycle struct {
	mu       sync.Mutex
	duration *histogram
	overruns uint64
}

func (c *Cycle) Observe(d time.Duration, overran bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.duration == nil {
		c.duration = newHistogram(cycleDurationBuckets)
	}
	c.duration.observe(d.Seconds())
	if overran {
		c.overruns++
	}
}

func (c *Cycle) Render() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.duration == nil {
		return ""
	}

	var b strings.Builder
	writeHistogramFamily(&b, namePrefix+"cycle_duration_seconds",
		"How long a cycle that visited at least one backup set took, in seconds.",
		[]histogramSample{{hist: c.duration}})

	name := namePrefix + "cycle_overrun_total"
	writeHelp(&b, name, "Scheduled cycles that took longer than the poll_interval of the shortest-interval backup set they visited.")
	writeType(&b, name, "counter")
	b.WriteString(name + " " + formatFloat(float64(c.overruns)) + "\n")

	return b.String()
}
