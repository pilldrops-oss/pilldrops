package orchestrator

import (
	"net/http"
	"strconv"

	"github.com/pilldrops-oss/pilldrops/internal/auth/previewtoken"
	"github.com/pilldrops-oss/pilldrops/internal/httpx"
)

// handleTCPTunnel carries one TCP stream to a guest port inside a WebSocket,
// which is how `ssh` reaches a sandbox through a front that passes nothing
// else. The credential is the port-bound preview token the owner mints, never
// a public sandbox's open door: a raw port is a way in, like the terminal.
func (s *Server) handleTCPTunnel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		writeErr(w, http.StatusBadRequest, `"port" must be 1-65535`)
		return
	}
	// The same answer as an unknown sandbox, so ids cannot be probed from outside the org's networks.
	if org, ok := s.previewOrgOf(r.Context(), id); ok && !s.peerAllowed(r, org) {
		writeErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	gen, ok := s.previewGeneration(r.Context(), id)
	if s.apiKey == "" || !ok {
		writeErr(w, http.StatusServiceUnavailable, "tunnel tokens cannot be checked right now")
		return
	}
	if !previewtoken.BrowserValid(previewtoken.BrowserKey(s.apiKey), r.URL.Query().Get("token"), id, port, gen) {
		writeErr(w, http.StatusForbidden, "a token for this sandbox and port is required: GET /v1/sandboxes/{id}/preview-token?port=<port>")
		return
	}
	// Dialled before the upgrade, so a sandbox that cannot be reached is an HTTP error, not a socket that closes at once.
	node, err := s.dialNodeTunnel(r.Context(), id, port, "tcp", true)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	ws, err := shareUpgrader.Upgrade(w, r, nil)
	if err != nil {
		_ = node.Close() //nolint:errcheck // best-effort; Upgrade has answered
		return
	}
	httpx.Splice(httpx.NewWSConn(ws), node)
}
