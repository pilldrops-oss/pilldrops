package daemon

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	rt "github.com/pilldrops-oss/pilldrops/internal/runtime"
	"github.com/pilldrops-oss/pilldrops/internal/runtime/runtimetest"
)

// envGuest is a guest whose env holds ANTHROPIC_API_KEY until it boots with
// that variable blanked, and which records every command run in it.
type envGuest struct {
	rt.Instance
	keySet bool
	cmds   *[]string
	mu     *sync.Mutex
}

func (g envGuest) Exec(ctx context.Context, s rt.ExecSpec) (rt.ExecResult, error) {
	g.mu.Lock()
	*g.cmds = append(*g.cmds, s.Cmd)
	g.mu.Unlock()
	if strings.Contains(s.Cmd, "printenv") && g.keySet {
		return rt.ExecResult{Stdout: "ANTHROPIC_API_KEY\n"}, nil
	}
	return g.Instance.Exec(ctx, s)
}

// envRuntime boots envGuests; microVM makes it read env from files, as Firecracker does.
type envRuntime struct {
	*rebootFake
	microVM bool
	cmds    []string
	mu      sync.Mutex
}

func (e *envRuntime) Capabilities() rt.Caps {
	c := e.rebootFake.Capabilities()
	c.MemoryRestore = e.microVM
	return c
}

func (e *envRuntime) wrap(inst rt.Instance, spec rt.BootSpec, err error) (rt.Instance, error) {
	if err != nil {
		return nil, err
	}
	blank := false
	for _, kv := range spec.Template.Env {
		blank = blank || kv == "ANTHROPIC_API_KEY="
	}
	return envGuest{Instance: inst, keySet: !blank, cmds: &e.cmds, mu: &e.mu}, nil
}

func (e *envRuntime) Boot(ctx context.Context, spec rt.BootSpec) (rt.Instance, error) {
	inst, err := e.rebootFake.Boot(ctx, spec)
	return e.wrap(inst, spec, err)
}

func (e *envRuntime) Restore(ctx context.Context, snap rt.SnapshotRef, spec rt.BootSpec) (rt.Instance, error) {
	inst, err := e.rebootFake.Restore(ctx, snap, spec)
	return e.wrap(inst, spec, err)
}

func (e *envRuntime) Reboot(ctx context.Context, snap rt.SnapshotRef, spec rt.BootSpec) (rt.Instance, error) {
	inst, err := e.rebootFake.Reboot(ctx, snap, spec)
	return e.wrap(inst, spec, err)
}

// A container carries its env in itself, so a key found there means a reboot
// with it blanked; a microVM's files are edited in place.
func TestStripCredentialsRemovesAKeyTheGuestHolds(t *testing.T) {
	for _, microVM := range []bool{false, true} {
		e := &envRuntime{rebootFake: &rebootFake{Fake: runtimetest.NewFake()}, microVM: microVM}
		d := New(Config{Runtime: e, Store: newFakePersister(nil), IdleTimeout: time.Hour, HardTTL: time.Hour})
		ctx := t.Context()
		sb, err := d.Create(ctx, CreateSpec{Template: "base"})
		if err != nil {
			t.Fatal(err)
		}
		found, rebooted, err := d.StripCredentials(ctx, sb.ID, []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY"})
		if err != nil {
			t.Fatalf("microVM=%v: %v", microVM, err)
		}
		if len(found) != 1 || found[0] != "ANTHROPIC_API_KEY" {
			t.Errorf("microVM=%v: found %v, want the one key the guest holds", microVM, found)
		}
		e.rebootFake.mu.Lock()
		reboots := len(e.reboots)
		e.rebootFake.mu.Unlock()
		e.mu.Lock()
		edited := strings.Contains(strings.Join(e.cmds, "\n"), "/^ANTHROPIC_API_KEY=/d")
		e.mu.Unlock()
		if microVM && (rebooted || reboots != 0 || !edited) {
			t.Errorf("microVM: rebooted=%v reboots=%d edited=%v, want the env files edited and no reboot", rebooted, reboots, edited)
		}
		if !microVM && (!rebooted || reboots != 1) {
			t.Errorf("container: rebooted=%v reboots=%d, want one reboot with the key blank", rebooted, reboots)
		}
		if info, _ := d.Get(sb.ID); info.State != StateRunning {
			t.Errorf("microVM=%v: sandbox left %s", microVM, info.State)
		}
		again, _, err := d.StripCredentials(ctx, sb.ID, []string{"ANTHROPIC_API_KEY"})
		if !microVM && (err != nil || len(again) != 0) {
			t.Errorf("container: after the reboot the key is still there: %v %v", again, err)
		}
	}
}
