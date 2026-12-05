package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pilldrops-oss/pilldrops/internal/auth/previewtoken"
	"github.com/pilldrops-oss/pilldrops/internal/runtime/runtimetest"
	"github.com/pilldrops-oss/pilldrops/internal/sandbox/daemon"
	"github.com/pilldrops-oss/pilldrops/internal/store"
)

// A standalone node is its own control plane for `pilldrops ssh`: the owner
// mints a port token with an API key, and the tunnel carries bytes to the
// guest port under that token alone.
func TestStandaloneTCPTunnel(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(t.Context(), filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, key, err := st.CreateKey(t.Context(), "owner", "default")
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := st.CreateKey(t.Context(), "stranger", "elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	fake := runtimetest.NewFake()
	fake.MultiPort = true
	d := daemon.New(daemon.Config{Runtime: fake, Store: daemon.StoreAdapter{S: st},
		SnapshotDir: filepath.Join(dir, "snap"), IdleTimeout: time.Hour, HardTTL: time.Hour})
	s := New(d, st)
	s.SetPreviewSecret([]byte(testPreviewSecret))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: s.Routes(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	base := "http://" + ln.Addr().String()

	sb, err := d.Create(context.Background(), daemon.CreateSpec{Template: "base", OrgID: "default"})
	if err != nil {
		t.Fatal(err)
	}
	port := echoListener(t)
	mint := func(bearer string) (int, string) {
		req, _ := http.NewRequestWithContext(t.Context(), "GET",
			base+"/v1/sandboxes/"+sb.ID+"/preview-token?port="+strconv.Itoa(port), nil)
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct{ Token string }
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out.Token
	}
	if code, _ := mint(other); code != http.StatusNotFound {
		t.Errorf("another org minted a token: %d, want 404", code)
	}
	code, tok := mint(key)
	if code != http.StatusOK || tok == "" {
		t.Fatalf("owner mint = %d %q", code, tok)
	}

	wsURL := "ws://" + ln.Addr().String() + "/tcp/" + sb.ID + "/" + strconv.Itoa(port)
	ws, _, err := websocket.DefaultDialer.Dial(wsURL+"?token="+tok, nil)
	if err != nil {
		t.Fatalf("tunnel with the minted token: %v", err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	payload := bytes.Repeat([]byte("ssh-"), 4096)
	if err := ws.WriteMessage(websocket.BinaryMessage, payload); err != nil {
		t.Fatal(err)
	}
	var got []byte
	for len(got) < len(payload) {
		_, b, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("read back after %d bytes: %v", len(got), err)
		}
		got = append(got, b...)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("bytes came back altered")
	}

	otherPort := previewtoken.Token([]byte(testPreviewSecret), sb.ID, port+1, "default")
	for name, q := range map[string]string{"no token": "", "token for another port": "?token=" + otherPort} {
		if c, resp, err := websocket.DefaultDialer.Dial(wsURL+q, nil); err == nil {
			_ = c.Close()
			t.Errorf("%s: tunnel opened", name)
		} else if resp == nil || resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: want a 404 refusal, got %v", name, err)
		}
	}
}
