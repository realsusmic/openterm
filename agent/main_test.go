package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/vmihailenco/msgpack/v5"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SSH/SFTP protocol and synchronization tests.

func TestLocalManifestMetadataAndSyncPlan(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	local, err := localManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	item, ok := local["src/main.txt"]
	if !ok || item.modTime == 0 || item.size != 3 {
		t.Fatalf("bad manifest item: %#v", item)
	}
	remote := map[string]manifestItem{
		"src/main.txt": {size: 3, modTime: item.modTime - 1},
	}
	changes := syncPlan(local, remote, "local_to_remote")
	if len(changes) != 1 || changes[0].Kind != "update" || changes[0].Path != "src/main.txt" {
		t.Fatalf("unexpected changes: %#v", changes)
	}
	remote["src/main.txt"] = item
	if changes := syncPlan(local, remote, "local_to_remote"); len(changes) != 0 {
		t.Fatalf("matching metadata should not be synced: %#v", changes)
	}
}

func TestMissingLocalManifestIsEmptyForDownloadSync(t *testing.T) {
	manifest, err := localManifest(filepath.Join(t.TempDir(), "not-created"))
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) != 0 {
		t.Fatalf("expected empty manifest, got %#v", manifest)
	}
}

func TestSecretFrameStaysOutOfJSONAndUsesWipeableBytes(t *testing.T) {
	secret := []byte("correct horse battery staple")
	jsonFrame := []byte(`{"op":"dial","auth":{"kind":"password"},"secret_len":28}` + "\n")
	if bytes.Contains(jsonFrame, secret) {
		t.Fatal("password leaked into JSON frame")
	}
	wire := append(append(append([]byte{}, jsonFrame...), secret...), '\n')
	message, err := readControlMessage(bufio.NewReader(bytes.NewReader(wire)))
	if err != nil {
		t.Fatal(err)
	}
	if message.Auth == nil || !bytes.Equal(message.Auth.Password, secret) {
		t.Fatalf("secret frame was not attached to password auth: %#v", message.Auth)
	}
	message.Auth.clear()
	if message.Auth.Password != nil {
		t.Fatal("password bytes were not released after clearing")
	}
}

