package analytics

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func heapNow() uint64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

// TestExactMemoryEstimate checks the per-entry constants in exact.go against
// the heap the maps really take, so the memory reported for exact counting is
// measured rather than made up. Back-to-back measurements in one heap disagree
// with each other (freed growth tables land in the wrong delta), so each map
// type is measured in a fresh child process.
func TestExactMemoryEstimate(t *testing.T) {
	if kind := os.Getenv("VANTAGE_MAPCOST"); kind != "" {
		fmt.Printf("MAPCOST %.2f\n", mapCost(kind))
		return
	}
	for _, c := range []struct {
		kind     string
		perEntry int
	}{
		{"set", stringSetEntryBytes},
		{"count", stringCountEntryBytes},
		{"uint32", 4 + uint32SetEntryBytes},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestExactMemoryEstimate$")
		cmd.Env = append(os.Environ(), "VANTAGE_MAPCOST="+c.kind)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: child: %v", c.kind, err)
		}
		var measured float64
		i := strings.Index(string(out), "MAPCOST ")
		if i < 0 {
			t.Fatalf("%s: no measurement in %q", c.kind, out)
		}
		_, _ = fmt.Sscanf(string(out[i:]), "MAPCOST %f", &measured)
		t.Logf("%s: %.1f B/entry measured, %d estimated", c.kind, measured, c.perEntry)
		if r := float64(c.perEntry) / measured; r < 0.7 || r > 1.3 {
			t.Errorf("%s: estimate %d B/entry, measured %.1f; update the constant", c.kind, c.perEntry, measured)
		}
	}
}

func mapCost(kind string) float64 {
	const n = 200_000
	ips := make([]string, n) // keys exist up front, so only map memory is measured
	for i := range ips {
		ips[i] = fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255)
	}
	before := heapNow()
	var m any
	switch kind {
	case "set":
		x := newExactCounts()
		for _, ip := range ips {
			x.addVisitor(ip)
		}
		m = x
	case "count":
		c := make(map[string]uint64)
		for _, ip := range ips {
			c[ip]++
		}
		m = c
	case "uint32":
		u := make(map[uint32]struct{})
		for i := uint32(0); i < n; i++ {
			u[i*2654435761] = struct{}{}
		}
		m = u
	}
	after := heapNow()
	runtime.KeepAlive(m)
	runtime.KeepAlive(ips)
	return float64(after-before) / n
}

func TestEngineExactMatchesAndPublicPagesAre2xx(t *testing.T) {
	e := NewEngine(1 << 15)
	e.EnableExact()
	go e.Run()
	defer e.Stop()

	const browser = "Mozilla/5.0 (Macintosh) Safari/605.1.15"
	for i := 0; i < 3000; i++ {
		e.Observe(Event{IP: fmt.Sprintf("192.0.2.%d", i%200), Method: "GET", Path: "/", UserAgent: browser, Status: 200})
	}
	e.Observe(Event{IP: "198.51.100.1", Method: "GET", Path: "/made-up-text-here/", UserAgent: browser, Status: 308})
	e.Observe(Event{IP: "198.51.100.2", Method: "GET", Path: "/" + string(make([]byte, 80)), UserAgent: browser, Status: 200})
	e.Observe(Event{IP: "198.51.100.3", Method: "GET", Path: "/", UserAgent: "curl/8.0", Status: 200})
	waitFor(t, func() bool { s := e.Snapshot(); return s.TotalRequests == 3003 && s.Exact != nil })

	s := e.Snapshot()
	x := s.Exact
	if x.UniqueVisitors != 203 || x.HumanVisitors != 202 {
		t.Errorf("exact visitors=%d humans=%d, want 203 and 202", x.UniqueVisitors, x.HumanVisitors)
	}
	if len(s.TopPagesOK) != 1 || s.TopPagesOK[0].Key != "/" {
		t.Errorf("public pages = %+v, want only / (no 3xx, no long paths)", s.TopPagesOK)
	}
	if len(x.TopPages) != 1 || x.TopPages[0].Exact != 3000 {
		t.Errorf("exact top pages = %+v, want / with 3000", x.TopPages)
	}
	if x.ExactBytes <= 0 || x.ExactBytesPerVisit <= stringSetEntryBytes {
		t.Errorf("exact bytes=%d per visitor=%.1f", x.ExactBytes, x.ExactBytesPerVisit)
	}
}

func TestTopKSizeCountsKeys(t *testing.T) {
	k := NewTopK(10, 0.002, 0.001)
	empty := k.SizeBytes()
	k.Add("/a-fairly-long-path-name")
	if k.SizeBytes() <= empty {
		t.Errorf("SizeBytes did not grow with a stored key: %d -> %d", empty, k.SizeBytes())
	}
}

// TestHyperLogLogErrorSpread runs seeded trials and reports the spread of the
// relative error, which is what ACCURACY.md quotes. The full run (100 trials
// at 10k, 100k and 1M) takes a while, so it needs VANTAGE_ACCURACY=1; the
// default run is a smaller smoke check.
func TestHyperLogLogErrorSpread(t *testing.T) {
	sizes, trials := []int{10_000}, 10
	if os.Getenv("VANTAGE_ACCURACY") == "1" {
		sizes, trials = []int{10_000, 100_000, 1_000_000}, 100
	}
	for _, n := range sizes {
		errs := make([]float64, trials)
		for tr := 0; tr < trials; tr++ {
			h := NewHyperLogLog(14)
			for i := 0; i < n; i++ {
				h.Add(fmt.Sprintf("t%d-v%d", tr, i))
			}
			errs[tr] = (h.Estimate() - float64(n)) / float64(n) * 100
		}
		var sum, sq float64
		abs := make([]float64, trials)
		for i, e := range errs {
			sum += e
			sq += e * e
			abs[i] = math.Abs(e)
		}
		sort.Float64s(abs)
		mean := sum / float64(trials)
		rms := math.Sqrt(sq / float64(trials))
		p95 := abs[int(math.Ceil(0.95*float64(trials)))-1]
		t.Logf("n=%d trials=%d mean=%+.3f%% rms=%.3f%% p95|err|=%.3f%% max|err|=%.3f%%", n, trials, mean, rms, p95, abs[trials-1])
		if rms > 1.5 {
			t.Errorf("n=%d: rms error %.2f%% is far above the 0.81%% standard error", n, rms)
		}
	}
}

func TestExactStopsAtCap(t *testing.T) {
	x := newExactCounts()
	for i := 0; i < exactMaxEntries+10; i++ {
		x.addCount(x.paths, fmt.Sprintf("/p%d", i))
	}
	if len(x.paths) != exactMaxEntries || !x.capped {
		t.Errorf("paths=%d capped=%v, want %d and capped", len(x.paths), x.capped, exactMaxEntries)
	}
}
