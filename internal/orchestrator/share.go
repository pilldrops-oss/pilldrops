package orchestrator

// Public links to an app on a developer's own machine. This file is the API
// and its token; shareingress.go holds the tunnels and sharepublic.go serves
// visitors. The API runs on every replica. One replica, SHARE_INGRESS=1, holds
// the tunnels, following FORWARD_INGRESS.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/pilldrops-oss/pilldrops/internal/auth/previewtoken"
	"github.com/pilldrops-oss/pilldrops/internal/config"
	"github.com/pilldrops-oss/pilldrops/internal/proxy"
	"github.com/pilldrops-oss/pilldrops/internal/store"
)

const (
	shareTokenTTL = 5 * time.Minute
	// shareStaleAfter is how long an unseen share keeps its slot in the org limit.
	shareStaleAfter = 2 * time.Minute
	shareNameTries  = 5
	shareListLimit  = 50
)

// Plain words only: nothing that reads as a brand, a bank or a login page.
var (
	shareAdjectives = []string{"amber", "brisk", "calm", "dusty", "eager", "gentle", "hazel", "jolly",
		"keen", "lively", "mellow", "nimble", "olive", "quiet", "rustic", "sunny"}
	shareNouns = []string{"badger", "cedar", "dune", "ember", "finch", "grove", "heron", "iris",
		"juniper", "kestrel", "lark", "maple", "otter", "pine", "quail", "reef"}
)

// shareDomain is SHARE_DOMAIN as set. Only a local dev run gives it a port.
func shareDomain() string { return strings.TrimSpace(os.Getenv("SHARE_DOMAIN")) }

// shareHost is the domain as a request's host is compared against it.
func shareHost() string { return proxy.NormalizeHost(shareDomain()) }

// ShareIngressEnabled reports whether this replica holds the tunnels.
func ShareIngressEnabled() bool {
	v := os.Getenv("SHARE_INGRESS")
	return v == "1" || v == "true" || v == "yes"
}

// shareLinksOn reports whether this deployment can serve a link. As with
// forwards, "remote" is the operator's word that another replica is the ingress.
func shareLinksOn() bool {
	if shareDomain() == "" {
		return false
	}
	return ShareIngressEnabled() || strings.EqualFold(strings.TrimSpace(os.Getenv("SHARE_INGRESS")), "remote")
}

func shareScheme() string {
	if devInsecure() {
		return "http"
	}
	return "https"
}

// shareOnSandboxDomain reports whether share links live on the sandbox domain,
// as share-<name> hosts beside the previews, instead of a domain of their own.
func shareOnSandboxDomain() bool {
	share := shareHost()
	return share != "" && share == proxy.NormalizeHost(strings.TrimSpace(os.Getenv("PORTAL_SANDBOX_DOMAIN")))
}

func shareLinkURL(name string) string {
	if shareOnSandboxDomain() {
		name = proxy.ShareLabel + "-" + name
	}
	return shareScheme() + "://" + name + "." + shareDomain()
}

func shareTunnelURL() string {
	host := shareDomain()
	if shareOnSandboxDomain() {
		host = proxy.ShareLabel + "." + host
	}
	if devInsecure() {
		return "ws://" + host + "/tunnel"
	}
	return "wss://" + host + "/tunnel"
}

// ShareDomainGuardError refuses a share domain that overlaps the platform's. A
// reported phishing link must not take the dashboard's domain with it, and a
// customer's app must not be able to set cookies on it. The sandbox domain
// itself is allowed: it already serves customer content, and links take the
// share- hosts there.
func ShareDomainGuardError(sandboxDomain, portalOrigin string) error {
	share := shareHost()
	if share == "" {
		return nil
	}
	var others []string
	if sandbox := proxy.NormalizeHost(strings.TrimSpace(sandboxDomain)); sandbox != share {
		others = append(others, sandbox)
	}
	if u, err := url.Parse(strings.TrimSpace(portalOrigin)); err == nil {
		others = append(others, strings.ToLower(u.Hostname()))
	}
	for _, other := range others {
		if other == "" {
			continue
		}
		if share == other || strings.HasSuffix(share, "."+other) || strings.HasSuffix(other, "."+share) ||
			sameRegistrableDomain(share, other) {
			return fmt.Errorf("SHARE_DOMAIN %q overlaps %q: share links must be on a domain of their own", share, other)
		}
	}
	return nil
}

