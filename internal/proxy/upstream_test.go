package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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

func TestRedirectToOriginHostIsPointedBackAtPublicHost(t *testing.T) {
	var origin *httptest.Server
	origin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/portal": // what Starlette's redirect_slashes does: absolute, built from Host
			http.Redirect(w, r, "http://"+r.Host+"/portal/?x=1", http.StatusTemporaryRedirect)
		case "/port":
			http.Redirect(w, r, "https://"+strings.ToUpper(r.Host)+":443/x", http.StatusFound)
		case "/away":
			http.Redirect(w, r, "https://auth.example.com/login", http.StatusFound)
		}
	}))
	defer origin.Close()
	target, _ := url.Parse(origin.URL)
	front := httptest.NewServer(New(target, &capture{}))
	defer front.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	req, _ := http.NewRequest(http.MethodGet, front.URL+"/portal", nil)
	req.Host = "web-production.example.app"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got := resp.Header.Get("Location"); got != "http://web-production.example.app/portal/?x=1" {
		t.Errorf("Location = %q, want the public host", got)
	}

	// httptest origins have a port, so build the default-port case by hand.
	resp2 := &http.Response{Header: http.Header{"Location": {"https://RAPID-ORIGIN.up.railway.app:443/x"}},
		Request: &http.Request{Header: http.Header{"X-Forwarded-Host": {"web-production.example.app"}}}}
	rewriteLocation(resp2, "rapid-origin.up.railway.app")
	if got := resp2.Header.Get("Location"); got != "https://web-production.example.app/x" {
		t.Errorf("default port / case: Location = %q", got)
	}

	req, _ = http.NewRequest(http.MethodGet, front.URL+"/away", nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got := resp.Header.Get("Location"); got != "https://auth.example.com/login" {
		t.Errorf("a redirect to another host was changed: %q", got)
	}
}

func TestForwardedProtoKeptOnlyBehindTrustedEdge(t *testing.T) {
	var got string
	origin := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Forwarded-Proto")
	}))
	defer origin.Close()
	target, _ := url.Parse(origin.URL)
	for _, c := range []struct {
		opts []Option
		want string
	}{{nil, "http"}, {[]Option{WithIPHeader("X-Real-IP")}, "https"}} {
		front := httptest.NewServer(New(target, &capture{}, c.opts...))
		req, _ := http.NewRequest(http.MethodGet, front.URL+"/", nil)
		req.Header.Set("X-Forwarded-Proto", "https")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		front.Close()
		if got != c.want {
			t.Errorf("trusted edge=%v: origin saw X-Forwarded-Proto %q, want %q", c.opts != nil, got, c.want)
		}
	}
}
