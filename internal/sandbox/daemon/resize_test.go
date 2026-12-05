package daemon

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	rt "github.com/pilldrops-oss/pilldrops/internal/runtime"
	"github.com/pilldrops-oss/pilldrops/internal/runtime/runtimetest"
)

// rebootFake is the fake runtime with a reboot that records each spec.
type rebootFake struct {
	*runtimetest.Fake
	mu      sync.Mutex
	reboots []rt.BootSpec
}

func (f *rebootFake) Reboot(ctx context.Context, _ rt.SnapshotRef, spec rt.BootSpec) (rt.Instance, error) {
	f.mu.Lock()
	f.reboots = append(f.reboots, spec)
	f.mu.Unlock()
	return f.Boot(ctx, spec)
}

// A resize boots the sandbox again at the new size with a fresh identity,
// keeps what it was not asked to change, and starts its app again, since
// nothing that was running survives a reboot.
func TestResizeBootsAtTheNewSize(t *testing.T) {
	fake := &rebootFake{Fake: runtimetest.NewFake()}
	d := New(Config{Runtime: fake, Store: newFakePersister(nil), IdleTimeout: time.Hour, HardTTL: time.Hour,
		IdentityAPIURL: "https://api.example.test"})
	ctx := t.Context()
	sb, err := d.Create(ctx, CreateSpec{Template: "base", VCPU: 1, MemMiB: 512, StorageMB: 1024})
	if err != nil {
		t.Fatal(err)
	}
	live, _ := d.lookup(sb.ID)
	d.mu.Lock()
	live.StartCmd = "python3 -m http.server 8000"
	oldIdentity := live.IdentityHash
	d.mu.Unlock()

	if err := d.Resize(ctx, sb.ID, Size{VCPU: 4, MemMiB: 4096}); err != nil {
		t.Fatalf("resize: %v", err)
	}
	info, _ := d.Get(sb.ID)
	if info.State != StateRunning || info.VCPU != 4 || info.MemMiB != 4096 || info.StorageMB != 1024 {
		t.Fatalf("after resize: state %s, %d vCPU, %d MiB, %d MB; want running, 4, 4096, 1024 kept",
			info.State, info.VCPU, info.MemMiB, info.StorageMB)
	}
	fake.mu.Lock()
	reboots := fake.reboots
	fake.mu.Unlock()
	if len(reboots) != 1 || reboots[0].VCPU != 4 || reboots[0].MemMiB != 4096 || reboots[0].Identity.Token == "" {
		t.Fatalf("reboots %+v, want one at 4 vCPU / 4096 MiB with a fresh identity", reboots)
	}
	d.mu.Lock()
	newIdentity, meterVCPU := live.IdentityHash, live.meter.vcpu
	d.mu.Unlock()
	if newIdentity == "" || newIdentity == oldIdentity {
		t.Error("the sandbox kept the identity its rebooted guest no longer holds")
	}
	if meterVCPU != 4 {
		t.Errorf("usage is metered at %d vCPU after the resize, want 4", meterVCPU)
	}
	if servers := fake.ServerLog(sb.ID); len(servers) == 0 || servers[len(servers)-1] != "python3 -m http.server 8000" {
		t.Errorf("app not started again after the reboot: %v", servers)
	}
}

func TestResizeNeedsARuntimeThatCanReboot(t *testing.T) {
	d := New(Config{Runtime: runtimetest.NewFake(), Store: newFakePersister(nil), IdleTimeout: time.Hour, HardTTL: time.Hour})
	sb, err := d.Create(t.Context(), CreateSpec{Template: "base"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Resize(t.Context(), sb.ID, Size{VCPU: 2}); !errors.Is(err, rt.ErrUnsupported) {
		t.Fatalf("resize on a runtime without reboot = %v, want ErrUnsupported", err)
	}
	if info, _ := d.Get(sb.ID); info.State != StateRunning {
		t.Errorf("a refused resize left the sandbox %s", info.State)
	}
}
