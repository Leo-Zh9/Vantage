package analytics

import (
	"math/rand/v2"
	"strconv"
	"sync"
	"time"
)

// Sandbox is a second, separate set of sketches that visitors to the live page
// can fill with simulated traffic, to watch an estimate drift from the exact
// count as it grows. It never touches the real Engine and never makes a
// network request: a burst is generated in memory. Its exact set is capped so
// the toy cannot take over the process's memory; at the cap it starts over.
type Sandbox struct {
	mu     sync.Mutex
	rng    *rand.Rand
	hll    *HyperLogLog
	pages  *TopK
	exact  map[uint32]struct{}
	exactP map[string]uint64
	recent []uint32 // visitors who may come back in a later burst
	reqs   uint64
	resets int

	perIP    time.Duration
	perMin   int
	lastByIP map[string]time.Time
	accepted []time.Time // accepted bursts in the last minute
}

// Sandbox limits.
const (
	SandboxCap        = 100_000 // distinct simulated visitors before it starts over
	SandboxBurst      = 2_000   // simulated requests per burst
	sandboxNewShare   = 0.6     // share of a burst's requests from never-seen visitors
	sandboxRecentKeep = 4096
)

// sandboxPages is the made-up site the simulated visitors browse. Popularity
// falls off with rank (Zipf), like real sites.
var sandboxPages = []string{
	"/", "/blog", "/about", "/projects", "/blog/sketches", "/blog/hyperloglog",
	"/blog/count-min", "/contact", "/projects/vantage", "/projects/other",
	"/blog/go-proxies", "/blog/rate-limits", "/now", "/uses", "/blog/archive",
	"/talks", "/blog/notes", "/reading", "/blog/2026", "/colophon",
}

// NewSandbox returns a sandbox allowing one burst per client every perIP and
// at most perMin bursts a minute in total.
func NewSandbox(perIP time.Duration, perMin int, seed uint64) *Sandbox {
	s := &Sandbox{
		rng:      rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		perIP:    perIP,
		perMin:   perMin,
		lastByIP: make(map[string]time.Time),
	}
	s.reset()
	return s
}

func (s *Sandbox) reset() {
	s.hll = NewHyperLogLog(14)
	s.pages = NewTopK(10, 0.002, 0.001)
	s.exact = make(map[uint32]struct{})
	s.exactP = make(map[string]uint64)
	s.recent = s.recent[:0]
	s.reqs = 0
}

// Burst adds one burst of simulated traffic for the client ip. It returns
// false and how long to wait when the client or the whole page is over its
// limit.
func (s *Sandbox) Burst(ip string, now time.Time) (bool, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for k, t := range s.lastByIP {
		if now.Sub(t) >= s.perIP {
			delete(s.lastByIP, k)
		}
	}
	if t, ok := s.lastByIP[ip]; ok {
		return false, s.perIP - now.Sub(t)
	}
	cut := 0
	for cut < len(s.accepted) && now.Sub(s.accepted[cut]) >= time.Minute {
		cut++
	}
	s.accepted = s.accepted[cut:]
	if len(s.accepted) >= s.perMin {
		return false, time.Minute - now.Sub(s.accepted[0])
	}
	s.lastByIP[ip] = now
	s.accepted = append(s.accepted, now)

	if len(s.exact) >= SandboxCap {
		s.reset()
		s.resets++
	}
	zipf := rand.NewZipf(s.rng, 1.2, 1, uint64(len(sandboxPages)-1))
	var buf [10]byte
	for i := 0; i < SandboxBurst; i++ {
		var id uint32
		if len(s.recent) == 0 || s.rng.Float64() < sandboxNewShare {
			id = s.rng.Uint32()
			if len(s.recent) < sandboxRecentKeep {
				s.recent = append(s.recent, id)
			} else {
				s.recent[s.rng.IntN(sandboxRecentKeep)] = id
			}
		} else {
			id = s.recent[s.rng.IntN(len(s.recent))]
		}
		s.hll.Add(string(strconv.AppendUint(buf[:0], uint64(id), 10)))
		s.exact[id] = struct{}{}
		p := sandboxPages[zipf.Uint64()]
		s.pages.Add(p)
		s.exactP[p]++
		s.reqs++
	}
	return true, 0
}

// SandboxView is what the live page shows of the sandbox.
type SandboxView struct {
	Requests       uint64     `json:"requests"`
	SketchVisitors uint64     `json:"sketch_visitors"`
	ExactVisitors  uint64     `json:"exact_visitors"`
	ErrorPct       float64    `json:"error_pct"`
	TopPages       []PageDiff `json:"top_pages"`
	SketchBytes    int        `json:"sketch_bytes"` // the visitor HyperLogLog
	ExactBytes     int        `json:"exact_bytes"`  // the exact visitor set, estimated
	Cap            int        `json:"cap"`
	Resets         int        `json:"resets"`
}

// View returns the sandbox's current numbers.
func (s *Sandbox) View() SandboxView {
	s.mu.Lock()
	defer s.mu.Unlock()
	est := uint64(s.hll.Estimate() + 0.5)
	exact := uint64(len(s.exact))
	v := SandboxView{
		Requests:       s.reqs,
		SketchVisitors: est,
		ExactVisitors:  exact,
		ErrorPct:       errPct(est, exact),
		SketchBytes:    s.hll.SizeBytes(),
		ExactBytes:     len(s.exact) * (4 + uint32SetEntryBytes),
		Cap:            SandboxCap,
		Resets:         s.resets,
	}
	for _, kc := range s.pages.Top() {
		v.TopPages = append(v.TopPages, PageDiff{Key: kc.Key, Sketch: kc.Count, Exact: s.exactP[kc.Key]})
	}
	return v
}
