// otm-agent — openterm sidecar.
// multiplexes SSH connections and serves SFTP over framed stdio.
// It also runs in --supervise mode to monitor the main OpenTerm UI process.
// Rust creates the SSH service lazily, independently of the crash supervisor.
//
// protocol (newline-delimited JSON control messages over stdio):
//   -> {"op":"dial","id":"uuid","host":"...","port":22,"user":"...","auth":{...}}
//   <- {"id":"uuid","ok":true,"session":"sid"}  OR  {"id":"uuid","ok":false,"err":"..."}
//   -> {"op":"exec","session":"sid","cmd":"ls -la","pty":true,"cols":100,"rows":30}
//   <- {"session":"sid","chan":"cid","ok":true}
//   -> {"op":"write","chan":"cid","data":"base64..."}
//   <- {"chan":"cid","stream":"stdout","data":"base64..."}
//   -> {"op":"resize","chan":"cid","cols":120,"rows":40}
//   -> {"op":"sftp_ls","session":"sid","path":"/home"} -> {"entries":[...]}
//   -> {"op":"sftp_read","session":"sid","path":"/home/x"}
//   <- JSON metadata followed by a bounded MessagePack binary frame
//   -> {"op":"device_info","session":"sid"} -> {"hostname":"...","platform":"Linux"}
//   -> {"op":"sftp_get","session":"sid","remote":"/x","local":"/y"}
//   -> {"op":"close","chan":"cid"}
//   -> {"op":"disconnect","session":"sid"}
//
// why go: crypto/ssh is rock-solid, sftp support is clean, static binary ships
// with no runtime deps. we get parallel SSH session mux "for free" via goroutines.

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/pkg/sftp"
	"github.com/vmihailenco/msgpack/v5"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SSH/SFTP protocol and application entry point.

type Msg struct {
	Op                string          `json:"op,omitempty"`
	ID                string          `json:"id,omitempty"`
	Session           string          `json:"session,omitempty"`
	Chan              string          `json:"chan,omitempty"`
	Stream            string          `json:"stream,omitempty"`
	Host              string          `json:"host,omitempty"`
	Port              int             `json:"port,omitempty"`
	User              string          `json:"user,omitempty"`
	Auth              *AuthSpec       `json:"auth,omitempty"`
	Cmd               string          `json:"cmd,omitempty"`
	Pty               bool            `json:"pty,omitempty"`
	Cols              int             `json:"cols,omitempty"`
	Rows              int             `json:"rows,omitempty"`
	Path              string          `json:"path,omitempty"`
	Remote            string          `json:"remote,omitempty"`
	Local             string          `json:"local,omitempty"`
	Data              string          `json:"data,omitempty"`
	Ok                bool            `json:"ok,omitempty"`
	Err               string          `json:"err,omitempty"`
	Message           string          `json:"message,omitempty"`
	HostKey           string          `json:"host_key,omitempty"`
	Fingerprint       string          `json:"fingerprint,omitempty"`
	KnownHosts        string          `json:"known_hosts,omitempty"`
	KnownFingerprints []string        `json:"known_fingerprints,omitempty"`
	TrustHostKey      string          `json:"trust_host_key,omitempty"`
	ReplaceHostKey    bool            `json:"replace_host_key,omitempty"`
	SecretLen         int             `json:"secret_len,omitempty"`
	PayloadFormat     string          `json:"payload_format,omitempty"`
	PayloadLen        int             `json:"payload_len,omitempty"`
	Protocol          int             `json:"protocol,omitempty"`
	Entries           []FileEntry     `json:"entries,omitempty"`
	Hostname          string          `json:"hostname,omitempty"`
	Platform          string          `json:"platform,omitempty"`
	Metrics           *DeviceMetrics  `json:"metrics,omitempty"`
	Direction         string          `json:"direction,omitempty"`
	Changes           []SyncChange    `json:"changes,omitempty"`
	Raw               json.RawMessage `json:"-"`
	EditorData        []byte          `json:"-"`
}

type editorPayload struct {
	Data []byte `msgpack:"data"`
}

type AuthSpec struct {
	Kind       string `json:"kind"` // password | key | agent
	KeyPath    string `json:"key_path,omitempty"`
	Password   []byte `json:"-"`
	Passphrase []byte `json:"-"`
}

func (auth *AuthSpec) clear() {
	if auth == nil {
		return
	}
	clear(auth.Password)
	clear(auth.Passphrase)
	auth.Password = nil
	auth.Passphrase = nil
}

type FileEntry struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Mode uint32 `json:"mode"`
	Dir  bool   `json:"dir"`
	Mtim int64  `json:"mtim"`
}

type SyncChange struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
}

type Session struct {
	id        string
	client    *ssh.Client
	sftp      *sftp.Client
	agentConn io.Closer
	platform  string
	mu        sync.Mutex
	metricsMu sync.Mutex
	metrics   *linuxMetricsStream
}

type Channel struct {
	id      string
	session *ssh.Session
	stdin   io.WriteCloser
	failed  sync.Once
}

type Agent struct {
	mu       sync.Mutex
	sess     map[string]*Session
	channels map[string]channelEntry
	out      *json.Encoder
	outMu    sync.Mutex
}

type channelEntry struct {
	sessionID string
	channel   *Channel
}

type hostKeyChallenge struct {
	key               string
	fingerprint       string
	knownHosts        string
	knownFingerprints []string
	changed           bool
}

type unknownHostKeyError struct{}

func (unknownHostKeyError) Error() string { return "unknown SSH host key" }

func (a *Agent) send(m Msg) {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	_ = a.out.Encode(&m)
}

func (a *Agent) sendEditorPayload(m Msg, data []byte) {
	payload, err := msgpack.Marshal(editorPayload{Data: data})
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "encode editor payload: " + err.Error()})
		return
	}
	if len(payload) > maxEditorMsgpackFrame {
		a.send(Msg{ID: m.ID, Ok: false, Err: "editor payload exceeds the 272 MB frame limit"})
		return
	}
	m.PayloadFormat = "msgpack"
	m.PayloadLen = len(payload)
	a.outMu.Lock()
	defer a.outMu.Unlock()
	if err := a.out.Encode(&m); err != nil {
		return
	}
	_, _ = os.Stdout.Write(payload)
	_, _ = os.Stdout.Write([]byte{'\n'})
}

func (a *Agent) handle(m Msg) {
	switch m.Op {
	case "hello":
		a.send(Msg{ID: m.ID, Ok: true, Protocol: agentProtocolVersion})
	case "dial":
		a.dial(m)
	case "exec":
		a.exec(m)
	case "write":
		a.write(m)
	case "resize":
		a.resize(m)
	case "sftp_ls":
		a.sftpLs(m)
	case "sftp_read":
		a.sftpRead(m)
	case "sftp_write":
		a.sftpWrite(m)
	case "device_info":
		a.deviceInfo(m)
	case "device_metrics":
		a.deviceMetrics(m)
	case "sftp_get":
		a.sftpGet(m)
	case "sftp_put":
		a.sftpPut(m)
	case "sftp_get_tree":
		a.sftpGetTree(m)
	case "sftp_put_tree":
		a.sftpPutTree(m)
	case "sftp_sync_plan":
		a.sftpSyncPlan(m)
	case "sftp_sync_apply":
		a.sftpSyncApply(m)
	case "close":
		a.closeChan(m)
	case "disconnect":
		a.disconnect(m)
	default:
		a.send(Msg{ID: m.ID, Ok: false, Err: "unknown op: " + m.Op})
	}
}

func knownHostsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create .ssh directory: %w", err)
	}
	filename := filepath.Join(dir, "known_hosts")
	f, err := os.OpenFile(filename, os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return "", fmt.Errorf("open known_hosts: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("close known_hosts: %w", err)
	}
	return filename, nil
}

