package orchestrator

import (
	"context"

	"github.com/pilldrops-oss/pilldrops/internal/entitlements"
)

// paidOrg reports whether org places on the paid pool: every plan but Pay as you
// go ("free") counts as paid, retired Personal and Enterprise included. Operator
// and unscoped calls are paid. An org whose plan cannot be read is free, so a
// database fault never hands paid capacity out; single-tenant deployments with no
// plan row are paid, as admission leaves them unlimited.
func (s *Server) paidOrg(ctx context.Context, org string) bool {
	if org == "" || org == "default" {
		return true
	}
	st := s.st.Load()
	if st == nil {
		return !s.multiTenant
	}
	a, found, err := st.PlanFor(ctx, org)
	switch {
	case err != nil:
		return false
	case !found:
		return !s.multiTenant
	}
	plan, ok := entitlements.PlanByID(a.PlanID)
	return ok && plan.ID != "free"
}
