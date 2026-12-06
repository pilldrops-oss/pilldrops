package daemon

import (
	"context"
	"fmt"
	"strings"
	"time"

	rt "github.com/pilldrops-oss/pilldrops/internal/runtime"
)

// StripCredentials removes the named variables from a sandbox's environment
// before the sandbox changes hands.
// Which names are set is asked of the guest, since only it sees the env it
// was created with. A microVM reads that env from files at every session, so
// they are edited; a container carries it in the container itself, so it
// boots again with them blank: files stay, processes restart.
func (d *Daemon) StripCredentials(ctx context.Context, id string, names []string) (found []string, rebooted bool, err error) {
	var probe strings.Builder
	for _, n := range names {
		fmt.Fprintf(&probe, `[ -n "$(printenv %s)" ] && echo %s; `, n, n)
	}
	res, err := d.Exec(ctx, id, rt.ExecSpec{Cmd: probe.String() + "true", Timeout: 30 * time.Second})
	if err != nil {
		return nil, false, fmt.Errorf("read the sandbox's env: %w", err)
	}
	found = strings.Fields(res.Stdout)
	if len(found) == 0 {
		return nil, false, nil
	}
	if d.cfg.Runtime.Capabilities().MemoryRestore {
		var del strings.Builder
		for _, n := range found {
			fmt.Fprintf(&del, ` -e '/^%s=/d' -e '/^export %s=/d'`, n, n)
		}
		cmd := "sed -i" + del.String() + " /etc/template.env /etc/profile.d/zz-pilldrops-env.sh 2>/dev/null; true"
		if _, err := d.Exec(ctx, id, rt.ExecSpec{Cmd: cmd, Timeout: 30 * time.Second}); err != nil {
			return found, false, fmt.Errorf("remove %s: %w", strings.Join(found, ", "), err)
		}
		return found, false, nil
	}
	if _, ok := d.cfg.Runtime.(rt.Rebooter); !ok {
		return found, false, fmt.Errorf("%w: this runtime cannot boot the sandbox again without %s", rt.ErrUnsupported, strings.Join(found, ", "))
	}
	if err := d.Pause(ctx, id); err != nil {
		return found, false, fmt.Errorf("pause to remove %s: %w", strings.Join(found, ", "), err)
	}
	if _, err := d.resume(ctx, id, &reboot{blankEnv: found}); err != nil {
		return found, false, fmt.Errorf("boot again without %s: %w", strings.Join(found, ", "), err)
	}
	return found, true, nil
}
