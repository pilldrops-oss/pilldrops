package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"

	"github.com/creack/pty"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sshPort is where envd answers SSH (runtime.SSHPort; envd links no runtime
// package). The platform reaches it only through the owner's authenticated
// tunnel; inside, the user's own keys are the gate, so a sandbox on a shared
// network cannot walk in.
const sshPort = 2222

// startSSHServer serves SSH as envd's own user, keyed by ~/.ssh/authorized_keys.
// Not fatal: a guest that cannot write its host key keeps every other surface.
func startSSHServer() {
	home := sshHome()
	cfg, err := sshServerConfig(home)
	if err != nil {
		fmt.Fprintf(os.Stderr, "envd: ssh disabled: %v\n", err)
		return
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", ":"+strconv.Itoa(sshPort))
	if err != nil {
		fmt.Fprintf(os.Stderr, "envd: ssh disabled: %v\n", err)
		return
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSHConn(c, cfg, home)
		}
	}()
}

// sshHome is the login user's home: root's on a microVM, the run user's on Docker.
func sshHome() string {
	if h := os.Getenv("HOME"); h != "" && h != "/" {
		return h
	}
	return "/root"
}

func sshServerConfig(home string) (*ssh.ServerConfig, error) {
	signer, err := sshHostKey(filepath.Join(home, ".config", "pilldrops", "ssh_host_ed25519_key"))
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			// Read per login, so a key added with `pilldrops ssh` works at once.
			if authorizedKey(filepath.Join(home, ".ssh", "authorized_keys"), key) {
				return nil, nil
			}
			return nil, errors.New("key not in ~/.ssh/authorized_keys")
		},
	}
	cfg.AddHostKey(signer)
	return cfg, nil
}

// sshHostKey loads the host key, creating it once, so a client's known_hosts
// entry holds across restarts, pauses and forks.
func sshHostKey(path string) (ssh.Signer, error) {
	if b, err := os.ReadFile(path); err == nil {
		return ssh.ParsePrivateKey(b)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(priv)
}

func authorizedKey(path string, key ssh.PublicKey) bool {
	rest, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	want := key.Marshal()
	for len(rest) > 0 {
		var k ssh.PublicKey
		k, _, _, rest, err = ssh.ParseAuthorizedKey(rest)
		if err != nil {
			return false
		}
		if bytes.Equal(k.Marshal(), want) {
			return true
		}
	}
	return false
}

func serveSSHConn(c net.Conn, cfg *ssh.ServerConfig, home string) {
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		_ = c.Close()
		return
	}
	defer func() { _ = conn.Close() }()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		switch nc.ChannelType() {
		case "session":
			ch, chReqs, err := nc.Accept()
			if err != nil {
				continue
			}
			go serveSSHSession(ch, chReqs, home)
		case "direct-tcpip":
			go serveDirectTCPIP(nc)
		default:
			_ = nc.Reject(ssh.UnknownChannelType, "unsupported channel type")
		}
	}
}

