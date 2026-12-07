package cluster

import (
	"context"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testAdmission(t *testing.T) *Admission {
	url := os.Getenv("SANDBOXD_TEST_REDIS_URL")
	if url == "" {
		t.Skip("SANDBOXD_TEST_REDIS_URL not set")
	}
	a, err := NewAdmission(url)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Fifty concurrent creates against a cap of five: exactly five get in.
func TestAdmissionNeverOverAdmits(t *testing.T) {
	a := testAdmission(t)
	org := "org-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			now := time.Now()
			ok, err := a.Reserve(context.Background(), org, "s"+strconv.Itoa(i), 0, 5, now, now)
			if err != nil {
				t.Error(err)
			}
			if ok {
				admitted.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := admitted.Load(); n != 5 {
		t.Fatalf("admitted %d of 50 against a cap of 5", n)
	}
}

// Live sandboxes count. A released claim counts only for a live count read
// before its release (its sandbox may be missing from that count), and only
// until the grace period ends.
func TestAdmissionLiveCountAndReleaseGrace(t *testing.T) {
	a := testAdmission(t)
	ctx := context.Background()
	org := "org-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	now := time.Now()

	if ok, _ := a.Reserve(ctx, org, "s1", 2, 3, now, now); !ok {
		t.Fatal("2 live + 0 pending < 3 was refused")
	}
	if ok, _ := a.Reserve(ctx, org, "s2", 2, 3, now, now); ok {
		t.Fatal("2 live + 1 pending admitted against a cap of 3")
	}
	_ = a.Release(ctx, org, "s1", now)
	later := now.Add(time.Second)
	if ok, _ := a.Reserve(ctx, org, "s3", 2, 3, now.Add(-time.Millisecond), later); ok {
		t.Fatal("a claim released after the live count stopped counting inside its grace period")
	}
	if ok, _ := a.Reserve(ctx, org, "s4", 2, 3, later, now.Add(admissionReleaseGrace+time.Second)); !ok {
		t.Fatal("a released claim still counted after its grace period")
	}
}

// A create that finished before the live count was read is in that count, so
// its released claim must not count again: back-to-back creates reach the cap.
func TestAdmissionFinishedCreateCountsOnce(t *testing.T) {
	a := testAdmission(t)
	ctx := context.Background()
	org := "org-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	now := time.Now()

	for live := 0; live < 5; live++ {
		slot := "s" + strconv.Itoa(live)
		if ok, _ := a.Reserve(ctx, org, slot, live, 5, now, now); !ok {
			t.Fatalf("create %d refused with %d live against a cap of 5", live+1, live)
		}
		_ = a.Release(ctx, org, slot, now)
		now = now.Add(100 * time.Millisecond)
	}
	if ok, _ := a.Reserve(ctx, org, "s5", 5, 5, now, now); ok {
		t.Fatal("a sixth create admitted with 5 live against a cap of 5")
	}
}
