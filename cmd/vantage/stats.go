package main

import (
	"bufio"
	"encoding/json"
	"log"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Leo-Zh9/vantage/internal/analytics"
)

// statsLine is one sample of how the process is doing, logged as JSON so it
// can be pulled out of the platform's logs and graphed later.
type statsLine struct {
	Unix          int64   `json:"unix"`
	StartedUnix   int64   `json:"started_unix"`
	UptimeSec     int64   `json:"uptime_s"`
	Requests      uint64  `json:"requests"`
	PageViews     uint64  `json:"page_views"`
	Dropped       uint64  `json:"dropped"`
	HeapAlloc     uint64  `json:"heap_alloc"`
	HeapSys       uint64  `json:"heap_sys"`
	RSS           uint64  `json:"rss"` // 0 where /proc is missing
	CPUUserSec    float64 `json:"cpu_user_s"`
	CPUSysSec     float64 `json:"cpu_sys_s"`
	Goroutines    int     `json:"goroutines"`
	SketchBytes   int     `json:"sketch_bytes"`
	ExactBytes    int     `json:"exact_bytes,omitempty"`
	SandboxBytes  int     `json:"sandbox_bytes,omitempty"`
	Visitors      uint64  `json:"visitors"`
	VisitorsExact uint64  `json:"visitors_exact,omitempty"`
	Humans        uint64  `json:"humans"`
	HumansExact   uint64  `json:"humans_exact,omitempty"`
	PathsExact    int     `json:"paths_exact,omitempty"`
	TopOverMax    uint64  `json:"top_paths_max_overcount,omitempty"`
}

func logStats(every time.Duration, e *analytics.Engine, sb *analytics.Sandbox, stop <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			b, _ := json.Marshal(sample(e, sb))
			log.Printf("vantage-stats %s", b)
		}
	}
}

func sample(e *analytics.Engine, sb *analytics.Sandbox) statsLine {
	snap := e.Snapshot()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	user, sys := cpuSeconds()
	l := statsLine{
		Unix:        time.Now().Unix(),
		StartedUnix: snap.StartedUnix,
		UptimeSec:   int64(snap.UptimeSeconds),
		Requests:    snap.TotalRequests,
		PageViews:   snap.PageViews,
		Dropped:     snap.Dropped,
		HeapAlloc:   ms.HeapAlloc,
		HeapSys:     ms.HeapSys,
		RSS:         rss(),
		CPUUserSec:  user,
		CPUSysSec:   sys,
		Goroutines:  runtime.NumGoroutine(),
		SketchBytes: snap.MemoryBytes,
		Visitors:    snap.UniqueVisitors,
		Humans:      snap.HumanVisitors,
	}
	if x := snap.Exact; x != nil {
		l.ExactBytes = x.ExactBytes
		l.VisitorsExact = x.UniqueVisitors
		l.HumansExact = x.HumanVisitors
		l.PathsExact = x.DistinctPaths
		l.TopOverMax = x.TopPathsMaxOver
	}
	if sb != nil {
		v := sb.View()
		l.SandboxBytes = v.SketchBytes + v.ExactBytes
	}
	return l
}

// rss reads the resident set size from /proc (Linux). Elsewhere it returns 0.
func rss() uint64 {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "VmRSS:"); ok {
			kb, _ := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64)
			return kb * 1024
		}
	}
	return 0
}