// serveDirectTCPIP is `ssh -L` and what editors use to reach their own server
// in the sandbox: a stream to a host and port as seen from inside.
func serveDirectTCPIP(nc ssh.NewChannel) {
	var req struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(nc.ExtraData(), &req); err != nil {
		_ = nc.Reject(ssh.ConnectionFailed, "bad request")
		return
	}
	dst, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", net.JoinHostPort(req.Host, strconv.Itoa(int(req.Port))))
	if err != nil {
		_ = nc.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, chReqs, err := nc.Accept()
	if err != nil {
		_ = dst.Close()
		return
	}
	go ssh.DiscardRequests(chReqs)
	go func() { _, _ = io.Copy(ch, dst); _ = ch.CloseWrite() }()
	_, _ = io.Copy(dst, ch)
	_ = dst.Close()
	_ = ch.Close()
}

// serveSSHSession runs one shell, command or sftp subsystem.
func serveSSHSession(ch ssh.Channel, reqs <-chan *ssh.Request, home string) {
	defer func() { _ = ch.Close() }()
	var (
		env     []string
		winsize *pty.Winsize
		ptmx    *os.File
		mu      sync.Mutex
	)
	for req := range reqs {
		switch req.Type {
		case "env":
			var kv struct{ Name, Value string }
			if ssh.Unmarshal(req.Payload, &kv) == nil {
				env = append(env, kv.Name+"="+kv.Value)
			}
			_ = req.Reply(true, nil)
		case "pty-req":
			var p struct {
				Term          string
				Cols, Rows    uint32
				Width, Height uint32
				Modes         string
			}
			if ssh.Unmarshal(req.Payload, &p) != nil {
				_ = req.Reply(false, nil)
				continue
			}
			winsize = &pty.Winsize{Cols: uint16(p.Cols), Rows: uint16(p.Rows)} //nolint:gosec // terminal sizes fit
			env = append(env, "TERM="+p.Term)
			_ = req.Reply(true, nil)
		case "window-change":
			if len(req.Payload) >= 8 {
				mu.Lock()
				if ptmx != nil {
					_ = pty.Setsize(ptmx, &pty.Winsize{
						Cols: uint16(binary.BigEndian.Uint32(req.Payload)),     //nolint:gosec // terminal sizes fit
						Rows: uint16(binary.BigEndian.Uint32(req.Payload[4:])), //nolint:gosec // terminal sizes fit
					})
				}
				mu.Unlock()
			}
		case "subsystem":
			var s struct{ Name string }
			if ssh.Unmarshal(req.Payload, &s) != nil || s.Name != "sftp" {
				_ = req.Reply(false, nil)
				continue
			}
			_ = req.Reply(true, nil)
			srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(home))
			if err == nil {
				_ = srv.Serve()
			}
			sendExitStatus(ch, 0)
			return
		case "shell", "exec":
			var command struct{ Command string }
			if req.Type == "exec" && ssh.Unmarshal(req.Payload, &command) != nil {
				_ = req.Reply(false, nil)
				continue
			}
			_ = req.Reply(true, nil)
			cmd := sshCommand(command.Command, home, env)
			var code int
			if winsize != nil {
				mu.Lock()
				ptmx, code = startSSHPTY(cmd, winsize, ch)
				mu.Unlock()
				if ptmx != nil {
					code = waitSSHPTY(cmd, ptmx, ch)
				}
			} else {
				code = runSSHPiped(cmd, ch)
			}
			sendExitStatus(ch, code)
			return
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

// sshCommand is a login shell, as the web terminal starts, or the client's command under it.
func sshCommand(command, home string, extra []string) *exec.Cmd {
	shell := "/bin/bash"
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	cmd := exec.CommandContext(context.Background(), shell, "-l")
	if command != "" {
		cmd = exec.CommandContext(context.Background(), shell, "-lc", command)
	}
	// HOME is where authorized_keys lives, the run user's on Docker; exec keeps the last duplicate.
	cmd.Env = append(append(buildSessionEnv(nil), "HOME="+home), extra...)
	cmd.Dir = home
	return cmd
}

func startSSHPTY(cmd *exec.Cmd, ws *pty.Winsize, ch ssh.Channel) (*os.File, int) {
	ptmx, err := pty.StartWithSize(cmd, ws)
	if err != nil {
		_, _ = fmt.Fprintf(ch.Stderr(), "failed to start shell: %v\r\n", err)
		return nil, 1
	}
	return ptmx, 0
}

func waitSSHPTY(cmd *exec.Cmd, ptmx *os.File, ch ssh.Channel) int {
	go func() { _, _ = io.Copy(ptmx, ch) }()
	_, _ = io.Copy(ch, ptmx) // ends when the shell exits and the PTY closes
	code := exitCode(cmd.Wait())
	_ = ptmx.Close()
	return code
}

func runSSHPiped(cmd *exec.Cmd, ch ssh.Channel) int {
	cmd.Stdout = ch
	cmd.Stderr = ch.Stderr()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 1
	}
	if err := cmd.Start(); err != nil {
		_, _ = fmt.Fprintf(ch.Stderr(), "%v\n", err)
		return 127
	}
	go func() { _, _ = io.Copy(stdin, ch); _ = stdin.Close() }()
	return exitCode(cmd.Wait())
}

func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}

func sendExitStatus(ch ssh.Channel, code int) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)})) //nolint:gosec // exit codes are small
}
