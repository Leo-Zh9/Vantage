package analytics

// Exact counting is the conventional way to answer the same questions as the
// sketches: keep every key in a map. With -exact it runs beside the sketches
// on the same events, so their error and their memory can be compared on real
// traffic. Its memory grows with the number of distinct keys; that growth is
// the thing the sketches exist to avoid.

// Per-entry heap cost of Go maps beyond the key bytes themselves, measured by
// TestExactMemoryEstimate on 64-bit Go. They are estimates: the real cost moves
// with the map's load factor (35 B per entry right after a growth step, up to
// about 55 B just before one, for string keys), so the test holds the estimate
// to within 30% of the measured heap.
const (
	stringSetEntryBytes   = 40 // map[string]struct{}: string header + slot + control byte, amortised
	stringCountEntryBytes = 40 // map[string]uint64: the slot rounds to the same size
	uint32SetEntryBytes   = 10 // map[uint32]struct{}, plus the 4-byte key
)

// exactMaxEntries caps the exact maps so a flood of made-up paths can't run
// the process out of memory: about 25 MB. Past it the comparison stops
// growing and is marked capped.
const exactMaxEntries = 500_000

type exactCounts struct {
	visitors map[string]struct{}
	humans   map[string]struct{}
	paths    map[string]uint64
	pages    map[string]uint64 // human 2xx page views, same filter as Engine.okPages
	keyBytes int
	ipBytes  int // key bytes of the visitors set alone
	capped   bool
}

func (x *exactCounts) full() bool {
	if !x.capped && len(x.visitors)+len(x.humans)+len(x.paths)+len(x.pages) >= exactMaxEntries {
		x.capped = true
	}
	return x.capped
}

func newExactCounts() *exactCounts {
	return &exactCounts{
		visitors: make(map[string]struct{}),
		humans:   make(map[string]struct{}),
		paths:    make(map[string]uint64),
		pages:    make(map[string]uint64),
	}
}

func (x *exactCounts) addVisitor(ip string) {
	if x.full() {
		return
	}
	if _, ok := x.visitors[ip]; !ok {
		x.ipBytes += len(ip)
	}
	x.addSet(x.visitors, ip)
}

func (x *exactCounts) addSet(m map[string]struct{}, k string) {
	if x.full() {
		return
	}
	if _, ok := m[k]; !ok {
		m[k] = struct{}{}
		x.keyBytes += len(k)
	}
}

func (x *exactCounts) addCount(m map[string]uint64, k string) {
	if x.full() {
		return
	}
	if _, ok := m[k]; !ok {
		x.keyBytes += len(k)
	}
	m[k]++
}

// sizeBytes estimates the heap the exact maps hold.
func (x *exactCounts) sizeBytes() int {
	return x.keyBytes +
		(len(x.visitors)+len(x.humans))*stringSetEntryBytes +
		(len(x.paths)+len(x.pages))*stringCountEntryBytes
}

// ExactComparison sets the sketch answers beside exact ones over the same
// window: every event since the process started.
type ExactComparison struct {
	UniqueVisitors     uint64     `json:"unique_visitors"`
	HumanVisitors      uint64     `json:"human_visitors"`
	VisitorsErrorPct   float64    `json:"visitors_error_pct"` // (sketch - exact) / exact * 100
	HumansErrorPct     float64    `json:"humans_error_pct"`
	DistinctPaths      int        `json:"distinct_paths"`
	TopPages           []PageDiff `json:"top_pages"` // the sketch's top pages with their exact counts
	TopPathsMaxOver    uint64     `json:"top_paths_max_overcount"`
	ExactBytes         int        `json:"exact_memory_bytes"`
	ExactBytesPerVisit float64    `json:"exact_bytes_per_visitor"` // what one more distinct visitor costs an exact set
	VisitorSketchBytes int        `json:"visitor_sketch_bytes"`    // one HyperLogLog
	Capped             bool       `json:"capped"`                  // exact maps hit their cap; comparison frozen
}

// PageDiff is one page's count from the sketch and from the exact map.
type PageDiff struct {
	Key    string `json:"key"`
	Sketch uint64 `json:"sketch"`
	Exact  uint64 `json:"exact"`
}

func errPct(est, exact uint64) float64 {
	if exact == 0 {
		return 0
	}
	return (float64(est) - float64(exact)) / float64(exact) * 100
}
