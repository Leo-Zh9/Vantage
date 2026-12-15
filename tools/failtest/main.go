// Command failtest proves an app keeps serving while its Vantage collector
// fails. It runs two things:
//
//	failtest fault -listen :18091 -to http://127.0.0.1:18090 -control :18092
//	    a proxy in front of the collector whose behaviour is switched at
//	    runtime (POST /mode?m=pass|refuse|hang|slow to the control port):
//	    pass forwards, refuse closes the listener, hang accepts and never
//	    answers, slow waits 5 s before forwarding.
//
//	failtest load -url http://127.0.0.1:8000 -paths /a,/b -rate 100 -for 60s
//	    open-loop load at a constant rate. Latency is timed from when each
//	    request was due, not when it was sent, so a stalled app can't hide
//	    behind a slowed-down load generator. Prints one JSON summary line.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: failtest fault|load [flags]")
	}
	switch os.Args[1] {
	case "fault":
		fault(os.Args[2:])
	case "load":
		load(os.Args[2:])
	default:
		log.Fatalf("unknown command %q", os.Args[1])
	}
}

func fault(args []string) {
	fs := flag.NewFlagSet("fault", flag.ExitOnError)
	listen := fs.String("listen", "127.0.0.1:18091", "")
	to := fs.String("to", "http://127.0.0.1:18090", "")
	control := fs.String("control", "127.0.0.1:18092", "")
	_ = fs.Parse(args)
	target, _ := url.Parse(*to)
	rp := httputil.NewSingleHostReverseProxy(target)
	var mode atomic.Value
	mode.Store("pass")
	var mu sync.Mutex
	var ln net.Listener
	var srv *http.Server
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load().(string) {
		case "hang":
			<-r.Context().Done() // never answer; the client must give up
			return
		case "slow":
			select {
			case <-time.After(5 * time.Second):
			case <-r.Context().Done():
				return
			}
		}
		rp.ServeHTTP(w, r)
	})
	up := func() {
		mu.Lock()
		defer mu.Unlock()
		if ln != nil {
			return
		}
		l, err := net.Listen("tcp", *listen)
		if err != nil {
			log.Fatal(err)
		}
		ln = l
		srv = &http.Server{Handler: handler}
		go func() { _ = srv.Serve(l) }()
	}
	down := func() {
		mu.Lock()
		defer mu.Unlock()
		if ln == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = srv.Close()
		ln = nil
	}
	up()
	http.HandleFunc("/mode", func(w http.ResponseWriter, r *http.Request) {
		m := r.URL.Query().Get("m")
		switch m {
		case "refuse":
			down()
		case "pass", "hang", "slow":
			up()
		default:
			http.Error(w, "m must be pass, refuse, hang or slow", 400)
			return
		}
		mode.Store(m)
		_, _ = fmt.Fprintln(w, m)
	})
	log.Printf("fault proxy %s -> %s, control %s", *listen, *to, *control)
	log.Fatal(http.ListenAndServe(*control, nil))
}

func load(args []string) {
	fs := flag.NewFlagSet("load", flag.ExitOnError)
	base := fs.String("url", "http://127.0.0.1:8000", "")
	paths := fs.String("paths", "/", "comma-separated paths, used in turn")
	rate := fs.Int("rate", 100, "requests per second")
	dur := fs.Duration("for", 60*time.Second, "")
	label := fs.String("label", "", "phase name in the output")
	_ = fs.Parse(args)
	ps := strings.Split(*paths, ",")
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 512}}
	interval := time.Second / time.Duration(*rate)
	n := int(*dur / interval)
	start := time.Now()
	lat := make([]float64, n)
	var errs, non2xx atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		due := start.Add(time.Duration(i) * interval)
		time.Sleep(time.Until(due))
		wg.Add(1)
		go func(i int, due time.Time) {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, *base+ps[i%len(ps)], nil)
			req.Header.Set("User-Agent", "Mozilla/5.0 failtest")
			req.Header.Set("X-Real-IP", fmt.Sprintf("10.9.%d.%d", (i/250)%250, i%250))
			resp, err := client.Do(req)
			if err != nil {
				errs.Add(1)
				lat[i] = -1
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode >= 400 {
				non2xx.Add(1)
			}
			lat[i] = float64(time.Since(due).Microseconds()) / 1000
		}(i, due)
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	ok := make([]float64, 0, n)
	for _, v := range lat {
		if v >= 0 {
			ok = append(ok, v)
		}
	}
	sort.Float64s(ok)
	q := func(p float64) float64 {
		if len(ok) == 0 {
			return 0
		}
		return ok[int(p*float64(len(ok)-1))]
	}
	out, _ := json.Marshal(map[string]any{
		"phase": *label, "sent": n, "achieved_rps": float64(n) / elapsed, "transport_errors": errs.Load(),
		"http_errors": non2xx.Load(), "p50_ms": q(.5), "p95_ms": q(.95), "p99_ms": q(.99), "max_ms": q(1),
	})
	fmt.Println(string(out))
}