// sameRegistrableDomain is false for a host with no registrable domain, such as localhost or an IP.
func sameRegistrableDomain(a, b string) bool {
	if net.ParseIP(a) != nil || net.ParseIP(b) != nil {
		return false
	}
	ra, errA := publicsuffix.EffectiveTLDPlusOne(a)
	rb, errB := publicsuffix.EffectiveTLDPlusOne(b)
	return errA == nil && errB == nil && ra == rb
}

func (s *Server) shareTokenKey() []byte { return previewtoken.BrowserKey("share:" + s.apiKey) }

// mintShareToken signs one share's right to open its control channel. The
// preview token's construction under its own key, so neither verifies as the other.
func (s *Server) mintShareToken(id string) string {
	return previewtoken.BrowserAt(s.shareTokenKey(), id, 1, "tunnel", s.now().Add(shareTokenTTL))
}

func (s *Server) validShareToken(tok, id string) bool {
	if s.apiKey == "" && !devInsecure() {
		return false
	}
	return previewtoken.BrowserValidAt(s.shareTokenKey(), tok, id, 1, "tunnel", s.now())
}

func shareRandomPick(words []string) (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(words))))
	if err != nil {
		return "", err
	}
	return words[n.Int64()], nil
}

func newShareName() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	adjective, err := shareRandomPick(shareAdjectives)
	if err != nil {
		return "", err
	}
	noun, err := shareRandomPick(shareNouns)
	if err != nil {
		return "", err
	}
	suffix := make([]byte, 8)
	for i := range suffix {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		suffix[i] = alphabet[n.Int64()]
	}
	return adjective + "-" + noun + "-" + string(suffix), nil
}

func newShareID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "sh_" + hex.EncodeToString(b), nil
}

// registerShareRoutes mounts the API. Sandbox identities are already refused
// by sandboxPrincipalAllowed, which admits no path under /v1/shares.
func (s *Server) registerShareRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/shares", s.auth(s.handleShareList))
	mux.HandleFunc("POST /v1/shares", s.auth(s.handleShareCreate))
	mux.HandleFunc("POST /v1/shares/{id}/token", s.auth(s.handleShareToken))
	mux.HandleFunc("PATCH /v1/shares/{id}", s.auth(s.handleShareExpiry))
	mux.HandleFunc("DELETE /v1/shares/{id}", s.auth(s.handleShareDelete))
	mux.HandleFunc("POST /v1/admin/shares/{name}/block", s.authOperator(s.handleShareBlock))
}

func (s *Server) shareJSON(sh store.Share) map[string]any {
	return map[string]any{
		"id": sh.ID, "name": sh.Name, "url": shareLinkURL(sh.Name),
		"tunnel_url": shareTunnelURL(), "tunnel_token": s.mintShareToken(sh.ID),
		"expires_at": sh.ExpiresAt,
	}
}