func TestEditorPayloadUsesMessagePackFrameOutsideJSON(t *testing.T) {
	if maxEditorFileSize <= 200*1024*1024 {
		t.Fatal("editor path must accept a 200 MiB file")
	}
	data := []byte{0, 1, 2, 0xfe, 0xff}
	payload, err := msgpack.Marshal(editorPayload{Data: data})
	if err != nil {
		t.Fatal(err)
	}
	expected := []byte{0x81, 0xa4, 'd', 'a', 't', 'a', 0xc4, 0x05, 0x00, 0x01, 0x02, 0xfe, 0xff}
	if !bytes.Equal(payload, expected) {
		t.Fatalf("unexpected cross-language MessagePack shape: %x", payload)
	}
	jsonFrame := []byte(fmt.Sprintf(
		`{"op":"sftp_write","payload_format":"msgpack","payload_len":%d}`+"\n",
		len(payload),
	))
	if bytes.Contains(jsonFrame, data) || bytes.Contains(jsonFrame, []byte("base64")) {
		t.Fatal("editor bytes leaked into the JSON control frame")
	}
	wire := append(append(append([]byte{}, jsonFrame...), payload...), '\n')
	message, err := readControlMessage(bufio.NewReader(bytes.NewReader(wire)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(message.EditorData, data) {
		t.Fatalf("MessagePack payload changed: %x", message.EditorData)
	}
}

func TestHostKeyRequiresExplicitApprovalBeforePersisting(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(filename, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 22}

	var challenge *hostKeyChallenge
	callback, err := hostKeyCallback(filename, "", false, nil, &challenge)
	if err != nil {
		t.Fatal(err)
	}
	if err := callback("example.test:22", remote, key); err == nil {
		t.Fatal("unknown key was accepted without approval")
	}
	if challenge == nil || challenge.fingerprint != ssh.FingerprintSHA256(key) {
		t.Fatalf("missing or incorrect challenge: %#v", challenge)
	}

	callback, err = hostKeyCallback(filename, challenge.key, false, nil, &challenge)
	if err != nil {
		t.Fatal(err)
	}
	if err := callback("example.test:22", remote, key); err != nil {
		t.Fatalf("approved key was rejected: %v", err)
	}
	verifier, err := knownhosts.New(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifier("example.test:22", remote, key); err != nil {
		t.Fatalf("persisted key did not verify: %v", err)
	}
}

func TestChangedHostKeyRequiresExplicitReplacement(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "known_hosts")
	pub1, _, _ := ed25519.GenerateKey(rand.Reader)
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	key1, _ := ssh.NewPublicKey(pub1)
	key2, _ := ssh.NewPublicKey(pub2)
	line := knownhosts.Line([]string{"example.test"}, key1) + "\n"
	if err := os.WriteFile(filename, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	var challenge *hostKeyChallenge
	approvedKey := base64.StdEncoding.EncodeToString(key2.Marshal())
	callback, err := hostKeyCallback(filename, approvedKey, false, nil, &challenge)
	if err != nil {
		t.Fatal(err)
	}
	err = callback("example.test:22", &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 22}, key2)
	if err == nil {
		t.Fatal("changed key was accepted without explicit replacement")
	}
	if challenge != nil {
		if !challenge.changed || len(challenge.knownFingerprints) != 1 || challenge.knownFingerprints[0] != ssh.FingerprintSHA256(key1) {
			t.Fatalf("incorrect changed-key challenge: %#v", challenge)
		}
	} else {
		t.Fatal("changed key did not produce a comparison challenge")
	}

	callback, err = hostKeyCallback(filename, approvedKey, true, challenge.knownFingerprints, &challenge)
	if err != nil {
		t.Fatal(err)
	}
	if err := callback("example.test:22", &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 22}, key2); err != nil {
		t.Fatalf("explicitly approved replacement was rejected: %v", err)
	}
	verifier, err := knownhosts.New(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifier("example.test:22", &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 22}, key2); err != nil {
		t.Fatalf("replacement key was not persisted: %v", err)
	}
}

func TestTransferPoolCapsConcurrency(t *testing.T) {
	jobs := make([]transferJob, 40)
	var active int32
	var peak int32
	err := runTransferJobs(jobs, func(transferJob) error {
		now := atomic.AddInt32(&active, 1)
		for {
			old := atomic.LoadInt32(&peak)
			if now <= old || atomic.CompareAndSwapInt32(&peak, old, now) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		atomic.AddInt32(&active, -1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if peak > transferWorkers {
		t.Fatalf("peak concurrency %d exceeded cap %d", peak, transferWorkers)
	}
}

// Crash supervisor tests and subprocess fixtures.

func TestCrashReportValidationAndSelectedTheme(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crash.log")
	for _, invalid := range []string{"not a crash log", strings.Repeat("x", 256*1024+1)} {
		os.WriteFile(path, []byte(invalid), 0600)
		if _, err := readCrashReport(path); err == nil {
			t.Fatal("invalid report accepted")
		}
	}
	os.WriteFile(path, []byte("OpenTerm crash report\nExit code: 23\n"), 0600)
	if text, err := readCrashReport(path); err != nil || !strings.Contains(text, "23") {
		t.Fatalf("real report: %q, %v", text, err)
	}
	ini := filepath.Join(dir, "settings.ini")
	os.WriteFile(ini, []byte("[appearance]\ntheme=light\n"), 0600)
	if crashColors(ini).bg != 0xf0f2f5 {
		t.Fatal("light theme not restored")
	}
	os.WriteFile(ini, []byte("[appearance]\ntheme=dark\n"), 0600)
	if crashColors(ini).bg != 0x111214 {
		t.Fatal("dark theme not restored")
	}
}

func TestMain(m *testing.M) {
	if mode := os.Getenv("OTM_CRASH_TEST_FIXTURE"); mode != "" {
		if len(os.Args) > 2 && os.Args[1] == "--crash-report" {
			data, err := os.ReadFile(os.Args[2])
			if err != nil || !strings.HasPrefix(string(data), "OpenTerm crash report\n") {
				os.Exit(9)
			}
			if err := os.WriteFile(os.Getenv("OTM_CRASH_TEST_ACK"), []byte(os.Args[2]), 0o600); err != nil {
				os.Exit(10)
			}
			os.Exit(0)
		}
		if mode == "clean" {
			for i, arg := range os.Args {
				if arg == "--otm-clean-exit" && i+1 < len(os.Args) {
					if err := os.WriteFile(os.Args[i+1], []byte("OpenTerm clean shutdown\n"), 0o600); err != nil {
						os.Exit(11)
					}
				}
			}
			os.Exit(0)
		}
		if mode == "zero-without-shutdown" {
			os.Exit(0)
		}
		if mode == "hold" {
			if ready := os.Getenv("OTM_CRASH_TEST_READY"); ready != "" {
				_ = os.WriteFile(ready, []byte(strconv.Itoa(os.Getpid())), 0o600)
			}
			for {
				time.Sleep(time.Second)
			}
		}
		fmt.Fprintln(os.Stderr, "actual subprocess failure: fixture panic diagnostics")
		os.Exit(23)
	}
	os.Exit(m.Run())
}

func TestSupervisorCleanExitAndRealCrash(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("XDG_STATE_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("OTM_CRASH_TEST_ACK", filepath.Join(root, "notification-ack"))
	app, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OTM_CRASH_TEST_FIXTURE", "crash")
	if code := supervisorMain([]string{"--app", app, "--version", "test-build"}); code != 1 {
		t.Fatalf("exit = %d", code)
	}
	ack, err := os.ReadFile(filepath.Join(root, "notification-ack"))
	if err != nil {
		t.Fatal("reporter was not invoked:", err)
	}
	path := string(ack)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"Version: test-build", "Exit code: 23 (0x00000017)", "actual subprocess failure", "Process ID:", "Started (UTC):"} {
		if !strings.Contains(string(data), required) {
			t.Fatalf("missing %q in report: %s", required, data)
		}
	}
	if !filepath.IsAbs(path) || !strings.HasPrefix(path, root+string(os.PathSeparator)) {
		t.Fatal("not an actual per-user report path:", path)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(path)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("report permissions: %v", info.Mode())
		}
	}
	_ = os.Remove(filepath.Join(root, "notification-ack"))
	t.Setenv("OTM_CRASH_TEST_FIXTURE", "clean")
	if code := supervisorMain([]string{"--app", app}); code != 0 {
		t.Fatalf("normal exit = %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, "notification-ack")); !os.IsNotExist(err) {
		t.Fatal("normal shutdown invoked the reporter")
	}
	t.Setenv("OTM_CRASH_TEST_FIXTURE", "zero-without-shutdown")
	if code := supervisorMain([]string{"--app", app}); code != 1 {
		t.Fatalf("unconfirmed zero exit = %d", code)
	}
	ack, err = os.ReadFile(filepath.Join(root, "notification-ack"))
	if err != nil {
		t.Fatal("unconfirmed zero exit did not invoke reporter:", err)
	}
	data, err = os.ReadFile(string(ack))
	if err != nil || !strings.Contains(string(data), "normal shutdown was not confirmed") {
		t.Fatalf("missing termination diagnosis: %s, %v", data, err)
	}
}

func TestSupervisorDetectsKilledProcessAndStartupFailure(t *testing.T) {
	app, _ := os.Executable()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, app)
	cmd.Env = append(os.Environ(), "OTM_CRASH_TEST_FIXTURE=hold")
	result := watchCommand(cmd)
	if !result.failed || result.pid == 0 || result.exitCode == 0 {
		t.Fatalf("kill not detected: %+v", result)
	}
	missing := watchCommand(exec.Command(filepath.Join(t.TempDir(), "missing-app")))
	if !missing.failed || missing.pid != 0 || !strings.Contains(missing.status, "Could not start") {
		t.Fatalf("startup error not detected: %+v", missing)
	}
}

func TestCrashDiagnosticsAreBoundedAndFallbackReportExists(t *testing.T) {
	tail := &diagnosticTail{}
	_, _ = tail.Write([]byte(strings.Repeat("a", diagnosticLimit*2)))
	_, _ = tail.Write([]byte("last diagnostic"))
	if len(tail.data) != diagnosticLimit || !strings.HasSuffix(tail.text(), "last diagnostic") || !tail.truncated {
		t.Fatal("diagnostics not bounded")
	}
	root := t.TempDir()
	blocked := filepath.Join(root, "not-a-directory")
	_ = os.WriteFile(blocked, []byte("occupied"), 0o600)
	path, err := persistCrashReport(filepath.Join(blocked, "crashes"), "actual report")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(filepath.Dir(path))
	defer os.Remove(path)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "actual report" {
		t.Fatalf("fallback log: %q, %v", data, err)
	}
}

// Host metrics tests.

const metricsProcessLabel = "OpenTerm Metrics"

func TestHostMetricsProbeOnSupportedTestHost(t *testing.T) {
	type probe struct {
		name       string
		executable string
		args       []string
	}
	var probes []probe
	switch runtime.GOOS {
	case "windows":
		// Execute the exact remote command as CMD syntax. Passing the whole
		// string as a Go argv value applies CommandLineToArgvW quoting, which
		// differs from CMD's parser and can turn the script into literal text.
		cmdScript := filepath.Join(t.TempDir(), "metrics.cmd")
		if err := os.WriteFile(cmdScript, []byte("@echo off\r\n"+windowsMetricsCommand()+"\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		probes = []probe{
			{"cmd", "cmd.exe", []string{"/d", "/c", cmdScript}},
			{"powershell", "powershell.exe", []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", windowsMetricsCommand()}},
		}
	case "linux":
		probes = []probe{{"sh", "sh", []string{"-c", linuxMetricsCommand}}}
	case "darwin":
		probes = []probe{{"sh", "sh", []string{"-c", macMetricsCommand}}}
	default:
		t.Skip("host monitoring probe is not available on this test OS")
	}
	for _, probe := range probes {
		t.Run(probe.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, probe.executable, probe.args...)
			if runtime.GOOS == "linux" {
				command.Stdin = strings.NewReader("sample\n")
			}
			var stderr bytes.Buffer
			command.Stderr = &stderr
			output, err := command.Output()
			if err != nil {
				t.Fatalf("metrics probe: %v (%s; %s)", err, output, stderr.String())
			}
			if bytes.Contains(output, []byte(metricsProcessLabel)) {
				t.Fatal("process label leaked into metrics output")
			}
			var metrics DeviceMetrics
			if runtime.GOOS == "windows" {
				err = json.Unmarshal(output, &metrics)
			} else {
				metrics, err = parseMetricsOutput(string(output))
			}
			if err != nil {
				t.Fatalf("metrics parse: %v (%s)", err, output)
			}
			if metrics.MemoryTotal == nil || *metrics.MemoryTotal == 0 || metrics.MemoryAvailable == nil || *metrics.MemoryAvailable > *metrics.MemoryTotal {
				t.Fatalf("invalid memory metrics: %+v", metrics)
			}
			if metrics.CPUTotal == nil && metrics.CPUPercent == nil {
				t.Fatal("CPU metrics missing")
			}
		})
	}
}

func TestMetricsCommandsStayOnOneProcessRow(t *testing.T) {
	for name, command := range map[string]string{"linux": linuxMetricsCommand, "mac": macMetricsCommand, "windows": windowsMetricsCommand()} {
		if strings.ContainsAny(command, "\r\n\t\x1b") {
			t.Errorf("%s metrics command contains a control character", name)
		}
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell to check the script syntax")
	}
	for _, command := range []string{linuxMetricsCommand, macMetricsCommand} {
		if output, err := exec.Command(sh, "-n", "-c", command).CombinedOutput(); err != nil {
			t.Errorf("invalid shell script: %v: %s", err, output)
		}
	}
}

func TestMetricsOutputPreservesCountersAndMountNames(t *testing.T) {
	metrics, err := parseMetricsOutput("cpu 2000 1400\nmemory 17179869184 0\nnet eth0 123456 98765\ndisk 4096000 2048000 /mount with spaces\nconnections 12\n")
	if err != nil {
		t.Fatal(err)
	}
	if *metrics.CPUTotal != 2000 || *metrics.CPUIdle != 1400 || *metrics.MemoryAvailable != 0 || *metrics.Connections != 12 {
		t.Fatalf("wrong counters: %+v", metrics)
	}
	if len(metrics.Networks) != 1 || metrics.Networks[0].Transmitted != 98765 {
		t.Fatalf("wrong network counters: %+v", metrics.Networks)
	}
	if len(metrics.Disks) != 1 || metrics.Disks[0].Mount != "/mount with spaces" {
		t.Fatalf("wrong mount: %+v", metrics.Disks)
	}
}

func TestMetricsOutputRejectsInvalidValuesAndOmitsMissingArrays(t *testing.T) {
	if _, err := parseMetricsOutput("cpu wrong 9\nmemory 1 2\n"); err == nil {
		t.Fatal("accepted invalid host metrics")
	}
	metrics, err := parseMetricsOutput("cpu_percent 12.5\nmemory 2048 1024\nnet eth0 nope 2\ndisk -1 1 /\nconnections bad\n")
	if err != nil {
		t.Fatal(err)
	}
	if metrics.CPUPercent == nil || *metrics.CPUPercent != 12.5 || len(metrics.Networks) != 0 || metrics.Connections != nil {
		t.Fatalf("invalid fields survived: %+v", metrics)
	}
	data, err := json.Marshal(metrics)
	if err != nil || bytes.Contains(data, []byte(":null")) {
		t.Fatalf("missing arrays must be omitted: %s (%v)", data, err)
	}
}

func TestMetricsProbeOutputIsBounded(t *testing.T) {
	var output metricsOutput
	if _, err := output.Write(make([]byte, 64*1024)); err != nil {
		t.Fatal(err)
	}
	if _, err := output.Write([]byte("x")); err == nil || output.Len() != 64*1024 {
		t.Fatal("oversized metrics were retained")
	}
}

func TestWindowsMetricsCommandPreservesItsLiteralScript(t *testing.T) {
	command := windowsMetricsCommand()
	if !strings.Contains(command, `-Command "[void]'`+metricsProcessLabel+`';`) {
		t.Fatal("readable process label is not at the start of the Windows script")
	}
	const payloadPrefix = "FromBase64String('"
	_, payload, found := strings.Cut(command, payloadPrefix)
	if !found {
		t.Fatal("missing encoded probe")
	}
	encoded, _, found := strings.Cut(payload, "'")
	if !found {
		t.Fatal("unterminated encoded probe")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	words := make([]uint16, len(data)/2)
	for i := range words {
		words[i] = binary.LittleEndian.Uint16(data[2*i:])
	}
	if string(utf16.Decode(words)) != windowsMetricsScript {
		t.Fatal("Windows probe changed in transit")
	}
}

func TestUnixMetricsCommandsStartWithSilentProcessLabel(t *testing.T) {
	for name, script := range map[string]string{"linux": linuxMetricsCommand, "macos": macMetricsCommand} {
		first, _, _ := strings.Cut(script, "; ")
		if first != `: "`+metricsProcessLabel+`"` {
			t.Fatalf("%s probe does not start with its process label", name)
		}
		if shell, err := exec.LookPath("sh"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			output, err := exec.CommandContext(ctx, shell, "-c", first+"; printf metrics-data").Output()
			if err != nil || string(output) != "metrics-data" {
				t.Fatalf("%s marker changed stdout: %q (%v)", name, output, err)
			}
		}
	}
}

func TestLinuxMetricsShellHasIdentifiableProcessName(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux procfs")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := strings.Join(strings.SplitN(linuxMetricsCommand, "; ", 3)[:2], "; ")
	output, err := exec.CommandContext(ctx, "sh", "-c", header+`;
IFS= read -r name < /proc/$$/comm; printf '%s' "$name"`).Output()
	if err != nil || string(output) != "OpenTermMetrics" {
		t.Fatalf("metrics shell name: %q (%v)", output, err)
	}
}

func TestLinuxMetricsCollectorRemainsVisibleBetweenRequests(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux procfs")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", linuxMetricsCommand)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); cmd.Wait() }()
	reader := bufio.NewReader(stdout)
	for sample := 0; sample < 2; sample++ {
		if _, err := io.WriteString(stdin, "sample\n"); err != nil {
			t.Fatal(err)
		}
		output, err := readLinuxMetricsFrame(reader)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(output, linuxMetricsFrameEnd) {
			t.Fatal("frame delimiter leaked into metrics")
		}
		if _, err := parseMetricsOutput(output); err != nil {
			t.Fatal(err)
		}
		if sample == 0 {
			time.Sleep(2200 * time.Millisecond)
		}
		name, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", cmd.Process.Pid))
		if err != nil || strings.TrimSpace(string(name)) != "OpenTermMetrics" {
			t.Fatalf("collector disappeared between requests: %q (%v)", name, err)
		}
	}
}

func TestLinuxMetricsFramesAreBoundedAndComplete(t *testing.T) {
	data := "cpu 200 100\nmemory 2048 1024\n"
	reader := bufio.NewReader(strings.NewReader(data + linuxMetricsFrameEnd + data + linuxMetricsFrameEnd))
	for i := 0; i < 2; i++ {
		output, err := readLinuxMetricsFrame(reader)
		if err != nil || output != data {
			t.Fatalf("frame %d: %q (%v)", i, output, err)
		}
	}
	if _, err := readLinuxMetricsFrame(bufio.NewReader(strings.NewReader(data))); err == nil {
		t.Fatal("accepted incomplete sample")
	}
	if _, err := readLinuxMetricsFrame(bufio.NewReader(strings.NewReader(strings.Repeat("x", 64*1024+1) + "\n"))); err == nil {
		t.Fatal("accepted oversized sample")
	}
}

// Transfer path validation tests.

func TestTreePathsRequireRelativeNames(t *testing.T) {
	for _, name := range []string{"", "../other", "/absolute", "folder/../file", "folder//file", "bad\x00name"} {
		if _, err := remoteTreePath("/root", name); err == nil {
			t.Errorf("accepted invalid remote tree path %q", name)
		}
		if _, err := localTreePath(name); err == nil {
			t.Errorf("accepted invalid local tree path %q", name)
		}
	}
	for _, name := range []string{"C:relative", "nested/.. /file.txt"} {
		if _, err := remoteTreePath(".", name); err == nil {
			t.Errorf("accepted platform-dependent relative path %q", name)
		}
	}
	if got, err := remoteTreePath("/root", "nested/file.txt"); err != nil || got != "/root/nested/file.txt" {
		t.Fatalf("valid path: %q, %v", got, err)
	}
}

func TestTreeWritePreservesExistingHardLinkTarget(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "original.txt")
	if err := os.WriteFile(outside, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "download")
	root, err := openDownloadRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := os.Link(outside, filepath.Join(folder, "file.txt")); err != nil {
		t.Fatal(err)
	}
	if err := writeTreeFile(root, "file.txt", strings.NewReader("download"), nil); err != nil {
		t.Fatal(err)
	}
	if original, err := os.ReadFile(outside); err != nil || string(original) != "original" {
		t.Fatalf("original file changed: %q, %v", original, err)
	}
	if local, err := root.ReadFile("file.txt"); err != nil || string(local) != "download" {
		t.Fatalf("downloaded file: %q, %v", local, err)
	}
}

func TestTreeWriteRejectsDirectoryLinkOutsideRoot(t *testing.T) {
	folder := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(folder, "link")
	if err := os.Symlink(outside, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		// A junction exercises the directory-link boundary without requiring
		// Windows Developer Mode or symlink creation privileges.
		command := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			"$ErrorActionPreference = 'Stop'; New-Item -ItemType Junction -Path $env:OTM_TEST_LINK -Target $env:OTM_TEST_TARGET")
		command.Env = append(os.Environ(), "OTM_TEST_LINK="+link, "OTM_TEST_TARGET="+outside)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("create directory junction: %v: %s", err, output)
		}
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := writeTreeFile(root, filepath.Join("link", "file.txt"), strings.NewReader("test"), nil); err == nil {
		t.Fatal("tree write escaped the download root")
	}
	if _, err := os.Stat(filepath.Join(outside, "file.txt")); !os.IsNotExist(err) {
		t.Fatalf("outside file should not exist: %v", err)
	}
}
