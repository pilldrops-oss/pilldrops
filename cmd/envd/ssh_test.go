package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sshTestServer serves envd's SSH on a loopback port with home as the login
// home, and returns its address and a client key that home authorizes.
func sshTestServer(t *testing.T) (addr, home string, client ssh.Signer) {
	t.Helper()
	// Resolved, so a shell's $PWD (macOS: /private/var) matches it.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	client, err = ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "authorized_keys"),
		ssh.MarshalAuthorizedKey(client.PublicKey()), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := sshServerConfig(home)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSHConn(c, cfg, home)
		}
	}()
	return ln.Addr().String(), home, client
}

func sshDial(t *testing.T, addr string, key ssh.Signer) (*ssh.Client, error) {
	t.Helper()
	return ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User: "root", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // test server
	})
}

func TestSSHRunsCommandsWithTheirExitCode(t *testing.T) {
	addr, home, key := sshTestServer(t)
	c, err := sshDial(t, addr, key)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Output(`echo "$PWD $HOME"; exit 3`)
	var ee *ssh.ExitError
	if !errors.As(err, &ee) || ee.ExitStatus() != 3 {
		t.Fatalf("exit = %v, want status 3", err)
	}
	if want := home + " " + home + "\n"; string(out) != want {
		t.Errorf("output %q, want %q: a session starts in the login home", out, want)
	}
}

func TestSSHRefusesAKeyNotAuthorized(t *testing.T) {
	addr, _, _ := sshTestServer(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := sshDial(t, addr, stranger); err == nil {
		_ = c.Close()
		t.Fatal("a key missing from authorized_keys logged in")
	}
}

// Modern scp and every editor's file browser speak SFTP.
func TestSSHServesSFTP(t *testing.T) {
	addr, home, key := sshTestServer(t)
	c, err := sshDial(t, addr, key)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fs, err := sftp.NewClient(c)
	if err != nil {
		t.Fatalf("sftp subsystem: %v", err)
	}
	defer fs.Close()
	f, err := fs.Create(filepath.Join(home, "up.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if b, err := os.ReadFile(filepath.Join(home, "up.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("uploaded file = %q %v", b, err)
	}
}

// ssh -L, and how an editor reaches its own server inside the sandbox.
func TestSSHForwardsToAPortInside(t *testing.T) {
	addr, _, key := sshTestServer(t)
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		conn, err := echo.Accept()
		if err == nil {
			_, _ = io.Copy(conn, conn)
			_ = conn.Close()
		}
	}()
	c, err := sshDial(t, addr, key)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	port := echo.Addr().(*net.TCPAddr).Port
	conn, err := c.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("direct-tcpip: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, []byte("ping")) {
		t.Fatalf("forwarded read = %q %v", got, err)
	}
}

// The host key survives a restart, so known_hosts keeps matching.
func TestSSHHostKeyIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k", "host")
	a, err := sshHostKey(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := sshHostKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.PublicKey().Marshal(), b.PublicKey().Marshal()) {
		t.Fatal("a second start made a new host key")
	}
}
