package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Leo-Zh9/vantage/internal/analytics"
	"github.com/Leo-Zh9/vantage/internal/proxy"
)

type sink struct{ events []analytics.Event }

func (s *sink) Observe(e analytics.Event) { s.events = append(s.events, e) }

func TestIngestAuthLimitsAndPathRules(t *testing.T) {
	s := &sink{}
	px := proxy.New(nil, s, proxy.WithPathCollapse([]string{"/api/links/"}), proxy.WithPathIDs())
	h := Ingest(s, "0123456789abcdef", px.RecordedPath)
	post := func(auth, body string) int {
		req := httptest.NewRequest(http.MethodPost, IngestPath, strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := post("", `[]`); c != http.StatusUnauthorized {
		t.Errorf("no token: %d", c)
	}
	if c := post("Bearer wrong", `[]`); c != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", c)
	}
	const auth = "Bearer 0123456789abcdef"
	if c := post(auth, `{not json`); c != http.StatusBadRequest {
		t.Errorf("bad json: %d", c)
	}
	if c := post(auth, "["+strings.Repeat(`{"path":"/"},`, 600)+`{"path":"/"}]`); c != http.StatusRequestEntityTooLarge {
		t.Errorf("601 events: %d", c)
	}
	if c := post(auth, `[{"path":"/`+strings.Repeat("a", 300<<10)+`"}]`); c != http.StatusRequestEntityTooLarge {
		t.Errorf("300 KB body: %d", c)
	}
	s.events = nil
	body := `[{"ip":"203.0.113.5","method":"GET","host":"www.example.com","path":"/rfps/42?token=secret","ua":"Mozilla/5.0","status":200,"ms":12.5,"bytes":900},
	          {"ip":"203.0.113.5","method":"GET","host":"www.example.com","path":"/api/links/eyJ.abc/Acme%20Census.xlsx","status":200}]`
	if c := post(auth, body); c != http.StatusNoContent {
		t.Fatalf("good batch: %d", c)
	}
	if len(s.events) != 2 || s.events[0].Path != "/rfps/:id" || s.events[1].Path != "/api/links/:rest" {
		t.Fatalf("events = %+v", s.events)
	}
	if s.events[0].Latency.Milliseconds() != 12 || s.events[0].Host != "www.example.com" {
		t.Errorf("event fields: %+v", s.events[0])
	}
}

func TestCollectorModeServesNothingElse(t *testing.T) {
	s := &sink{}
	px := proxy.New(nil, s, proxy.WithInternal(IngestPath, Ingest(s, "0123456789abcdef", func(p string) string { return p })))
	srv := httptest.NewServer(px)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/anything")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || len(s.events) != 0 {
		t.Errorf("status %d, events %d; want 404 and nothing recorded", resp.StatusCode, len(s.events))
	}
}

func TestIngestWithoutTokenOnlyWhenEmpty(t *testing.T) {
	s := &sink{}
	h := Ingest(s, "", func(p string) string { return p })
	req := httptest.NewRequest(http.MethodPost, IngestPath, strings.NewReader(`[{"path":"/a"}]`))
	req.Header.Set("Authorization", "Bearer anything")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || len(s.events) != 1 {
		t.Errorf("private collector: %d, %d events", rec.Code, len(s.events))
	}
}
