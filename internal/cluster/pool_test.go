package cluster

import (
	"testing"
	"time"
)

func pooled(id, pool string, total, avail, committed int, seen time.Time) *Node {
	n := node(id, total, avail, committed, 1, seen)
	if pool != "" {
		n.Labels = map[string]string{"pool": pool}
	}
	return n
}

// A fleet nobody has labelled must place exactly as before pools existed, for
// either tier.
func TestPoolsLeaveAnUnlabelledFleetAlone(t *testing.T) {
	now, ttl := time.Now(), 30*time.Second
	nodes := []*Node{
		node("a", 16000, 9000, 4000, 1, now),
		node("b", 16000, 3000, 9000, 1, now),
		runtimeNode("c", "firecracker", 32000, 20000, 10000, now),
	}
	for _, req := range []Request{{MemMB: 1024}, {MemMB: 2048, Runtime: "firecracker"}, {MemMB: 1024, MostRoom: true}} {
		want := pickRuntime(nodes, req, now, ttl)
		for _, paid := range []bool{false, true} {
			req.Paid = paid
			if got := Pick(nodes, req, now, ttl); got != want {
				t.Fatalf("Pick(%+v) = %v, want %v as before pools", req, got, want)
			}
		}
	}
}

func TestPaidPrefersItsPoolThenUnlabelledThenBorrowsFree(t *testing.T) {
	now, ttl := time.Now(), 30*time.Second
	paid := pooled("paid", PoolPaid, 16000, 9000, 4000, now)
	plain := pooled("plain", "", 16000, 2000, 4000, now)     // the tightest fit, still not first
	free := pooled("free", PoolFree, 16000, 1800, 4000, now) // the tightest fit of all, still last
	req := Request{MemMB: 1024, Paid: true}

	if got := Pick([]*Node{free, plain, paid}, req, now, ttl); got != paid {
		t.Fatalf("paid org went to %v, want the paid pool", got)
	}
	paid.Cap.MemAvailMB = 100 // full
	if got := Pick([]*Node{free, plain, paid}, req, now, ttl); got != plain {
		t.Fatalf("with the paid pool full, paid org went to %v, want the unlabelled node", got)
	}
	plain.Cap.MemAvailMB = 100
	if got := Pick([]*Node{free, plain, paid}, req, now, ttl); got != free {
		t.Fatalf("with paid and unlabelled full, paid org went to %v, want to borrow the free pool", got)
	}
}

func TestFreeNeverLandsOnThePaidPool(t *testing.T) {
	now, ttl := time.Now(), 30*time.Second
	paid := pooled("paid", PoolPaid, 64000, 60000, 0, now)
	free := pooled("free", PoolFree, 8000, 100, 7000, now) // full

	if got := Pick([]*Node{paid, free}, Request{MemMB: 1024}, now, ttl); got != nil {
		t.Fatalf("free org placed on %v; it must wait rather than take paid capacity", got)
	}
	plain := pooled("plain", "", 16000, 9000, 4000, now)
	if got := Pick([]*Node{paid, free, plain}, Request{MemMB: 1024}, now, ttl); got != plain {
		t.Fatalf("free org went to %v, want the unlabelled node", got)
	}
}

func TestOvercommitIsPerPool(t *testing.T) {
	defer func(saved map[string]float64) { overcommit = saved }(overcommit)
	overcommit = map[string]float64{"": 2.0, PoolFree: 2.0, PoolPaid: 2.0}
	SetOvercommit(PoolPaid, 1.25)
	SetOvercommit(PoolFree, 0) // ignored

	now, ttl := time.Now(), 30*time.Second
	// 14 GB committed of 10 GB physical: 1.4x before the request.
	paid := pooled("paid", PoolPaid, 10000, 8000, 14000, now)
	free := pooled("free", PoolFree, 10000, 8000, 14000, now)
	if paid.fits(Request{MemMB: 1024}) {
		t.Fatal("paid node at 1.5x committed fits under a 1.25 ceiling")
	}
	if !free.fits(Request{MemMB: 1024}) {
		t.Fatal("free node at 1.5x committed refused under its 2.0 ceiling")
	}
	if got, want := paid.StandardFits(now, ttl), 0; got != want {
		t.Fatalf("paid StandardFits = %d, want %d", got, want)
	}
}

func TestUnknownPoolLabelIsUnlabelled(t *testing.T) {
	n := pooled("x", "gold", 1, 1, 0, time.Now())
	if n.Pool() != "" {
		t.Fatalf("Pool() = %q for an unknown label, want unlabelled", n.Pool())
	}
}
