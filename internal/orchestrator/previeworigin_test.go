package orchestrator

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/pilldrops-oss/pilldrops/internal/proxy"
	"github.com/pilldrops-oss/pilldrops/internal/sandbox"
	"github.com/pilldrops-oss/pilldrops/internal/store"
)

// A browser attaches the terminal's cookie to a WebSocket opened by any other
// sandbox's page, so the cookie counts only on a request from its own origin.
func TestPlatformPortCookieIsRefusedFromAnotherOrigin(t *testing.T) {
	s, _ := revokeServer(t, sandbox.VisibilityOrg)
	const evil = "https://8080-sb2.pilldrops.app"
	for _, tc := range []struct {
		name, origin, fetchSite string
		port                    int
		token, want             bool
	}{
		{"terminal, another sandbox", evil, "", 7681, false, false},
		{"desktop, another sandbox", evil, "", 6080, false, false},
		{"terminal, another port of the same sandbox", "https://8080-sb1.pilldrops.app", "", 7681, false, false},
		{"terminal, sandboxed frame", "null", "", 7681, false, false},
		{"terminal, its own page", "https://7681-sb1.pilldrops.app", "", 7681, false, true},
		{"desktop, its own page", "https://6080-sb1.pilldrops.app", "", 6080, false, true},
		{"terminal, page load", "", "", 7681, false, true},
		{"terminal, token from the dashboard's or Drop's page", "https://drop.pilldrops.com", "", 7681, true, true},
		{"terminal, framed by another sandbox", "", "same-site", 7681, false, false},
		{"terminal, linked from another site", "", "cross-site", 7681, false, false},
		{"desktop, framed by another sandbox", "", "same-site", 6080, false, false},
		{"desktop, its own next page", "", "same-origin", 6080, false, true},
		{"terminal, typed address", "", "none", 7681, false, true},
		{"terminal, framed by the dashboard with a token", "", "cross-site", 7681, true, true},
	} {
		host := strconv.Itoa(tc.port) + "-sb1.pilldrops.app"
		for _, behindPortal := range []bool{false, true} {
			tok := s.previewToken(t.Context(), "sb1", tc.port)
			target := "https://" + host + "/ws"
			if tc.token {
				target += "?token=" + tok
			}
			r := httptest.NewRequest(http.MethodGet, target, nil)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.fetchSite != "" {
				r.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			}
			if !tc.token {
				r.AddCookie(&http.Cookie{Name: previewCookieName("sb1", tc.port), Value: tok})
			}
			if behindPortal {
				r.Host = "orchestrator.internal"
				r.Header.Set("X-Forwarded-Host", "edge.internal")
				r.Header.Set(proxy.PreviewHostHeader, host)
			}
			w := httptest.NewRecorder()
			if got := s.authorizePreview(w, r, "sb1", tc.port); got != tc.want {
				t.Errorf("%s (behind the portal: %v) = %v, want %v", tc.name, behindPortal, got, tc.want)
			}
			if !tc.want && w.Code != http.StatusForbidden {
				t.Errorf("%s = %d, want 403", tc.name, w.Code)
			}
		}
	}
}

// An app's port is reachable by its cookie too, and the browser template serves
// its remote control there. Only the sandbox's own pages may open its sockets.
func TestAppSocketCookieIsRefusedFromAnotherSandbox(t *testing.T) {
	s, st := revokeServer(t, sandbox.VisibilityOrg)
	s.sandboxDomain = "pilldrops.app"
	for _, rec := range []store.SandboxRecord{
		{ID: "sb1", Template: "browser", OrgID: "acme", State: "running", Visibility: sandbox.VisibilityOrg, Slug: "mine"},
		{ID: "sb2", Template: "base", OrgID: "evil", State: "running", Visibility: sandbox.VisibilityOrg, Slug: "theirs"},
	} {
		if err := st.SaveSandbox(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	s.domains.put("app.acme.test", hostRoute{id: "sb1", port: 3000, owned: true, exp: s.now().Add(time.Hour)})
	tok := s.previewToken(t.Context(), "sb1", 8000)
	for _, tc := range []struct {
		name, origin  string
		socket, token bool
		want          bool
	}{
		{"another sandbox", "https://8080-sb2.pilldrops.app", true, false, false},
		{"another sandbox's slug", "https://theirs.pilldrops.app", true, false, false},
		{"a sandboxed frame", "null", true, false, false},
		{"another site", "https://evil.example", true, false, false},
		{"its own page", "https://8000-sb1.pilldrops.app", true, false, true},
		{"its other port", "https://3000-sb1.pilldrops.app", true, false, true},
		{"its slug", "https://mine.pilldrops.app", true, false, true},
		{"its own domain", "https://app.acme.test", true, false, true},
		{"no browser", "", true, false, true},
		{"another sandbox with a token", "https://8080-sb2.pilldrops.app", true, true, true},
		{"a form posted by another site", "https://login.example", false, false, true},
	} {
		target := "https://8000-sb1.pilldrops.app/ws"
		if tc.token {
			target += "?token=" + tok
		}
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if tc.socket {
			r.Header.Set("Upgrade", "websocket")
		} else {
			r.Method = http.MethodPost
		}
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if !tc.token {
			r.AddCookie(&http.Cookie{Name: previewCookieName("sb1", 8000), Value: tok})
		}
		if got := s.authorizePreview(httptest.NewRecorder(), r, "sb1", 8000); got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Without a sandbox domain, or behind the portal, the visitor's own host is all
// that tells an app's page from another one.
func TestAppSocketCookieFollowsTheVisitorsHost(t *testing.T) {
	s, _ := revokeServer(t, sandbox.VisibilityOrg)
	for _, tc := range []struct {
		domain, host, shown, origin string
		want                        bool
	}{
		{"", "box.lan:8443", "", "https://box.lan:8443", true},
		{"", "box.lan:8443", "", "https://evil.test", false},
		{"", "box.lan:8443", "", "https://box.lan:9000", false},
		{"pilldrops.app", "orchestrator.internal", "8000-sb1.pilldrops.app", "https://8000-sb1.pilldrops.app", true},
		{"pilldrops.app", "orchestrator.internal", "8000-sb1.pilldrops.app", "https://8000-sb2.pilldrops.app", false},
	} {
		s.sandboxDomain = tc.domain
		r := httptest.NewRequest(http.MethodGet, "/preview/sb1/8000/ws", nil)
		r.Host = tc.host
		r.Header.Set("Upgrade", "websocket")
		r.Header.Set("Origin", tc.origin)
		if tc.shown != "" {
			r.Header.Set(proxy.PreviewHostHeader, tc.shown)
		}
		r.AddCookie(&http.Cookie{Name: previewCookieName("sb1", 8000), Value: s.previewToken(t.Context(), "sb1", 8000)})
		if got := s.authorizePreview(httptest.NewRecorder(), r, "sb1", 8000); got != tc.want {
			t.Errorf("host %s shown %q, page %s = %v, want %v", tc.host, tc.shown, tc.origin, got, tc.want)
		}
	}
}
