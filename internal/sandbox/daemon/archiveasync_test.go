package daemon

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/pilldrops-oss/pilldrops/internal/artifact"
	rt "github.com/pilldrops-oss/pilldrops/internal/runtime"
	"github.com/pilldrops-oss/pilldrops/internal/runtime/runtimetest"
	"github.com/pilldrops-oss/pilldrops/internal/templates"
)

// templateFake's captures name their template in meta.json, as a real
// engine's do, so a pause can archive them.
type templateFake struct{ *runtimetest.Fake }

func (f templateFake) Checkpoint(ctx context.Context, inst rt.Instance, dst rt.SnapshotRef) (rt.CheckpointInfo, error) {
	info, err := f.Fake.Checkpoint(ctx, inst, dst)
	if err == nil {
		err = os.WriteFile(filepath.Join(dst.Path, "meta.json"), []byte(`{"template":"t"}`), 0o600)
	}
	return info, err
}

// heldBlobs holds every upload until release closes, as a slow bucket does.
type heldBlobs struct {
	BlobStore
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (h *heldBlobs) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	h.once.Do(func() { close(h.started) })
	select {
	case <-h.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return h.BlobStore.Put(ctx, key, r, size)
}

// A pause answers without waiting for its upload, and the upload is recorded
// only for the pause it belongs to: after a resume it is left unused.
func TestAPauseDoesNotWaitForItsUpload(t *testing.T) {
	templates.SetDir(t.TempDir())
	t.Cleanup(func() { templates.SetDir("") })
	if err := os.MkdirAll(filepath.Join(templates.Dir(), "t"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templates.Dir(), "t", "rootfs.squashfs"), []byte("rootfs"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, resumeFirst := range []bool{false, true} {
		blobs, err := artifact.Open(artifact.KindFS, artifact.Options{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		held := &heldBlobs{BlobStore: blobs, started: make(chan struct{}), release: make(chan struct{})}
		d := New(Config{Runtime: templateFake{runtimetest.NewFake()}, Store: newFakePersister(nil),
			SnapshotDir: t.TempDir(), SnapshotArchive: &BlobArchive{Store: held},
			IdleTimeout: time.Hour, HardTTL: time.Hour})
		ctx := t.Context()
		sb, err := d.Create(ctx, CreateSpec{Template: "t", OrgID: "u:a", Timeout: -1})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- d.Pause(ctx, sb.ID) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the pause waited for its upload")
		}
		<-held.started
		if resumeFirst {
			if err := d.Resume(ctx, sb.ID); err != nil {
				t.Fatal(err)
			}
		}
		close(held.release)
		d.archives.Wait()
		got, _ := d.lookup(sb.ID)
		d.mu.Lock()
		archived := got.pauseArchive
		d.mu.Unlock()
		if resumeFirst && archived != "" {
			t.Errorf("a resumed sandbox took the upload of the pause it left: %q", archived)
		}
		if !resumeFirst && archived == "" {
			t.Error("the upload finished but the paused sandbox does not record it")
		}
	}
}
