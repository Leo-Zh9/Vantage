package analytics

import "testing"

func TestCollapseIDs(t *testing.T) {
	for in, want := range map[string]string{
		"/":                   "/",
		"/about":              "/about",
		"/api/rfps/42/status": "/api/rfps/:id/status",
		"/api/rfps/3f9c2a1e-7b4d-4c8e-9a1f-0b2c3d4e5f60": "/api/rfps/:id",
		"/content/9f86d081884c7d659a2feaa0c55ad015":      "/content/:id",
		"/api/messages/AAMkAGI2TG93AAA-q3lYZ1Zwd0FBQUE=": "/api/messages/:id",
		"/_next/static/chunks/1v5dg41h6w8xq.css":         "/_next/static/chunks/1v5dg41h6w8xq.css",
		"/blog/2026":                                     "/blog/:id",
		"/v2/users":                                      "/v2/users",
		"/sprint-3":                                      "/sprint-3",
	} {
		if got := CollapseIDs(in); got != want {
			t.Errorf("CollapseIDs(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCollapseAfterRapidShapes(t *testing.T) {
	prefixes := []string{"/api/links/", "/api/rfps/by-message/"}
	for in, want := range map[string]string{
		// a signed link: b64(payload).b64(mac) then the customer's file name
		"/api/links/eyJyIjoiM2Y5YyIsImUiOjE3OTd9.q3lYZ1Zwd0FBQUE_x-Y/Acme%20Census%202027.xlsx": "/api/links/:rest",
		"/api/rfps/by-message/<CAF7x+abc@mail.broker.com>":                                      "/api/rfps/by-message/:rest",
		"/api/links/":  "/api/links/",
		"/api/rfps/42": "/api/rfps/42",
		"/portal/":     "/portal/",
	} {
		if got := CollapseAfter(in, prefixes); got != want {
			t.Errorf("CollapseAfter(%q) = %q, want %q", in, got, want)
		}
	}
}