// handleShareList answers the dashboard. It leaves out the tunnel token, which
// only the CLI that runs the share needs.
func (s *Server) handleShareList(w http.ResponseWriter, r *http.Request) {
	st := s.projectStore(w)
	if st == nil {
		return
	}
	rows, err := st.ListShares(r.Context(), fastOrg(r), shareListLimit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	now := s.now()
	stale := now.Add(-shareStaleAfter).Unix()
	out := make([]map[string]any, 0, len(rows))
	for _, sh := range rows {
		state := sh.State(now.Unix())
		out = append(out, map[string]any{
			"id": sh.ID, "name": sh.Name, "url": shareLinkURL(sh.Name), "state": state,
			"connected":  state == "open" && sh.LastSeenAt > stale,
			"created_at": sh.CreatedAt, "expires_at": sh.ExpiresAt, "last_seen_at": sh.LastSeenAt,
			"closed_at": sh.ClosedAt, "bytes_in": sh.BytesIn, "bytes_out": sh.BytesOut,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": out})
}

func (s *Server) handleShareCreate(w http.ResponseWriter, r *http.Request) {
	st := s.projectStore(w)
	if st == nil {
		return
	}
	if !shareLinksOn() {
		writeJSONErr(w, http.StatusNotImplemented, "no_share_ingress",
			"share links need SHARE_DOMAIN set and one orchestrator replica started with SHARE_INGRESS=1 "+
				"(and SHARE_INGRESS=remote on the API-only replicas)")
		return
	}
	var body struct {
		TTLSeconds int64 `json:"ttl_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	now, org := s.now(), fastOrg(r)
	expiresAt, ok := shareExpiry(now, body.TTLSeconds)
	if !ok {
		writeErr(w, http.StatusBadRequest, shareTTLError)
		return
	}
	if limit := config.Int("SHARE_MAX_PER_ORG", 5); limit > 0 {
		n, err := st.CountActiveShares(r.Context(), org, now.Unix(), now.Add(-shareStaleAfter).Unix())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if n >= limit {
			writeJSONErr(w, http.StatusTooManyRequests, "share_limit",
				fmt.Sprintf("this org already has %d active share links, the limit; stop one first", n))
			return
		}
	}
	keyID, _ := callerKey(r.Context())
	sh := store.Share{OrgID: org, CreatedBy: keyID, CreatedAt: now.Unix(), ExpiresAt: expiresAt}
	var err error
	for range shareNameTries {
		if sh.ID, err = newShareID(); err != nil {
			break
		}
		if sh.Name, err = newShareName(); err != nil {
			break
		}
		if err = st.InsertShare(r.Context(), sh); err == nil {
			writeJSON(w, http.StatusCreated, s.shareJSON(sh))
			return
		}
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
}

const shareTTLError = `"ttl_seconds" must be 0 (never expires) or a positive number of seconds`

// shareExpiry turns a requested lifetime into an expiry time; 0 means the link never expires.
func shareExpiry(now time.Time, ttlSeconds int64) (int64, bool) {
	if ttlSeconds == 0 {
		return 0, true
	}
	if ttlSeconds < 0 || ttlSeconds > math.MaxInt64-now.Unix() {
		return 0, false
	}
	return now.Unix() + ttlSeconds, true
}

// handleShareExpiry changes when an open share ends: ttl_seconds from now, or 0 for never.
func (s *Server) handleShareExpiry(w http.ResponseWriter, r *http.Request) {
	st := s.projectStore(w)
	if st == nil {
		return
	}
	var body struct {
		TTLSeconds *int64 `json:"ttl_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.TTLSeconds == nil {
		writeErr(w, http.StatusBadRequest, `"ttl_seconds" is required`)
		return
	}
	now := s.now()
	expiresAt, ok := shareExpiry(now, *body.TTLSeconds)
	if !ok {
		writeErr(w, http.StatusBadRequest, shareTTLError)
		return
	}
	id := r.PathValue("id")
	ok, err := st.SetShareExpiry(r.Context(), fastOrg(r), id, expiresAt, now.Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "share not found or already ended")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "expires_at": expiresAt})
}

// handleShareToken lets a reconnecting CLI back in. 410 tells it to stop trying.
func (s *Server) handleShareToken(w http.ResponseWriter, r *http.Request) {
	st := s.projectStore(w)
	if st == nil {
		return
	}
	sh, ok, err := st.ShareByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok || sh.OrgID != fastOrg(r) {
		writeErr(w, http.StatusNotFound, "share not found")
		return
	}
	if state := sh.State(s.now().Unix()); state != "open" {
		writeJSON(w, http.StatusGone, map[string]string{
			"error": "this share link has ended: " + state, "code": "share_ended", "reason": state,
		})
		return
	}
	writeJSON(w, http.StatusOK, s.shareJSON(sh))
}

func (s *Server) handleShareDelete(w http.ResponseWriter, r *http.Request) {
	st := s.projectStore(w)
	if st == nil {
		return
	}
	id := r.PathValue("id")
	ok, err := st.CloseShare(r.Context(), fastOrg(r), id, s.now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "share not found")
		return
	}
	if sh, found, err := st.ShareByID(r.Context(), id); err == nil && found {
		s.shares.end(sh.Name, "closed")
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": "closed"})
}

func (s *Server) handleShareBlock(w http.ResponseWriter, r *http.Request) {
	st := s.projectStore(w)
	if st == nil {
		return
	}
	name := r.PathValue("name")
	sh, ok, err := st.BlockShare(r.Context(), name, s.now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "share not found")
		return
	}
	s.shares.end(sh.Name, "blocked")
	writeJSON(w, http.StatusOK, map[string]string{"name": sh.Name, "status": "blocked"})
}
