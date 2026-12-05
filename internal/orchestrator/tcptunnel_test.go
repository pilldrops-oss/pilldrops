package orchestrator

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pilldrops-oss/pilldrops/internal/cluster"
	"github.com/pilldrops-oss/pilldrops/internal/store"
)

// tunnelServer is an orchestrator with one sandbox placed on a node that
// echoes whatever reaches its /tcp/ route.
func tunnelServer(t *testing.T, visibility string) (*Server, *httptest.Server, *atomic.Int32) {
	t.Helper()
	var opened atomic.Int32
	node := fakeTunnelNode(t, &opened)
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "tcp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := NewServer("fleet-key", "nodetoken")
	s.SetStore(st)
	if err := s.reg.Upsert(cluster.NodeUpsert{ID: "n1", URL: node.URL, Key: "kk"}, s.now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSandbox(t.Context(), store.SandboxRecord{
		ID: "sb1", OrgID: "u:one", Template: "base", State: "running", NodeID: "n1",
		CreatedBy: "key-1", Visibility: visibility, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	s.reg.Place("sb1", "n1")
	srv := httptest.NewServer(s.Routes())
	t.Cleanup(srv.Close)
	return s, srv, &opened
}

func dialTunnel(srv *httptest.Server, path string) (*websocket.Conn, *http.Response, error) {
	return websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, nil)
}

// The owner's port token carries bytes both ways, into a private sandbox
// that a public forward port refuses.
func TestTCPTunnelCarriesBytesIntoAPrivateSandbox(t *testing.T) {
	s, srv, opened := tunnelServer(t, "private")
	tok := s.previewToken(t.Context(), "sb1", 2222)

	ws, _, err := dialTunnel(srv, "/tcp/sb1/2222?token="+tok)
	if err != nil {
		t.Fatalf("tunnel refused with a valid token: %v", err)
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
	if n := opened.Load(); n != 1 {
		t.Fatalf("node saw %d tunnels, want 1", n)
	}
}

// The token is the only way in: none, one for another port, or one for
// another sandbox opens nothing, and a public sandbox is no exception.
func TestTCPTunnelNeedsATokenForThatPort(t *testing.T) {
	for _, vis := range []string{"private", "public"} {
		s, srv, opened := tunnelServer(t, vis)
		for name, path := range map[string]string{
			"no token":      "/tcp/sb1/2222",
			"other port":    "/tcp/sb1/2222?token=" + s.previewToken(t.Context(), "sb1", 8080),
			"other sandbox": "/tcp/sb1/2222?token=" + s.previewToken(t.Context(), "sb2", 2222),
			"bad port":      "/tcp/sb1/0?token=" + s.previewToken(t.Context(), "sb1", 0),
		} {
			ws, resp, err := dialTunnel(srv, path)
			if err == nil {
				_ = ws.Close()
				t.Errorf("%s, %s: tunnel opened", vis, name)
				continue
			}
			if resp == nil || resp.StatusCode == http.StatusSwitchingProtocols {
				t.Errorf("%s, %s: want an HTTP refusal, got %v", vis, name, err)
			}
		}
		if n := opened.Load(); n != 0 {
			t.Errorf("%s: node saw %d tunnels from refused requests", vis, n)
		}
	}
}
