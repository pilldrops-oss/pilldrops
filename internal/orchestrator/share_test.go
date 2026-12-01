package orchestrator

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/pilldrops-oss/pilldrops/internal/store"
)

func shareServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("SHARE_DOMAIN", "share.example.com")
	t.Setenv("SHARE_INGRESS", "1")
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "share.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := NewServer("fleet-key", "nodetoken")
	s.SetStore(st)
	return s
}

func TestShareCreateAnswersALinkAndToken(t *testing.T) {
	s := shareServer(t)
	w := apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", w.Code, w.Body)
	}
	m := decodeJSON(t, w)
	name, _ := m["name"].(string)
	if !regexp.MustCompile(`^[a-z]+-[a-z]+-[a-z0-9]{8}$`).MatchString(name) {
		t.Fatalf("name = %q", name)
	}
	if m["url"] != "https://"+name+".share.example.com" {
		t.Fatalf("url = %v", m["url"])
	}
	if m["tunnel_url"] != "wss://share.example.com/tunnel" {
		t.Fatalf("tunnel_url = %v", m["tunnel_url"])
	}
	if !s.validShareToken(m["tunnel_token"].(string), m["id"].(string)) {
		t.Fatal("the returned token does not verify")
	}
	if s.validShareToken(m["tunnel_token"].(string), "sh_other") {
		t.Fatal("a token verified for another share")
	}
}

func TestShareCreateChecksTTL(t *testing.T) {
	s := shareServer(t)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	for _, c := range []struct {
		body    string
		code    int
		expires float64
	}{
		{`{}`, http.StatusCreated, 0},
		{`{"ttl_seconds":0}`, http.StatusCreated, 0},
		{`{"ttl_seconds":3600}`, http.StatusCreated, float64(now.Unix() + 3600)},
		{`{"ttl_seconds":2592000}`, http.StatusCreated, float64(now.Unix() + 2592000)},
		{`{"ttl_seconds":-1}`, http.StatusBadRequest, 0},
		{`{"ttl_seconds":9223372036854775807}`, http.StatusBadRequest, 0},
	} {
		w := apiReq(t, s, "POST", "u:one", "/v1/shares", c.body)
		if w.Code != c.code {
			t.Fatalf("%s = %d %s", c.body, w.Code, w.Body)
		}
		if c.code == http.StatusCreated && decodeJSON(t, w)["expires_at"] != c.expires {
			t.Fatalf("%s expires_at = %s, want %v", c.body, w.Body, c.expires)
		}
	}
}

func TestANeverExpiringShareStaysOpen(t *testing.T) {
	s := shareServer(t)
	id := decodeJSON(t, apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`))["id"].(string)
	s.now = func() time.Time { return time.Now().Add(10 * 365 * 24 * time.Hour) }
	if w := apiReq(t, s, "POST", "u:one", "/v1/shares/"+id+"/token", ""); w.Code != http.StatusOK {
		t.Fatalf("token ten years on = %d %s", w.Code, w.Body)
	}
}

func TestShareExpiryCanBeChanged(t *testing.T) {
	s := shareServer(t)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	id := decodeJSON(t, apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`))["id"].(string)
	expiry := func() int64 {
		sh, _, _ := s.st.Load().ShareByID(t.Context(), id)
		return sh.ExpiresAt
	}
	if w := apiReq(t, s, "PATCH", "u:one", "/v1/shares/"+id, `{"ttl_seconds":7200}`); w.Code != http.StatusOK || expiry() != now.Unix()+7200 {
		t.Fatalf("set 2h = %d %s, row %d", w.Code, w.Body, expiry())
	}
	if w := apiReq(t, s, "PATCH", "u:one", "/v1/shares/"+id, `{"ttl_seconds":0}`); w.Code != http.StatusOK || expiry() != 0 {
		t.Fatalf("set never = %d %s, row %d", w.Code, w.Body, expiry())
	}
	for _, c := range []struct{ org, body string }{{"u:one", `{}`}, {"u:one", `{"ttl_seconds":-5}`}} {
		if w := apiReq(t, s, "PATCH", c.org, "/v1/shares/"+id, c.body); w.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d", c.body, w.Code)
		}
	}
	if w := apiReq(t, s, "PATCH", "u:two", "/v1/shares/"+id, `{"ttl_seconds":60}`); w.Code != http.StatusNotFound {
		t.Fatalf("another org = %d", w.Code)
	}
	apiReq(t, s, "DELETE", "u:one", "/v1/shares/"+id, "")
	if w := apiReq(t, s, "PATCH", "u:one", "/v1/shares/"+id, `{"ttl_seconds":60}`); w.Code != http.StatusNotFound {
		t.Fatalf("closed share = %d", w.Code)
	}
}

