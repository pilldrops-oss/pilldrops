package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/pilldrops-oss/pilldrops/internal/entitlements"
	rt "github.com/pilldrops-oss/pilldrops/internal/runtime"
	"github.com/pilldrops-oss/pilldrops/internal/sandbox"
	"github.com/pilldrops-oss/pilldrops/internal/sandbox/daemon"
)

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	org := orgID(r)
	guard, done := s.beginIdempotent(r.Context(), w, org, scopedIdemKey("pause", id, r.Header.Get("Idempotency-Key")), http.StatusOK)
	if done {
		return
	}
	defer guard.release()
	if !s.owns(r, id) {
		writeErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	took, err := s.d.PauseTimed(r.Context(), id)
	if err != nil {
		writeErr(w, statusForErr(err), err.Error())
		return
	}
	s.auditDetail(r, "sandbox.pause", id, map[string]any{"paused_ms": took.Milliseconds()})
	resp := map[string]any{"status": "paused", "paused_ms": took.Milliseconds()}
	guard.finish(resp)
	writeJSON(w, http.StatusOK, resp)
}

// handleStandby freezes a running sandbox in RAM. Never gated, like pause:
// stopping your own machine's compute must always be allowed.
func (s *Server) handleStandby(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	org := orgID(r)
	guard, done := s.beginIdempotent(r.Context(), w, org, scopedIdemKey("standby", id, r.Header.Get("Idempotency-Key")), http.StatusOK)
	if done {
		return
	}
	defer guard.release()
	if !s.owns(r, id) {
		writeErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	took, err := s.d.Standby(r.Context(), id)
	if err != nil {
		if errors.Is(err, rt.ErrUnsupported) {
			writeErr(w, http.StatusNotImplemented, err.Error())
			return
		}
		writeErr(w, statusForErr(err), err.Error())
		return
	}
	s.auditDetail(r, "sandbox.standby", id, map[string]any{"standby_ms": took.Milliseconds()})
	resp := map[string]any{"status": "standby", "standby_ms": took.Milliseconds()}
	guard.finish(resp)
	writeJSON(w, http.StatusOK, resp)
}

// handleResume restarts a paused sandbox. Resume boots like create and is
// gated like it; pause is never gated, since stopping your own machine must
// always be allowed.
func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	org := orgID(r)
	guard, done := s.beginIdempotent(r.Context(), w, org, scopedIdemKey("resume", id, r.Header.Get("Idempotency-Key")), http.StatusOK)
	if done {
		return
	}
	defer guard.release()
	if !s.isolationOK.Load() {
		writeErr(w, http.StatusServiceUnavailable, "node isolation preflight failed — refusing to resume sandboxes")
		return
	}
	if !s.owns(r, id) {
		writeErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	took, err := s.d.ResumeTimed(r.Context(), id)
	if err != nil {
		writeErr(w, statusForErr(err), err.Error())
		return
	}
	s.auditDetail(r, "sandbox.resume", id, map[string]any{"resume_ms": took.Milliseconds()})
	resp := map[string]any{"status": "running", "resume_ms": took.Milliseconds()}
	guard.finish(resp)
	writeJSON(w, http.StatusOK, resp)
}

// handleTimeout re-stamps a sandbox's hard TTL under the same plan rules as
// create, since it is how a leased sandbox becomes a workstation.
func (s *Server) handleTimeout(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.owns(r, id) {
		writeErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	var body struct {
		Seconds *int `json:"seconds"`
	}
	if !decodeBody(r, &body) {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	// A TTL of zero expires the sandbox on the spot, which is what a client
	// sending the wrong field name used to get.
	if body.Seconds == nil || *body.Seconds == 0 {
		writeErr(w, http.StatusBadRequest, `"seconds" is required: a positive TTL from now, or -1 for no expiry`)
		return
	}
	seconds := *body.Seconds
	org := orgID(r)
	plan := s.orgPlan(r.Context(), org)
	ttl, status, msg := grantTimeout(plan, seconds, othersThan(s.d.List(org), id))
	if status != 0 {
		writeErr(w, status, msg)
		return
	}
	if err := s.d.SetTimeout(r.Context(), id, ttl); err != nil {
		writeErr(w, statusForErr(err), err.Error())
		return
	}
	// Audit the granted timeout alongside the request so a clamp is visible.
	s.auditDetail(r, "sandbox.timeout", id, map[string]any{
		"timeout_secs":   int(ttl / time.Second),
		"requested_secs": body.Seconds,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// othersThan drops one sandbox from a list.
// handleResize gives a sandbox a new size within its plan. The sandbox boots
// again to take it: its files stay, its running processes start over.
func (s *Server) handleResize(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.owns(r, id) {
		writeErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	var body struct {
		VCPU      int `json:"vcpu"`
		MemoryMB  int `json:"memory_mb"`
		StorageMB int `json:"storage_mb"`
	}
	if !decodeBody(r, &body) {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.VCPU < 0 || body.MemoryMB < 0 || body.StorageMB < 0 || body.VCPU+body.MemoryMB+body.StorageMB == 0 {
		writeErr(w, http.StatusBadRequest, `give at least one of "vcpu", "memory_mb" or "storage_mb"`)
		return
	}
	info, ok := s.d.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	vcpu, mem, storage := sandbox.ClampSize(body.VCPU, body.MemoryMB, body.StorageMB, planLimits(s.orgPlan(r.Context(), orgID(r))))
	if storage > 0 && storage < info.StorageMB {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("a disk can grow but not shrink: it is %d MB", info.StorageMB))
		return
	}
	if err := s.d.Resize(r.Context(), id, daemon.Size{VCPU: vcpu, MemMiB: mem, StorageMB: storage}); err != nil {
		switch {
		case errors.Is(err, rt.ErrUnsupported):
			writeErr(w, http.StatusNotImplemented, err.Error())
		case errors.Is(err, daemon.ErrResizeRaced):
			writeErr(w, http.StatusConflict, err.Error())
		default:
			writeErr(w, statusForErr(err), err.Error())
		}
		return
	}
	after, _ := s.d.Get(id)
	// The granted size beside the request, so a clamp is visible.
	s.auditDetail(r, "sandbox.resize", id, map[string]any{
		"vcpu": after.VCPU, "memory_mb": after.MemMiB, "storage_mb": after.StorageMB,
		"requested": body,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"id": id, "status": after.State, "vcpu": after.VCPU, "memory_mb": after.MemMiB, "storage_mb": after.StorageMB,
	})
}

// grantTimeout applies the plan to a requested lifetime in seconds. A negative
// one asks for no expiry, which needs a persistent plan with a workstation to
// spare among others (the org's other sandboxes); a positive one is clamped to
// the plan's session length. A non-zero status means the request is refused.
func grantTimeout(plan entitlements.Plan, seconds int, others []daemon.SandboxInfo) (time.Duration, int, string) {
	if seconds < 0 {
		if !plan.Persistent {
			return 0, http.StatusForbidden, fmt.Sprintf(
				"plan '%s' includes no persistent workstations — upgrade to keep a sandbox with no expiry", plan.ID)
		}
		if plan.MaxWorkstations > 0 && persistentCount(others) >= plan.MaxWorkstations {
			return 0, http.StatusTooManyRequests, fmt.Sprintf(
				"plan '%s' includes %d persistent workstation(s) — delete one or upgrade", plan.ID, plan.MaxWorkstations)
		}
		return -1, 0, ""
	}
	ttl := time.Duration(seconds) * time.Second
	if planTTL := time.Duration(plan.SessionTTLHrs) * time.Hour; ttl > 0 && planTTL > 0 && ttl > planTTL {
		ttl = planTTL
	}
	return ttl, 0, ""
}

func othersThan(boxes []daemon.SandboxInfo, id string) []daemon.SandboxInfo {
	out := make([]daemon.SandboxInfo, 0, len(boxes))
	for _, sb := range boxes {
		if sb.ID != id {
			out = append(out, sb)
		}
	}
	return out
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.owns(r, id) {
		writeErr(w, http.StatusNotFound, "sandbox not found")
		return
	}
	if err := s.d.Refresh(r.Context(), id); err != nil {
		writeErr(w, statusForErr(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleRehome takes over a paused sandbox whose node is gone, from its
// archived pause snapshot. The control plane's call alone: it decides a node is
// gone, and moving a record between nodes is not a tenant's to ask for.
func (s *Server) handleRehome(w http.ResponseWriter, r *http.Request) {
	if roleOf(r) != "operator" {
		writeErr(w, http.StatusForbidden, "only the control plane may rehome a sandbox")
		return
	}
	id := r.PathValue("id")
	err := s.d.Rehome(r.Context(), id, orgID(r))
	switch {
	case err == nil:
		s.audit(r, "sandbox.rehome", id)
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "state": "running"})
	case errors.Is(err, rt.ErrCPUTooPoor):
		nodeBusy(w) // another node's CPU may run it
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, daemon.ErrNotRehomable):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, statusForErr(err), err.Error())
	}
}