var knownHostsMu sync.Mutex

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	left = append([]string(nil), left...)
	right = append([]string(nil), right...)
	sort.Strings(left)
	sort.Strings(right)
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func replaceKnownHostKeys(filename, hostname string, oldKeys []knownhosts.KnownKey, newKey ssh.PublicKey) error {
	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()

	contents, err := os.ReadFile(filename)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(contents), "\r\n", "\n"), "\n")
	remove := make(map[int]string, len(oldKeys))
	for _, old := range oldKeys {
		if filepath.Clean(old.Filename) != filepath.Clean(filename) {
			return fmt.Errorf("refusing to replace a host key from another file")
		}
		remove[old.Line] = base64.StdEncoding.EncodeToString(old.Key.Marshal())
	}
	for lineNumber, encodedKey := range remove {
		if lineNumber < 1 || lineNumber > len(lines) {
			return fmt.Errorf("known_hosts changed while confirming the replacement")
		}
		found := false
		for _, field := range strings.Fields(lines[lineNumber-1]) {
			if field == encodedKey {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("known_hosts changed while confirming the replacement")
		}
	}

	updated := make([]string, 0, len(lines)+1)
	for i, line := range lines {
		if _, shouldRemove := remove[i+1]; shouldRemove || line == "" {
			continue
		}
		updated = append(updated, line)
	}
	updated = append(updated, knownhosts.Line([]string{knownhosts.Normalize(hostname)}, newKey))
	return os.WriteFile(filename, []byte(strings.Join(updated, "\n")+"\n"), 0o600)
}

func hostKeyCallback(filename, approvedKey string, replace bool, expectedFingerprints []string, challenge **hostKeyChallenge) (ssh.HostKeyCallback, error) {
	knownHostsMu.Lock()
	verifier, err := knownhosts.New(filename)
	knownHostsMu.Unlock()
	if err != nil {
		return nil, err
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := verifier(hostname, remote, key)
		if err == nil {
			return nil
		}
		var keyErr *knownhosts.KeyError
		if !errors.As(err, &keyErr) {
			return err
		}
		encoded := base64.StdEncoding.EncodeToString(key.Marshal())
		knownFingerprints := make([]string, 0, len(keyErr.Want))
		for _, known := range keyErr.Want {
			knownFingerprints = append(knownFingerprints, ssh.FingerprintSHA256(known.Key))
		}
		if len(keyErr.Want) != 0 {
			if approvedKey == encoded && replace && sameStrings(knownFingerprints, expectedFingerprints) {
				return replaceKnownHostKeys(filename, hostname, keyErr.Want, key)
			}
			*challenge = &hostKeyChallenge{
				key:               encoded,
				fingerprint:       ssh.FingerprintSHA256(key),
				knownHosts:        filename,
				knownFingerprints: knownFingerprints,
				changed:           true,
			}
			return unknownHostKeyError{}
		}
		if approvedKey == encoded {
			line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
			knownHostsMu.Lock()
			defer knownHostsMu.Unlock()
			f, openErr := os.OpenFile(filename, os.O_APPEND|os.O_WRONLY, 0o600)
			if openErr != nil {
				return openErr
			}
			if _, writeErr := fmt.Fprintln(f, line); writeErr != nil {
				_ = f.Close()
				return writeErr
			}
			return f.Close()
		}
		*challenge = &hostKeyChallenge{
			key:               encoded,
			fingerprint:       ssh.FingerprintSHA256(key),
			knownHosts:        filename,
			knownFingerprints: nil,
			changed:           false,
		}
		return unknownHostKeyError{}
	}, nil
}

