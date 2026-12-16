package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Leo-Zh9/vantage/internal/analytics"
	"github.com/Leo-Zh9/vantage/internal/proxy"
)

func TestHitBeacon(t *testing.T) {
	s := &sink{}
	var px *proxy.Proxy
	px = proxy.New(nil, s, proxy.WithIPHeader("X-Real-IP"),
		proxy.WithInternal(HitPath, Hit(s, []string{"www.example.com"}, func(p string) string { return px.RecordedPath(p) })))
	srv := httptest.NewServer(px)
	defer srv.Close()
	send := func(origin, ip, body string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+HitPath, strings.NewReader(body))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		req.Header.Set("X-Real-IP", ip)
		req.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if c := send("https://evil.example", "203.0.113.1", `{"p":"/"}`); c != http.StatusForbidden {
		t.Errorf("foreign origin: %d", c)
	}
	if c := send("", "203.0.113.1", `{"p":"/"}`); c != http.StatusForbidden {
		t.Errorf("no origin: %d", c)
	}
	if c := send("https://www.example.com", "203.0.113.1", `{"p":"no-slash"}`); c != http.StatusBadRequest {
		t.Errorf("bad path: %d", c)
	}
	if c := send("https://www.example.com", "203.0.113.1", `{"p":"/work?utm=x#top","r":"https://news.ycombinator.com/"}`); c != http.StatusNoContent {
		t.Fatalf("good beacon: %d", c)
	}
	ev := s.events[len(s.events)-1]
	if ev.Path != "/work" || ev.Host != "www.example.com" || ev.IP != "203.0.113.1" || ev.Status != 200 {
		t.Errorf("event = %+v", ev)
	}
	got := 0
	for i := 0; i < 40; i++ {
		if send("https://www.example.com", "198.51.100.7", `{"p":"/"}`) == http.StatusNoContent {
			got++
		}
	}
	if got != hitsPerMinute {
		t.Errorf("one IP got %d beacons through in a burst, want %d", got, hitsPerMinute)
	}
}

func TestPublicPathsFilterTheLivePage(t *testing.T) {
	snap := analytics.Snapshot{TopPagesOK: []analytics.KeyCount{{Key: "/", Count: 5}, {Key: "/hacked-text", Count: 9}, {Key: "/work/projects", Count: 2}}}
	v := buildLive(snap, nil, LiveOptions{PublicPaths: []string{"/", "/work*"}})
	if len(v.TopPages) != 2 || v.TopPages[0].Key != "/" || v.TopPages[1].Key != "/work/projects" {
		t.Errorf("top pages = %+v", v.TopPages)
	}
}
