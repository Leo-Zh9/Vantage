package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Leo-Zh9/vantage/internal/analytics"
	"github.com/Leo-Zh9/vantage/internal/proxy"
)

// TestLiveJSONIsAggregateOnly drives real requests with recognisable IPs, user
// agents and referrers through the proxy and checks none of them reach the
// public JSON.
func TestLiveJSONIsAggregateOnly(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)

	e := analytics.NewEngine(1024)
	e.EnableExact()
	go e.Run()
	defer e.Stop()
	sb := analytics.NewSandbox(5*time.Second, 20, 1)
	front := httptest.NewServer(proxy.New(target, e, proxy.WithIPHeader("X-Forwarded-For"),
		proxy.WithInternal(LiveJSONPath, LiveJSON(e, sb, LiveOptions{Site: "example.com"})),
		proxy.WithInternal(LiveBurstPath, LiveBurst(sb))))
	defer front.Close()

	for _, ip := range []string{"203.0.113.77", "198.51.100.88"} {
		req, _ := http.NewRequest(http.MethodGet, front.URL+"/about", nil)
		req.Header.Set("X-Forwarded-For", ip)
		req.Header.Set("User-Agent", "Mozilla/5.0 SecretBrowser/9")
		req.Header.Set("Referer", "https://private-referrer.example/x")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	deadline := time.Now().Add(3 * time.Second)
	for e.Snapshot().TotalRequests < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}

	burst := func(ip string) int {
		req, _ := http.NewRequest(http.MethodPost, front.URL+LiveBurstPath, nil)
		req.Header.Set("X-Forwarded-For", ip)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if c := burst("203.0.113.77"); c != 200 {
		t.Fatalf("first burst status %d", c)
	}
	if c := burst("203.0.113.77"); c != http.StatusTooManyRequests {
		t.Errorf("second burst within 5s status %d, want 429", c)
	}
	if resp, _ := http.Get(front.URL + LiveBurstPath); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET burst status %d, want 405", resp.StatusCode)
	}

	resp, err := http.Get(front.URL + LiveJSONPath)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	for _, leak := range []string{"203.0.113", "198.51.100", "SecretBrowser", "private-referrer"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("live.json leaks %q: %s", leak, raw)
		}
	}
	var v LiveView
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if v.Requests != 2 || v.Visitors.Exact == nil || *v.Visitors.Exact != 2 || v.Sandbox == nil || v.Sandbox.Requests != analytics.SandboxBurst {
		t.Errorf("unexpected view: %+v", v)
	}
	if e.Snapshot().TotalRequests != 2 {
		t.Errorf("the sandbox or polls reached the real engine: %d requests", e.Snapshot().TotalRequests)
	}
}