func dialSSHAgent() (io.ReadWriteCloser, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock != "" {
		if strings.HasPrefix(strings.ToLower(sock), `\\.\pipe\`) {
			return os.OpenFile(sock, os.O_RDWR, 0)
		}
		return net.Dial("unix", sock)
	}
	if runtime.GOOS == "windows" {
		return os.OpenFile(`\\.\pipe\openssh-ssh-agent`, os.O_RDWR, 0)
	}
	return nil, fmt.Errorf("no SSH_AUTH_SOCK")
}

func (a *Agent) dial(m Msg) {
	knownHostsFile, err := knownHostsPath()
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	var challenge *hostKeyChallenge
	callback, err := hostKeyCallback(knownHostsFile, m.TrustHostKey, m.ReplaceHostKey, m.KnownFingerprints, &challenge)
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	cfg := &ssh.ClientConfig{
		User:            m.User,
		HostKeyCallback: callback,
		Timeout:         10 * time.Second,
	}
	if m.Auth == nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "no auth"})
		return
	}
	auth := m.Auth
	defer auth.clear()
	var agentConn io.ReadWriteCloser
	switch m.Auth.Kind {
	case "password":
		// x/crypto/ssh's public password API requires a string. Create that
		// unavoidable immutable copy only inside the authentication callback,
		// rather than retaining it for the entire dial attempt.
		cfg.Auth = []ssh.AuthMethod{ssh.PasswordCallback(func() (string, error) {
			return string(auth.Password), nil
		})}
	case "key":
		buf, err := os.ReadFile(m.Auth.KeyPath)
		if err != nil {
			a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
			return
		}
		defer clear(buf)
		var signer ssh.Signer
		if len(auth.Passphrase) != 0 {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(buf, auth.Passphrase)
		} else {
			signer, err = ssh.ParsePrivateKey(buf)
		}
		if err != nil {
			a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
			return
		}
		cfg.Auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	case "agent":
		agentConn, err = dialSSHAgent()
		if err != nil {
			a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
			return
		}
		cfg.Auth = []ssh.AuthMethod{ssh.PublicKeysCallback(agent.NewClient(agentConn).Signers)}
	default:
		a.send(Msg{ID: m.ID, Ok: false, Err: "bad auth kind"})
		return
	}

	addr := fmt.Sprintf("%s:%d", m.Host, m.Port)
	cli, err := ssh.Dial("tcp", addr, cfg)
	cfg.Auth = nil
	auth.clear()
	m.Auth = nil
	if err != nil {
		if agentConn != nil {
			_ = agentConn.Close()
		}
		if challenge != nil {
			a.send(Msg{Op: "host_key", ID: m.ID, Ok: false, HostKey: challenge.key, Fingerprint: challenge.fingerprint, KnownHosts: challenge.knownHosts, KnownFingerprints: challenge.knownFingerprints, ReplaceHostKey: challenge.changed})
			return
		}
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	sid := m.ID
	sess := &Session{id: sid, client: cli, agentConn: agentConn}
	a.mu.Lock()
	a.sess[sid] = sess
	a.mu.Unlock()
	a.send(Msg{ID: m.ID, Ok: true, Session: sid})
}

func (a *Agent) exec(m Msg) {
	s := a.getSess(m.Session)
	if s == nil {
		a.send(Msg{Chan: m.Chan, Ok: false, Err: "no such session"})
		return
	}
	sess, err := s.client.NewSession()
	if err != nil {
		a.send(Msg{Chan: m.Chan, Ok: false, Err: err.Error()})
		return
	}
	if m.Pty {
		modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
		if err := sess.RequestPty("xterm-256color", m.Rows, m.Cols, modes); err != nil {
			_ = sess.Close()
			a.send(Msg{Chan: m.Chan, Ok: false, Err: err.Error()})
			return
		}
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		a.send(Msg{Chan: m.Chan, Ok: false, Err: "open stdin: " + err.Error()})
		return
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		a.send(Msg{Chan: m.Chan, Ok: false, Err: "open stdout: " + err.Error()})
		return
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		_ = sess.Close()
		a.send(Msg{Chan: m.Chan, Ok: false, Err: "open stderr: " + err.Error()})
		return
	}

	cid := m.Chan
	if cid == "" {
		cid = fmt.Sprintf("c%d", time.Now().UnixNano())
	}
	ch := &Channel{id: cid, session: sess, stdin: stdin}

	if m.Cmd == "" {
		if err := sess.Shell(); err != nil {
			_ = sess.Close()
			a.send(Msg{Chan: cid, Ok: false, Err: err.Error()})
			return
		}
	} else {
		if err := sess.Start(m.Cmd); err != nil {
			_ = sess.Close()
			a.send(Msg{Chan: cid, Ok: false, Err: err.Error()})
			return
		}
	}
	a.mu.Lock()
	a.channels[cid] = channelEntry{sessionID: m.Session, channel: ch}
	a.mu.Unlock()
	a.send(Msg{Session: m.Session, Chan: cid, Ok: true})

	var output sync.WaitGroup
	output.Add(2)
	go func() {
		defer output.Done()
		a.pump(cid, "stdout", stdout)
	}()
	go func() {
		defer output.Done()
		a.pump(cid, "stderr", stderr)
	}()
	go func() {
		err := sess.Wait()
		output.Wait()
		a.removeChannel(cid)
		if err != nil {
			a.send(Msg{Chan: cid, Stream: "exit", Err: err.Error()})
		} else {
			a.send(Msg{Chan: cid, Stream: "exit", Ok: true})
		}
	}()
}

func (a *Agent) pump(cid, stream string, r io.Reader) {
	buf := make([]byte, 64*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			a.send(Msg{Chan: cid, Stream: stream, Data: base64.StdEncoding.EncodeToString(buf[:n])})
		}
		if err != nil {
			return
		}
	}
}

func (a *Agent) write(m Msg) {
	ch := a.findChan(m.Chan)
	if ch == nil {
		return
	}
	data, err := base64.StdEncoding.DecodeString(m.Data)
	if err != nil {
		return
	}
	n, err := ch.stdin.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		a.failChannel(ch, "write to SSH shell", err)
	}
}

func (a *Agent) resize(m Msg) {
	ch := a.findChan(m.Chan)
	if ch == nil {
		return
	}
	if err := ch.session.WindowChange(m.Rows, m.Cols); err != nil {
		a.failChannel(ch, "resize SSH shell", err)
	}
}

func (a *Agent) failChannel(ch *Channel, action string, err error) {
	ch.failed.Do(func() {
		a.send(Msg{Chan: ch.id, Stream: "error", Err: fmt.Sprintf("%s: %v", action, err)})
		a.removeChannel(ch.id)
		_ = ch.session.Close()
	})
}

func (a *Agent) closeChan(m Msg) {
	ch := a.findChan(m.Chan)
	if ch != nil {
		_ = ch.session.Close()
	}
	a.removeChannel(m.Chan)
}

func (a *Agent) disconnect(m Msg) {
	a.mu.Lock()
	s, ok := a.sess[m.Session]
	delete(a.sess, m.Session)
	for cid, entry := range a.channels {
		if entry.sessionID == m.Session {
			delete(a.channels, cid)
		}
	}
	a.mu.Unlock()
	if !ok {
		return
	}
	if s.sftp != nil {
		_ = s.sftp.Close()
	}
	_ = s.client.Close()
	if s.agentConn != nil {
		_ = s.agentConn.Close()
	}
	a.send(Msg{Session: m.Session, Ok: true})
}

func (a *Agent) ensureSftp(s *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sftp != nil {
		return nil
	}
	c, err := sftp.NewClient(s.client)
	if err != nil {
		return err
	}
	s.sftp = c
	return nil
}

func (a *Agent) sftpLs(m Msg) {
	s := a.getSess(m.Session)
	if s == nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "no session"})
		return
	}
	if err := a.ensureSftp(s); err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	requested := m.Path
	if requested == "" {
		requested = "."
	}
	// Ask the server for its canonical path. This avoids making assumptions
	// about the remote host from the client OS (notably Windows clients viewing
	// Unix servers, and vice versa).
	resolved, err := s.sftp.RealPath(requested)
	if err != nil {
		resolved = requested
	}
	fis, err := s.sftp.ReadDir(resolved)
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	out := make([]FileEntry, 0, len(fis))
	for _, fi := range fis {
		out = append(out, FileEntry{
			Name: fi.Name(), Size: fi.Size(), Mode: uint32(fi.Mode()),
			Dir: fi.IsDir(), Mtim: fi.ModTime().Unix(),
		})
	}
	a.send(Msg{ID: m.ID, Ok: true, Path: resolved, Entries: out})
}

// The editor switches to a cheaper rendering path above 4 MiB. Keep a much
// higher safety ceiling here so malformed requests cannot exhaust the agent.
const maxEditorFileSize = 256 * 1024 * 1024

func (a *Agent) sftpRead(m Msg) {
	s := a.getSess(m.Session)
	if s == nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "no session"})
		return
	}
	if err := a.ensureSftp(s); err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	f, err := s.sftp.Open(m.Path)
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxEditorFileSize+1))
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	if len(data) > maxEditorFileSize {
		a.send(Msg{ID: m.ID, Ok: false, Err: "file exceeds the 256 MB safety limit"})
		return
	}
	a.sendEditorPayload(Msg{ID: m.ID, Ok: true}, data)
}

func (a *Agent) sftpWrite(m Msg) {
	s := a.getSess(m.Session)
	if s == nil || a.ensureSftp(s) != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "sftp unavailable"})
		return
	}
	data := m.EditorData
	if data == nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "missing MessagePack editor payload"})
		return
	}
	tmp := fmt.Sprintf("%s.openterm-%d.tmp", m.Path, time.Now().UnixNano())
	f, err := s.sftp.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err == nil {
		var written int
		written, err = f.Write(data)
		if err == nil && written != len(data) {
			err = io.ErrShortWrite
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}
	if err == nil {
		err = s.sftp.PosixRename(tmp, m.Path)
		if err != nil {
			// Servers without posix-rename cannot replace atomically. Keep the
			// unavoidable target-missing window short and retry transient failures
			// before restoring the original file.
			backup := fmt.Sprintf("%s.openterm-%d.bak", m.Path, time.Now().UnixNano())
			hadOld := s.sftp.Rename(m.Path, backup) == nil
			for attempt := 0; attempt < 3; attempt++ {
				err = s.sftp.Rename(tmp, m.Path)
				if err == nil {
					break
				}
				time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
			}
			if err != nil && hadOld {
				_ = s.sftp.Rename(backup, m.Path)
			} else if hadOld {
				_ = s.sftp.Remove(backup)
			}
		}
	}
	if err != nil {
		_ = s.sftp.Remove(tmp)
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	a.send(Msg{ID: m.ID, Ok: true})
}

func remoteOutput(client *ssh.Client, command string) (string, error) {
	session, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	out, err := session.Output(command)
	return strings.TrimSpace(string(out)), err
}

func (a *Agent) deviceInfo(m Msg) {
	s := a.getSess(m.Session)
	if s == nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "no session"})
		return
	}
	hostname, hostErr := remoteOutput(s.client, "hostname")
	s.mu.Lock()
	platform := s.platform
	s.mu.Unlock()
	if platform == "" {
		if version, err := remoteOutput(s.client, "cmd.exe /d /c ver"); err == nil && strings.Contains(strings.ToLower(version), "windows") {
			platform = "Windows"
		} else if uname, err := remoteOutput(s.client, "uname -s"); err == nil && uname != "" {
			platform = uname
		} else {
			platform = "Unknown"
		}
		s.mu.Lock()
		s.platform = platform
		s.mu.Unlock()
	}
	if hostErr != nil || hostname == "" {
		hostname = "unknown host"
	}
	a.send(Msg{ID: m.ID, Ok: true, Hostname: hostname, Platform: platform})
}

func (a *Agent) sftpGet(m Msg) {
	s := a.getSess(m.Session)
	if s == nil || a.ensureSftp(s) != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "sftp unavailable"})
		return
	}
	info, err := s.sftp.Stat(m.Remote)
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	if err := copyRemoteToLocal(s.sftp, m.Remote, m.Local); err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	a.send(Msg{ID: m.ID, Ok: true, Message: fmt.Sprintf("%d bytes", info.Size())})
}

func (a *Agent) sftpPut(m Msg) {
	s := a.getSess(m.Session)
	if s == nil || a.ensureSftp(s) != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "sftp unavailable"})
		return
	}
	info, err := os.Stat(m.Local)
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	if err := copyLocalToRemote(s.sftp, m.Local, m.Remote); err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	a.send(Msg{ID: m.ID, Ok: true, Message: fmt.Sprintf("%d bytes", info.Size())})
}

const transferWorkers = 6

type transferJob struct {
	local  string
	remote string
	size   int64
	dir    bool
}

func runTransferJobs(jobs []transferJob, work func(transferJob) error) error {
	queue := make(chan transferJob)
	errCh := make(chan error, 1)
	var wg sync.WaitGroup
	workerCount := min(transferWorkers, len(jobs))
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range queue {
				if err := work(job); err != nil {
					select {
					case errCh <- err:
					default:
					}
				}
			}
		}()
	}
	for _, job := range jobs {
		queue <- job
	}
	close(queue)
	wg.Wait()
	select {
	case err := <-errCh:
		return err
	default:
		return nil
	}
}

func (a *Agent) sftpGetTree(m Msg) {
	s := a.getSess(m.Session)
	if s == nil || a.ensureSftp(s) != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "sftp unavailable"})
		return
	}
	jobs := make([]transferJob, 0)
	err := walkRemoteTree(s.sftp, m.Remote, func(remote, relative string, info os.FileInfo) error {
		local, err := localTreePath(relative)
		if err != nil {
			return err
		}
		jobs = append(jobs, transferJob{remote: remote, local: local, size: info.Size(), dir: info.IsDir()})
		return nil
	})
	if err != nil {
		a.send(Msg{ID: m.ID, Err: err.Error()})
		return
	}
	root, err := openDownloadRoot(m.Local)
	if err != nil {
		a.send(Msg{ID: m.ID, Err: err.Error()})
		return
	}
	defer root.Close()
	for _, job := range jobs {
		if job.dir {
			if err := root.MkdirAll(job.local, 0o755); err != nil {
				a.send(Msg{ID: m.ID, Err: err.Error()})
				return
			}
		}
	}
	if err := runTransferJobs(jobs, func(job transferJob) error {
		if job.dir {
			return nil
		}
		return copyRemoteToRoot(s.sftp, job.remote, root, job.local)
	}); err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	count, total := 0, int64(0)
	for _, job := range jobs {
		if !job.dir {
			count++
			total += job.size
		}
	}
	a.send(Msg{ID: m.ID, Ok: true, Message: fmt.Sprintf("downloaded %d files (%d bytes)", count, total)})
}

func (a *Agent) sftpPutTree(m Msg) {
	s := a.getSess(m.Session)
	if s == nil || a.ensureSftp(s) != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "sftp unavailable"})
		return
	}
	jobs := make([]transferJob, 0)
	err := filepath.Walk(m.Local, func(name string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			if os.IsPermission(walkErr) && filepath.Clean(name) != filepath.Clean(m.Local) {
				if info != nil && info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			return walkErr
		}
		rel, err := filepath.Rel(m.Local, name)
		if err != nil {
			return err
		}
		remote, err := remoteTreePath(m.Remote, filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		if info.IsDir() {
			jobs = append(jobs, transferJob{remote: remote, dir: true})
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		jobs = append(jobs, transferJob{local: name, remote: remote, size: info.Size()})
		return nil
	})
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	if err := runTransferJobs(jobs, func(job transferJob) error {
		if job.dir {
			return s.sftp.MkdirAll(job.remote)
		}
		return copyLocalToRemote(s.sftp, job.local, job.remote)
	}); err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	count, total := 0, int64(0)
	for _, job := range jobs {
		if !job.dir {
			count++
			total += job.size
		}
	}
	a.send(Msg{ID: m.ID, Ok: true, Message: fmt.Sprintf("uploaded %d files (%d bytes)", count, total)})
}

type manifestItem struct {
	size    int64
	modTime int64
}

func localManifest(root string) (map[string]manifestItem, error) {
	out := map[string]manifestItem{}
	err := filepath.Walk(root, func(name string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			if os.IsPermission(walkErr) && filepath.Clean(name) != filepath.Clean(root) {
				if info != nil && info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			return walkErr
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = manifestItem{
			size:    info.Size(),
			modTime: info.ModTime().Unix(),
		}
		return nil
	})
	if os.IsNotExist(err) {
		return out, nil
	}
	return out, err
}

func remoteManifest(client *sftp.Client, root string) (map[string]manifestItem, error) {
	out := map[string]manifestItem{}
	err := walkRemoteTree(client, root, func(_, relative string, info os.FileInfo) error {
		if info.Mode().IsRegular() {
			out[relative] = manifestItem{size: info.Size(), modTime: info.ModTime().Unix()}
		}
		return nil
	})
	return out, err
}

func syncPlan(local, remote map[string]manifestItem, direction string) []SyncChange {
	source, dest := local, remote
	if direction == "remote_to_local" {
		source, dest = remote, local
	}
	changes := make([]SyncChange, 0)
	for name, src := range source {
		dst, exists := dest[name]
		kind := "add"
		if exists {
			if dst.size == src.size && dst.modTime == src.modTime {
				continue
			}
			kind = "update"
		}
		changes = append(changes, SyncChange{Path: name, Kind: kind, Size: src.size})
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes
}

func (a *Agent) syncState(m Msg) (*Session, []SyncChange, error) {
	s := a.getSess(m.Session)
	if s == nil {
		return nil, nil, fmt.Errorf("no session")
	}
	if err := a.ensureSftp(s); err != nil {
		return nil, nil, err
	}
	localInfo, localStatErr := os.Stat(m.Local)
	if localStatErr != nil && !(m.Direction == "remote_to_local" && os.IsNotExist(localStatErr)) {
		return nil, nil, localStatErr
	}
	if localStatErr == nil && !localInfo.IsDir() {
		return nil, nil, fmt.Errorf("local sync path is not a directory")
	}
	remoteInfo, remoteStatErr := s.sftp.Stat(m.Remote)
	if remoteStatErr != nil && !(m.Direction == "local_to_remote" && os.IsNotExist(remoteStatErr)) {
		return nil, nil, remoteStatErr
	}
	if remoteStatErr == nil && !remoteInfo.IsDir() {
		return nil, nil, fmt.Errorf("remote sync path is not a directory")
	}
	local, err := localManifest(m.Local)
	if err != nil {
		return nil, nil, err
	}
	remote := map[string]manifestItem{}
	if remoteStatErr == nil {
		remote, err = remoteManifest(s.sftp, m.Remote)
		if err != nil {
			return nil, nil, err
		}
	}
	return s, syncPlan(local, remote, m.Direction), nil
}

func (a *Agent) sftpSyncPlan(m Msg) {
	_, changes, err := a.syncState(m)
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	a.send(Msg{ID: m.ID, Ok: true, Changes: changes})
}

func (a *Agent) sftpSyncApply(m Msg) {
	s, changes, err := a.syncState(m)
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	jobs := make([]transferJob, 0, len(changes))
	for _, change := range changes {
		local, err := localTreePath(change.Path)
		if err != nil {
			a.send(Msg{ID: m.ID, Err: err.Error()})
			return
		}
		remote, err := remoteTreePath(m.Remote, change.Path)
		if err != nil {
			a.send(Msg{ID: m.ID, Err: err.Error()})
			return
		}
		jobs = append(jobs, transferJob{
			local:  local,
			remote: remote,
			size:   change.Size,
		})
	}
	var root *os.Root
	if m.Direction == "remote_to_local" {
		root, err = openDownloadRoot(m.Local)
		if err != nil {
			a.send(Msg{ID: m.ID, Err: err.Error()})
			return
		}
		defer root.Close()
	}
	err = runTransferJobs(jobs, func(job transferJob) error {
		if root != nil {
			return copyRemoteToRoot(s.sftp, job.remote, root, job.local)
		}
		return copyLocalToRemote(s.sftp, filepath.Join(m.Local, job.local), job.remote)
	})
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: err.Error()})
		return
	}
	a.send(Msg{ID: m.ID, Ok: true, Message: fmt.Sprintf("synced %d files", len(changes))})
}

func copyRemoteToLocal(client *sftp.Client, remote, local string) error {
	info, err := client.Stat(remote)
	if err != nil {
		return err
	}
	src, err := client.Open(remote)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return err
	}
	dst, err := os.Create(local)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Timestamp preservation makes later metadata previews instant. Treat it as
	// best-effort because a few SFTP servers/filesystems forbid setting times.
	_ = os.Chtimes(local, info.ModTime(), info.ModTime())
	return nil
}

func copyLocalToRemote(client *sftp.Client, local, remote string) error {
	info, err := os.Stat(local)
	if err != nil {
		return err
	}
	src, err := os.Open(local)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := client.MkdirAll(path.Dir(remote)); err != nil {
		return err
	}
	dst, err := client.Create(remote)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	_ = client.Chtimes(remote, info.ModTime(), info.ModTime())
	return nil
}

func (a *Agent) getSess(id string) *Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sess[id]
}

func (a *Agent) findChan(cid string) *Channel {
	a.mu.Lock()
	defer a.mu.Unlock()
	if entry, ok := a.channels[cid]; ok {
		return entry.channel
	}
	return nil
}

func (a *Agent) removeChannel(cid string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.channels, cid)
}

const (
	agentProtocolVersion  = 6
	maxControlFrame       = 8 * 1024 * 1024
	maxEditorMsgpackFrame = 272 * 1024 * 1024
	maxSecretSize         = 1024 * 1024
)

func readControlLine(reader *bufio.Reader) ([]byte, error) {
	line := make([]byte, 0, 4096)
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(line)+len(fragment) > maxControlFrame {
			clear(line)
			return nil, fmt.Errorf("control frame exceeds %d bytes", maxControlFrame)
		}
		line = append(line, fragment...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			clear(line)
			return nil, err
		}
		return bytes.TrimSpace(line), nil
	}
}

func readControlMessage(reader *bufio.Reader) (Msg, error) {
	var message Msg
	line, err := readControlLine(reader)
	if err != nil {
		return message, err
	}
	defer clear(line)
	if err := json.Unmarshal(line, &message); err != nil {
		return message, fmt.Errorf("parse: %w", err)
	}
	if message.SecretLen < 0 || message.SecretLen > maxSecretSize {
		return message, fmt.Errorf("invalid secret length %d", message.SecretLen)
	}
	if message.SecretLen > 0 {
		secret := make([]byte, message.SecretLen)
		if _, err := io.ReadFull(reader, secret); err != nil {
			clear(secret)
			return message, fmt.Errorf("read secret frame: %w", err)
		}
		terminator, err := reader.ReadByte()
		if err != nil || terminator != '\n' {
			clear(secret)
			return message, fmt.Errorf("invalid secret frame terminator")
		}
		if message.Auth == nil {
			clear(secret)
			return message, fmt.Errorf("secret frame without authentication")
		}
		switch message.Auth.Kind {
		case "password":
			message.Auth.Password = secret
		case "key":
			message.Auth.Passphrase = secret
		default:
			clear(secret)
			return message, fmt.Errorf("unexpected secret for %q authentication", message.Auth.Kind)
		}
	}
	if message.PayloadLen < 0 || message.PayloadLen > maxEditorMsgpackFrame {
		return message, fmt.Errorf("invalid editor payload length %d", message.PayloadLen)
	}
	if message.PayloadLen > 0 {
		if message.PayloadFormat != "msgpack" {
			return message, fmt.Errorf("unsupported editor payload format %q", message.PayloadFormat)
		}
		frame := make([]byte, message.PayloadLen)
		if _, err := io.ReadFull(reader, frame); err != nil {
			clear(frame)
			return message, fmt.Errorf("read editor payload: %w", err)
		}
		terminator, err := reader.ReadByte()
		if err != nil || terminator != '\n' {
			clear(frame)
			return message, fmt.Errorf("invalid editor payload terminator")
		}
		var payload editorPayload
		if err := msgpack.Unmarshal(frame, &payload); err != nil {
			clear(frame)
			return message, fmt.Errorf("decode editor payload: %w", err)
		}
		clear(frame)
		message.EditorData = payload.Data
	}
	return message, nil
}

func main() {
	if err := disableCrashDumps(); err != nil {
		log.Fatal("disable crash dumps: ", err)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--crash-handler-version":
			fmt.Println("openterm-crash-handler/2")
			return
		case "--supervise":
			os.Exit(supervisorMain(os.Args[2:]))
		case "--crash-report":
			os.Exit(crashReporterMain(os.Args[2:]))
		}
	}
	a := &Agent{
		sess:     map[string]*Session{},
		channels: map[string]channelEntry{},
		out:      json.NewEncoder(os.Stdout),
	}
	workers := make(chan struct{}, 64)
	var requests sync.WaitGroup
	reader := bufio.NewReaderSize(os.Stdin, 64*1024)
	for {
		m, err := readControlMessage(reader)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			a.send(Msg{Ok: false, Err: err.Error()})
			if strings.Contains(err.Error(), "secret frame") ||
				strings.Contains(err.Error(), "control frame") ||
				strings.Contains(err.Error(), "editor payload") {
				break
			}
			continue
		}
		workers <- struct{}{}
		requests.Add(1)
		go func() {
			defer func() { <-workers }()
			defer requests.Done()
			defer m.Auth.clear()
			defer clear(m.EditorData)
			a.handle(m)
		}()
	}
	requests.Wait()
}

// Crash supervision and diagnostic reports.

const diagnosticLimit = 64 * 1024

// A writer, rather than StderrPipe, lets Cmd.Wait reap the child and drain the
// pipe together. WaitDelay handles a descendant that inherited stderr.
type diagnosticTail struct {
	mu        sync.Mutex
	data      []byte
	truncated bool
}

func (tail *diagnosticTail) Write(data []byte) (int, error) {
	tail.mu.Lock()
	defer tail.mu.Unlock()
	n := len(data)
	if len(tail.data)+n > diagnosticLimit {
		tail.truncated = true
	}
	if n >= diagnosticLimit {
		tail.data = append(tail.data[:0], data[n-diagnosticLimit:]...)
	} else {
		drop := len(tail.data) + n - diagnosticLimit
		if drop > 0 {
			tail.data = append(tail.data[:0], tail.data[drop:]...)
		}
		tail.data = append(tail.data, data...)
	}
	return n, nil
}

func (tail *diagnosticTail) text() string {
	tail.mu.Lock()
	defer tail.mu.Unlock()
	text := strings.ToValidUTF8(string(tail.data), "�")
	if tail.truncated {
		text = "[Earlier diagnostics omitted; last 64 KiB retained.]\n" + text
	}
	return text
}

type supervisedExit struct {
	started     time.Time
	ended       time.Time
	pid         int
	exitCode    int
	status      string
	diagnostics string
	failed      bool
}

func watchCommand(cmd *exec.Cmd) supervisedExit {
	tail := &diagnosticTail{}
	cmd.Stdin = nil
	cmd.Stdout = io.Discard // Never record terminal/agent protocol contents.
	cmd.Stderr = tail
	cmd.WaitDelay = 2 * time.Second
	prepareCrashCommand(cmd)
	result := supervisedExit{started: time.Now(), exitCode: -1}
	if err := cmd.Start(); err != nil {
		result.status = "Could not start OpenTerm: " + err.Error()
		result.failed = true
	} else {
		result.pid = cmd.Process.Pid
		err := cmd.Wait()
		result.exitCode = cmd.ProcessState.ExitCode()
		result.status = cmd.ProcessState.String()
		// ErrWaitDelay can follow a successful GUI shutdown if a descendant
		// kept stderr open. It does not mean OpenTerm crashed.
		result.failed = !cmd.ProcessState.Success()
		if err != nil && !errors.Is(err, exec.ErrWaitDelay) && result.failed {
			result.status = err.Error()
		}
	}
	result.ended = time.Now()
	result.diagnostics = tail.text()
	return result
}

func (result supervisedExit) report(version string) string {
	diagnostics := result.diagnostics
	if strings.TrimSpace(diagnostics) == "" {
		diagnostics = "No Rust diagnostics were emitted. A native exception, signal, or forced termination may not provide a Rust backtrace.\n"
	}
	return fmt.Sprintf("OpenTerm crash report\nVersion: %s\nPlatform: %s/%s\nProcess ID: %d\nStarted (UTC): %s\nStopped (UTC): %s\nRuntime: %s\nExit code: %d (0x%08X)\nStatus: %s\n\nDiagnostics:\n%s\n\nThis report contains process diagnostics only. Environment variables, terminal contents, and SSH authentication frames are not collected. Nothing was uploaded.\n",
		version, runtime.GOOS, runtime.GOARCH, result.pid, result.started.UTC().Format(time.RFC3339Nano), result.ended.UTC().Format(time.RFC3339Nano), result.ended.Sub(result.started).Round(time.Millisecond), result.exitCode, uint32(result.exitCode), result.status, diagnostics)
}

func crashDirectory() (string, error) {
	if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		return filepath.Join(home, "Library", "Logs", "OpenTerm"), err
	}
	if runtime.GOOS != "windows" {
		state := os.Getenv("XDG_STATE_HOME")
		if !filepath.IsAbs(state) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			state = filepath.Join(home, ".local", "state")
		}
		return filepath.Join(state, "openterm", "crashes"), nil
	}
	cache, err := os.UserCacheDir()
	return filepath.Join(cache, "openterm", "crashes"), err
}

func saveCrashReport(directory, report string) (string, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(directory, "crash-"+time.Now().UTC().Format("20060102T150405.000Z")+"-*.log")
	if err != nil {
		return "", err
	}
	path := file.Name()
	if _, err = io.WriteString(file, report); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return filepath.Abs(path)
}

func persistCrashReport(directory, report string) (string, error) {
	path, first := saveCrashReport(directory, report)
	if first == nil {
		return path, nil
	}
	// A private temporary directory remains usable when a profile is read-only.
	fallback, err := os.MkdirTemp("", "openterm-crashes-")
	if err != nil {
		return "", fmt.Errorf("save crash log: %v; fallback: %w", first, err)
	}
	path, err = saveCrashReport(fallback, report)
	if err != nil {
		return "", fmt.Errorf("save crash log: %v; fallback: %w", first, err)
	}
	return path, nil
}

func supervisorMain(args []string) int {
	flags := flag.NewFlagSet("OpenTerm crash supervisor", flag.ContinueOnError)
	app := flags.String("app", "", "OpenTerm executable")
	version := flags.String("version", "unknown", "OpenTerm version")
	settings := flags.String("settings", "", "OpenTerm settings INI")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if !filepath.IsAbs(*app) {
		fmt.Fprintln(os.Stderr, "supervisor requires an absolute OpenTerm path")
		return 2
	}
	markerDir, err := os.MkdirTemp("", "openterm-shutdown-")
	if err != nil {
		emergencyCrashNotification("OpenTerm could not start crash monitoring: " + err.Error())
		return 1
	}
	markerPath := filepath.Join(markerDir, "clean-exit")
	defer os.Remove(markerDir)
	defer os.Remove(markerPath)
	cmd := exec.Command(*app, append([]string{"--otm-supervised", "--otm-clean-exit", markerPath}, flags.Args()...)...)
	result := watchCommand(cmd)
	confirmShutdown(&result, markerPath)
	if !result.failed {
		return 0
	}
	report := result.report(*version)
	directory, err := crashDirectory()
	if err != nil {
		directory = filepath.Join(os.TempDir(), "openterm-crashes")
	}
	path, err := persistCrashReport(directory, report)
	if err != nil {
		message := "OpenTerm closed unexpectedly.\n\n" + result.status + "\n\nThe crash log could not be saved: " + err.Error()
		fmt.Fprintln(os.Stderr, message)
		emergencyCrashNotification(message)
		return 1
	}
	// The reporter is another Go agent process, independent of Rust and OpenGL.
	agent, err := os.Executable()
	if err != nil {
		emergencyCrashNotification("Crash log saved to: " + path)
		return 1
	}
	reporter := exec.Command(agent, "--crash-report", path, "--settings", *settings)
	prepareCrashCommand(reporter)
	reporter.Stdout = io.Discard
	reporter.Stderr = io.Discard
	if err := reporter.Run(); err != nil {
		emergencyCrashNotification("OpenTerm closed unexpectedly.\n\n" + result.status + "\n\nCrash log saved to:\n" + path)
	}
	return 1
}

// These are the same font files embedded by the Rust UI, kept in one place.
//
//go:embed fonts/Inter-Regular.ttf
var crashInter []byte

//go:embed fonts/Inter-Medium.ttf
var crashInterMedium []byte

//go:embed fonts/JetBrainsMono-Regular.ttf
var crashMono []byte

type crashPalette struct{ bg, border, fg, muted, red, button, hover uint32 }

func crashColors(settings string) crashPalette {
	p := crashPalette{0x111214, 0x2b2d32, 0xd8dbdf, 0x8a8f97, 0xd65c5c, 0x18191c, 0x1e1f23}
	if settings == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			settings = filepath.Join(dir, "openterm", "settings.ini")
		}
	}
	f, err := os.Open(settings)
	if err != nil {
		return p
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 64*1024))
	section := ""
	for scanner.Scan() {
		line := strings.ToLower(strings.TrimSpace(scanner.Text()))
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok && (section == "[appearance]" || section == "") && strings.TrimSpace(key) == "theme" && strings.Trim(strings.TrimSpace(value), "\"'") == "light" {
			p = crashPalette{0xf0f2f5, 0xb9bfc9, 0x1d222a, 0x555d69, 0xb42f38, 0xe6e9ee, 0xdce0e6}
		}
	}
	return p
}
func readCrashReport(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("crash log is not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 256*1024+1))
	if err != nil {
		return "", err
	}
	if len(data) > 256*1024 || !bytes.HasPrefix(data, []byte("OpenTerm crash report\n")) {
		return "", errors.New("invalid or oversized crash report")
	}
	return strings.ToValidUTF8(string(data), "�"), nil
}
func crashReporterMain(args []string) int {
	if len(args) == 0 {
		return 2
	}
	path, err := filepath.Abs(args[0])
	if err != nil {
		return 2
	}
	flags := flag.NewFlagSet("OpenTerm crash notification", flag.ContinueOnError)
	settings := flags.String("settings", "", "settings INI")
	if flags.Parse(args[1:]) != nil {
		return 2
	}
	report, err := readCrashReport(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err = showCrashWindow(path, report, crashColors(*settings)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func confirmShutdown(result *supervisedExit, markerPath string) {
	if result.failed {
		return
	}
	marker, err := os.ReadFile(markerPath)
	if err != nil || string(marker) != "OpenTerm clean shutdown\n" {
		result.failed = true
		result.status += "; normal shutdown was not confirmed (process ended or was terminated unexpectedly)"
	}
}

// Desktop tools are optional on Unix. Always leave the actual path on stderr
// too, so headless machines still have a useful diagnostic.
func unixCrashNotification(message string) {
	fmt.Fprintln(os.Stderr, message)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var commands [][]string
	if runtime.GOOS == "darwin" {
		commands = [][]string{{"osascript", "-e", `on run argv`, "-e", `display alert "OpenTerm closed unexpectedly" message (item 1 of argv) as critical`, "-e", "end run", message}}
	} else {
		commands = [][]string{{"zenity", "--error", "--no-markup", "--title=OpenTerm closed unexpectedly", "--text=" + message}, {"kdialog", "--error", message, "--title", "OpenTerm closed unexpectedly"}, {"notify-send", "OpenTerm closed unexpectedly", message}}
	}
	for _, args := range commands {
		path, err := exec.LookPath(args[0])
		if err != nil {
			continue
		}
		cmd := exec.CommandContext(ctx, path, args[1:]...)
		if cmd.Run() == nil {
			return
		}
	}
}

// Host metrics collection.

type NetworkCounters struct {
	Name        string `json:"name"`
	Received    uint64 `json:"received"`
	Transmitted uint64 `json:"transmitted"`
}

type DiskUsage struct {
	Mount     string `json:"mount"`
	Total     uint64 `json:"total"`
	Available uint64 `json:"available"`
}

type DeviceMetrics struct {
	CPUTotal        *uint64           `json:"cpu_total,omitempty"`
	CPUIdle         *uint64           `json:"cpu_idle,omitempty"`
	CPUPercent      *float32          `json:"cpu_percent,omitempty"`
	MemoryTotal     *uint64           `json:"memory_total,omitempty"`
	MemoryAvailable *uint64           `json:"memory_available,omitempty"`
	Networks        []NetworkCounters `json:"networks,omitempty"`
	Disks           []DiskUsage       `json:"disks,omitempty"`
	Connections     *uint64           `json:"connections,omitempty"`
}

// One named Linux collector waits for requests without writing into the PTY.
// The label is literal and silent; the 15-byte comm name also fits btop's name view.
var linuxMetricsCommand = singleLineScript(`: "OpenTerm Metrics"
printf '%s' OpenTermMetrics 2>/dev/null > /proc/$$/comm || :
export LC_ALL=C
while IFS= read -r request; do
[ "$request" = sample ] || break
awk '/^cpu / {t=0;for(i=2;i<=9;i++)t+=$i;printf "cpu %.0f %.0f\n",t,$5+$6}' /proc/stat 2>/dev/null
awk '/^MemTotal:/{t=$2}/^MemAvailable:/{a=$2;have=1}/^MemFree:/{f=$2}/^Buffers:/{b=$2}/^Cached:/{c=$2}/^SReclaimable:/{r=$2}/^Shmem:/{s=$2}END{if(!have)a=f+b+c+r-s;if(t>0)printf "memory %.0f %.0f\n",t*1024,a*1024}' /proc/meminfo 2>/dev/null
awk 'NR>2{gsub(":"," ");if($1!="lo")printf "net %s %.0f %.0f\n",$1,$2,$10}' /proc/net/dev 2>/dev/null
df -Pk -x tmpfs -x devtmpfs 2>/dev/null | awk 'NR>1 && $2>0 {mount=$6;for(i=7;i<=NF;i++)mount=mount " " $i;printf "disk %.0f %.0f %s\n",$2*1024,$4*1024,mount}'
if [ -r /proc/net/tcp ]; then awk '$4=="01"{n++}END{printf "connections %.0f\n",n}' /proc/net/tcp /proc/net/tcp6 2>/dev/null; fi
printf '__OPENTERM_METRICS_END__\n'
done`)

var macMetricsCommand = singleLineScript(`: "OpenTerm Metrics"
export LC_ALL=C
top -l 2 -s 1 -n 0 2>/dev/null | awk '/CPU usage:/{v=$(NF-1);gsub("%","",v);printf "cpu_percent %.2f\n",100-v}'
vm_stat 2>/dev/null | awk -v t="$(sysctl -n hw.memsize)" '/page size of/{for(i=1;i<=NF;i++)if($i=="of")p=$(i+1)}/Pages free:/{f=$3}/Pages inactive:/{a=$3}/Pages speculative:/{s=$3}/Pages purgeable:/{r=$3}END{gsub("\\.","",f);gsub("\\.","",a);gsub("\\.","",s);gsub("\\.","",r);if(p>0&&t>0)printf "memory %.0f %.0f\n",t,(f+a+s+r)*p}'
netstat -ibn 2>/dev/null | awk 'NR==1{for(i=1;i<=NF;i++){if($i=="Ibytes")rx=i;if($i=="Obytes")tx=i}}$3~/^<Link/ && $1!="lo0" && rx>0 && tx>0 {printf "net %s %.0f %.0f\n",$1,$rx,$tx}'
df -Pk 2>/dev/null | awk 'NR>1 && $2>0 {mount=$6;for(i=7;i<=NF;i++)mount=mount " " $i;printf "disk %.0f %.0f %s\n",$2*1024,$4*1024,mount}'
netstat -an -p tcp 2>/dev/null | awk '$NF=="ESTABLISHED"{n++}END{printf "connections %.0f\n",n}'`)

// Process viewers print the whole command line. A raw newline in it would break
// out of their row, so join the script's lines before sending it.
func singleLineScript(script string) string {
	script = strings.ReplaceAll(script, "; do\n", "; do ")
	return strings.ReplaceAll(script, "\n", "; ")
}

const windowsMetricsScript = `$ErrorActionPreference='SilentlyContinue';$ProgressPreference='SilentlyContinue';[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new($false);$os=Get-CimInstance Win32_OperatingSystem;$cpu=Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'";$m=@{};if($os){$m.memory_total=[uint64]$os.TotalVisibleMemorySize*1024;$m.memory_available=[uint64]$os.FreePhysicalMemory*1024};if($cpu){$m.cpu_percent=[double]$cpu.PercentProcessorTime};$m.networks=@(Get-CimInstance Win32_PerfRawData_Tcpip_NetworkInterface|ForEach-Object{@{name=$_.Name;received=[uint64]$_.BytesReceivedPersec;transmitted=[uint64]$_.BytesSentPersec}});$m.disks=@(Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3'|ForEach-Object{@{mount=$_.DeviceID;total=[uint64]$_.Size;available=[uint64]$_.FreeSpace}});$tcp=@(Get-CimInstance Win32_PerfFormattedData_Tcpip_TCPv4;Get-CimInstance Win32_PerfFormattedData_Tcpip_TCPv6);if($tcp.Count){$m.connections=[uint64](($tcp|Measure-Object ConnectionsEstablished -Sum).Sum)};$m|ConvertTo-Json -Depth 4 -Compress`

func windowsMetricsCommand() string {
	// Keep a readable, silent label at the start of the script in the process
	// command line. The probe remains encoded so neither CMD nor PowerShell can
	// expand its variables or damage its nested quotes before it runs.
	words := utf16.Encode([]rune(windowsMetricsScript))
	data := make([]byte, len(words)*2)
	for i, word := range words {
		binary.LittleEndian.PutUint16(data[i*2:], word)
	}
	return fmt.Sprintf(`powershell.exe -NoLogo -NoProfile -NonInteractive -Command "[void]'OpenTerm Metrics'; & ([ScriptBlock]::Create([Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('%s'))))"`, base64.StdEncoding.EncodeToString(data))
}

const linuxMetricsFrameEnd = "__OPENTERM_METRICS_END__\n"

type linuxMetricsStream struct {
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	started bool
}

func readLinuxMetricsFrame(reader *bufio.Reader) (string, error) {
	var output metricsOutput
	for {
		line, err := reader.ReadSlice('\n')
		if string(line) == linuxMetricsFrameEnd {
			return output.String(), nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return "", err
		}
		if _, err := output.Write(line); err != nil {
			return "", err
		}
	}
}

// One request-driven shell per SSH connection stays identifiable between samples.
// Waiting on stdin uses no polling loop or artificial sleep on the remote host.
func readLinuxMetricsOutput(s *Session, command string) (output string, err error) {
	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()
	if s.metrics == nil {
		channel, createErr := s.client.NewSession()
		if createErr != nil {
			return "", createErr
		}
		stdin, pipeErr := channel.StdinPipe()
		if pipeErr != nil {
			channel.Close()
			return "", pipeErr
		}
		stdout, pipeErr := channel.StdoutPipe()
		if pipeErr != nil {
			channel.Close()
			return "", pipeErr
		}
		channel.Stderr = io.Discard
		s.metrics = &linuxMetricsStream{session: channel, stdin: stdin, stdout: bufio.NewReader(stdout)}
	}
	stream := s.metrics
	timedOut := make(chan struct{})
	timer := time.AfterFunc(6*time.Second, func() { stream.session.Close(); close(timedOut) })
	defer func() {
		if !timer.Stop() {
			<-timedOut
			err = fmt.Errorf("Linux metrics request timed out")
		}
		if err != nil {
			stream.session.Close()
			s.metrics = nil
		}
	}()
	if !stream.started {
		if err = stream.session.Start(command); err != nil {
			return "", err
		}
		stream.started = true
	}
	if _, err = io.WriteString(stream.stdin, "sample\n"); err != nil {
		return "", err
	}
	return readLinuxMetricsFrame(stream.stdout)
}

type metricsOutput struct{ bytes.Buffer }

func (output *metricsOutput) Write(data []byte) (int, error) {
	if output.Len()+len(data) > 64*1024 {
		return 0, fmt.Errorf("host metrics exceed 64 KiB")
	}
	return output.Buffer.Write(data)
}

func readMetricsOutput(client *ssh.Client, command string) (string, error) {
	session, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	var output metricsOutput
	session.Stdout = &output
	session.Stderr = io.Discard
	timer := time.AfterFunc(6*time.Second, func() { session.Close() })
	defer timer.Stop()
	if err := session.Run(command); err != nil {
		return "", err
	}
	return output.String(), nil
}

func parseMetricsOutput(output string) (DeviceMetrics, error) {
	var metrics DeviceMetrics
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if fields[0] == "cpu_percent" {
			percent, parseErr := strconv.ParseFloat(fields[1], 32)
			if parseErr == nil && percent >= 0 && percent <= 100 {
				v := float32(percent)
				metrics.CPUPercent = &v
			}
			continue
		}
		switch fields[0] {
		case "cpu", "memory", "disk":
			if err != nil || len(fields) < 3 {
				continue
			}
			second, parseErr := strconv.ParseUint(fields[2], 10, 64)
			if parseErr != nil || second > value {
				continue
			}
			switch fields[0] {
			case "cpu":
				metrics.CPUTotal, metrics.CPUIdle = &value, &second
			case "memory":
				metrics.MemoryTotal, metrics.MemoryAvailable = &value, &second
			case "disk":
				if len(fields) >= 4 && value > 0 {
					metrics.Disks = append(metrics.Disks, DiskUsage{Mount: strings.Join(fields[3:], " "), Total: value, Available: second})
				}
			}
		case "net":
			if len(fields) != 4 {
				continue
			}
			rx, rxErr := strconv.ParseUint(fields[2], 10, 64)
			tx, txErr := strconv.ParseUint(fields[3], 10, 64)
			if rxErr == nil && txErr == nil {
				metrics.Networks = append(metrics.Networks, NetworkCounters{Name: fields[1], Received: rx, Transmitted: tx})
			}
		case "connections":
			if err == nil {
				metrics.Connections = &value
			}
		}
	}
	if metrics.CPUTotal == nil && metrics.CPUPercent == nil && metrics.MemoryTotal == nil {
		return metrics, fmt.Errorf("host returned no usable metrics")
	}
	return metrics, nil
}

func (a *Agent) deviceMetrics(m Msg) {
	s := a.getSess(m.Session)
	if s == nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "no session"})
		return
	}
	s.mu.Lock()
	platform := strings.ToLower(s.platform)
	s.mu.Unlock()
	var command string
	switch {
	case strings.Contains(platform, "linux"):
		command = "sh -c '" + strings.ReplaceAll(linuxMetricsCommand, "'", "'\"'\"'") + "'"
	case strings.Contains(platform, "darwin"):
		command = "sh -c '" + strings.ReplaceAll(macMetricsCommand, "'", "'\"'\"'") + "'"
	case strings.Contains(platform, "windows"):
		command = windowsMetricsCommand()
	default:
		a.send(Msg{ID: m.ID, Ok: false, Err: "host monitoring is unavailable for this platform"})
		return
	}
	var output string
	var err error
	if strings.Contains(platform, "linux") {
		output, err = readLinuxMetricsOutput(s, command)
	} else {
		output, err = readMetricsOutput(s.client, command)
	}
	var metrics DeviceMetrics
	if err == nil {
		if strings.Contains(platform, "windows") {
			err = json.Unmarshal([]byte(strings.TrimPrefix(output, "\ufeff")), &metrics)
		} else {
			metrics, err = parseMetricsOutput(output)
		}
	}
	if err != nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "host monitoring: " + err.Error()})
		return
	}
	if metrics.CPUTotal == nil && metrics.CPUPercent == nil && metrics.MemoryTotal == nil {
		a.send(Msg{ID: m.ID, Ok: false, Err: "host returned no usable metrics"})
		return
	}
	a.send(Msg{ID: m.ID, Ok: true, Metrics: &metrics})
}

// Transfer path validation and atomic downloads.

// A tree path is always a slash-separated path relative to the selected root.
func remoteTreePath(root, relative string) (string, error) {
	if !fs.ValidPath(relative) || strings.ContainsAny(relative, "\\:\x00") {
		return "", fmt.Errorf("invalid relative transfer path %q", relative)
	}
	if relative == "." {
		return root, nil
	}
	for _, component := range strings.Split(relative, "/") {
		// Windows servers can normalize a component made of dots and spaces.
		if strings.TrimRight(component, ". ") == "" {
			return "", fmt.Errorf("invalid relative transfer path %q", relative)
		}
	}
	return path.Join(root, relative), nil
}

func localTreePath(relative string) (string, error) {
	name, err := filepath.Localize(relative)
	if err != nil {
		return "", fmt.Errorf("invalid local transfer path %q: %w", relative, err)
	}
	return name, nil
}

type remoteTreeReader interface {
	Lstat(string) (os.FileInfo, error)
	ReadDir(string) ([]os.FileInfo, error)
}

func walkRemoteTree(client remoteTreeReader, root string, visit func(string, string, os.FileInfo) error) error {
	info, err := client.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("remote tree root is not a directory")
	}
	var walk func(string, string, os.FileInfo, int) error
	walk = func(remote, relative string, info os.FileInfo, depth int) error {
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil // Skip symlinks and special files.
		}
		if err := visit(remote, relative, info); err != nil || !info.IsDir() {
			return err
		}
		if depth >= 256 {
			return fmt.Errorf("remote folder nesting exceeds the transfer limit")
		}
		entries, err := client.ReadDir(remote)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "/\\\x00") {
				return fmt.Errorf("invalid remote directory entry %q", name)
			}
			if err := walk(path.Join(remote, name), path.Join(relative, name), entry, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(root, ".", info, 0)
}

func openDownloadRoot(local string) (*os.Root, error) {
	if err := os.MkdirAll(local, 0o755); err != nil {
		return nil, err
	}
	return os.OpenRoot(local)
}

func copyRemoteToRoot(client *sftp.Client, remote string, root *os.Root, local string) error {
	info, err := client.Lstat(remote)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("remote file is not a regular file: %s", remote)
	}
	src, err := client.Open(remote)
	if err != nil {
		return err
	}
	defer src.Close()
	return writeTreeFile(root, local, src, info)
}

func writeTreeFile(root *os.Root, local string, src io.Reader, info os.FileInfo) error {
	if err := root.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return err
	}
	// Replace the directory entry instead of truncating a possibly hard-linked
	// destination. Only publish a file after the copy finishes.
	tmp := ".openterm-download-" + rand.Text()
	dst, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, copyErr := io.Copy(dst, src)
	if copyErr == nil && info != nil {
		preserveDownloadTime(dst, info.ModTime())
	}
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(tmp, local)
}
