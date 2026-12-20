package orchestrator

import (
	"path/filepath"
	"testing"

	"github.com/pilldrops-oss/pilldrops/internal/store"
)

func TestPaidOrgFollowsThePlan(t *testing.T) {
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	s := NewServer("k", "t")
	s.SetStore(st)
	s.multiTenant = true

	for org, plan := range map[string]string{"u:payg": "free", "u:pro": "pro", "u:old": "personal"} {
		if err := st.SetPlan(t.Context(), org, plan); err != nil {
			t.Fatalf("SetPlan: %v", err)
		}
	}
	for org, want := range map[string]bool{
		"u:payg":  false,
		"u:pro":   true,
		"u:old":   true,  // retired Personal still paid for
		"u:none":  false, // no plan row: multi-tenant gives it no paid capacity
		"default": true,  // operator
	} {
		if got := s.paidOrg(t.Context(), org); got != want {
			t.Errorf("paidOrg(%s) = %v, want %v", org, got, want)
		}
	}
	s.multiTenant = false
	if !s.paidOrg(t.Context(), "u:none") {
		t.Error("single-tenant org with no plan row is unlimited, so it should place as paid")
	}
}
