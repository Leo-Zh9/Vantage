package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestUpstreamHeaderIsSetAndClientCopyReplaced(t *testing.T) {
	var got []string
	backend := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Values("X-Vercel-Protection-Bypass")
	}))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)
	front := httptest.NewServer(New(target, &capture{}, WithUpstreamHeader("x-vercel-protection-bypass", "secret")))
	defer front.Close()

	req, _ := http.NewRequest(http.MethodGet, front.URL+"/", nil)
	req.Header.Set("X-Vercel-Protection-Bypass", "forged")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(got) != 1 || got[0] != "secret" {
		t.Errorf("origin saw %q, want exactly [secret]", got)
	}
}

func TestCountedPageIsServedLocallyAndObserved(t *testing.T) {
	hits := 0
	backend := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)
	obs := &capture{}
	page := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "live") })
	var seenIP string
	internal := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seenIP = ClientIP(r) })
	front := httptest.NewServer(New(target, obs, WithIPHeader("X-Forwarded-For"),
		WithCountedPage("/_vantage/live", page), WithInternal("/_vantage/live.json", internal)))
	defer front.Close()

	resp, err := http.Get(front.URL + "/_vantage/live")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "live" || hits != 0 || len(obs.events) != 1 || obs.events[0].Status != 200 {
		t.Errorf("body=%q origin hits=%d events=%+v; want the local page, observed once", body, hits, obs.events)
	}

	req, _ := http.NewRequest(http.MethodGet, front.URL+"/_vantage/live.json", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if seenIP != "203.0.113.9" || len(obs.events) != 1 {
		t.Errorf("internal handler saw IP %q, events=%d; want 203.0.113.9 and no new event", seenIP, len(obs.events))
	}
}