func TestShareCreateRefusedWithNoIngress(t *testing.T) {
	s := shareServer(t)
	t.Setenv("SHARE_INGRESS", "")
	w := apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`)
	if w.Code != http.StatusNotImplemented {
		t.Fatalf("create = %d", w.Code)
	}
	if m := decodeJSON(t, w); m["code"] != "no_share_ingress" {
		t.Fatalf("code = %v", m["code"])
	}
}

func TestShareCreateEnforcesTheOrgLimit(t *testing.T) {
	s := shareServer(t)
	t.Setenv("SHARE_MAX_PER_ORG", "2")
	for i := range 2 {
		if w := apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`); w.Code != http.StatusCreated {
			t.Fatalf("create %d = %d", i, w.Code)
		}
	}
	w := apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`)
	if w.Code != http.StatusTooManyRequests || decodeJSON(t, w)["code"] != "share_limit" {
		t.Fatalf("over limit = %d %s", w.Code, w.Body)
	}
	if w := apiReq(t, s, "POST", "u:two", "/v1/shares", `{}`); w.Code != http.StatusCreated {
		t.Fatalf("another org = %d", w.Code)
	}
}

func TestShareTokenAndDeleteAreOrgScoped(t *testing.T) {
	s := shareServer(t)
	id := decodeJSON(t, apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`))["id"].(string)
	for _, c := range []struct{ method, path string }{
		{"POST", "/v1/shares/" + id + "/token"},
		{"DELETE", "/v1/shares/" + id},
	} {
		if w := apiReq(t, s, c.method, "u:two", c.path, ""); w.Code != http.StatusNotFound {
			t.Fatalf("%s as another org = %d", c.method, w.Code)
		}
	}
	if w := apiReq(t, s, "POST", "u:one", "/v1/shares/"+id+"/token", ""); w.Code != http.StatusOK {
		t.Fatalf("token = %d", w.Code)
	}
	if w := apiReq(t, s, "DELETE", "u:one", "/v1/shares/"+id, ""); w.Code != http.StatusOK {
		t.Fatalf("delete = %d", w.Code)
	}
	w := apiReq(t, s, "POST", "u:one", "/v1/shares/"+id+"/token", "")
	if w.Code != http.StatusGone || decodeJSON(t, w)["reason"] != "closed" {
		t.Fatalf("token after close = %d %s", w.Code, w.Body)
	}
}

func TestShareListShowsTheOrgsLinksAndWhetherTheyAreConnected(t *testing.T) {
	s := shareServer(t)
	live := decodeJSON(t, apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`))["id"].(string)
	idle := decodeJSON(t, apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`))["id"].(string)
	closed := decodeJSON(t, apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`))["id"].(string)
	apiReq(t, s, "POST", "u:two", "/v1/shares", `{}`)
	if err := s.st.Load().TouchShare(t.Context(), live, s.now().Unix()); err != nil {
		t.Fatal(err)
	}
	apiReq(t, s, "DELETE", "u:one", "/v1/shares/"+closed, "")

	w := apiReq(t, s, "GET", "u:one", "/v1/shares", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d %s", w.Code, w.Body)
	}
	got := map[string]map[string]any{}
	for _, row := range decodeJSON(t, w)["shares"].([]any) {
		m := row.(map[string]any)
		if _, ok := m["tunnel_token"]; ok {
			t.Fatal("the list carries a tunnel token")
		}
		got[m["id"].(string)] = m
	}
	if len(got) != 3 {
		t.Fatalf("listed %d shares, want this org's 3", len(got))
	}
	for id, want := range map[string]struct {
		state     string
		connected bool
	}{live: {"open", true}, idle: {"open", false}, closed: {"closed", false}} {
		if got[id]["state"] != want.state || got[id]["connected"] != want.connected {
			t.Errorf("%s = %v / %v, want %s / %v", id, got[id]["state"], got[id]["connected"], want.state, want.connected)
		}
	}
}

func TestShareBlockNeedsTheOperator(t *testing.T) {
	s := shareServer(t)
	name := decodeJSON(t, apiReq(t, s, "POST", "u:one", "/v1/shares", `{}`))["name"].(string)
	if w := apiReq(t, s, "POST", "u:one", "/v1/admin/shares/"+name+"/block", ""); w.Code == http.StatusOK {
		t.Fatal("a customer blocked a share")
	}
	req := httptest.NewRequest("POST", "/v1/admin/shares/"+name+"/block", nil)
	req.Header.Set("Authorization", "Bearer fleet-key")
	w := httptest.NewRecorder()
	s.Routes().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("block = %d %s", w.Code, w.Body)
	}
	sh, _, _ := s.st.Load().ShareByName(t.Context(), name)
	if sh.BlockedAt == 0 {
		t.Fatal("row not blocked")
	}
}

func TestSandboxIdentityCannotCreateAShare(t *testing.T) {
	if sandboxPrincipalAllowed("POST", "/v1/shares", "sb1") {
		t.Fatal("a sandbox may create a share")
	}
}

func TestCapabilitiesReportShareLinks(t *testing.T) {
	s := shareServer(t)
	if w := apiReq(t, s, "GET", "u:one", "/v1/capabilities", ""); decodeJSON(t, w)["share_links"] != true {
		t.Fatalf("capabilities = %s", w.Body)
	}
	t.Setenv("SHARE_DOMAIN", "")
	if w := apiReq(t, s, "GET", "u:one", "/v1/capabilities", ""); decodeJSON(t, w)["share_links"] != false {
		t.Fatalf("capabilities = %s", w.Body)
	}
}

func TestShareDomainGuard(t *testing.T) {
	for _, c := range []struct {
		share, sandbox, origin string
		bad                    bool
	}{
		{"", "sb.example.com", "", false},
		{"pdshare.dev", "sb.example.com", "https://app.example.com", false},
		{"sb.example.com", "sb.example.com", "", false},
		{"sb.example.com", "sb.example.com", "https://app.example.com", true},
		{"share.sb.example.com", "sb.example.com", "", true},
		{"example.com", "sb.example.com", "", true},
		{"share.app.example.com", "", "https://app.example.com", true},
		{"example.com", "", "https://app.example.com", true},
		{"share.example.com", "", "https://app.example.com", true},
		{"share.example.com", "sb.example.com", "", true},
		{"share.example.co.uk", "sb.other.co.uk", "https://app.other.co.uk", false},
		{"share.localhost:18090", "", "", false},
	} {
		t.Setenv("SHARE_DOMAIN", c.share)
		if err := ShareDomainGuardError(c.sandbox, c.origin); (err != nil) != c.bad {
			t.Errorf("%+v: err = %v", c, err)
		}
	}
}
