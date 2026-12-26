# OpenTerm

Native cross-platform terminal + mini-IDE + SSH client. Polyglot build — each lang doing what it's actually best at.

## stack

| Lang  | Role                                              | Why                                                             |
|-------|---------------------------------------------------|-----------------------------------------------------------------|
| Rust  | UI (egui), process orchestration, local PTY       | Great native UI story, memory-safe, tiny binaries               |
| C     | VT100/xterm escape-sequence parser (`vtparse.c`)  | Called per-byte on every PTY read; tightest possible hot path   |
| Zig   | Terminal grid primitives (`fastgrid.zig`)         | Overlap-safe `std.mem` copies keep grid mutations compact and fast |
| Go    | SSH + SFTP sidecar (`otm-agent`)                  | `golang.org/x/crypto/ssh` + `pkg/sftp` are battle-tested        |

Everything communicates in-process (C/Zig via FFI) or over a framed stdio
channel to the Go sidecar. Control messages are newline-delimited JSON; secrets
use separate length-prefixed byte frames and never enter JSON. Editor reads and
writes use bounded MessagePack binary frames rather than base64 JSON strings.

### architecture notes

- **Agent transport:** JSON-over-stdio keeps process startup, packaging, and
  cross-platform IPC simple. Bulk SFTP uploads/downloads copy directly between
  local paths and the remote host inside the Go sidecar, so file bytes do not
  pass through JSON. Editor file contents use MessagePack binary frames under
  the same serialized stdio stream; JSON carries only request metadata.
- **Native bindings:** `native.rs` intentionally owns both the C VT parser and
  Zig grid FFI while the surface is small. If more native components arrive,
  split it into `native/mod.rs`, `native/vt.rs`, and `native/grid.rs` before it
  becomes a catch-all bindings file.

### image and video viewing

Images and videos opened from the local or SSH file sidebar launch the device's
default app. Common image types include PNG, JPEG, GIF, WebP, BMP, ICO, TIFF,
AVIF and HEIC. Image decoding, animation and zoom are handled by that app;
OpenTerm has no image resolution or texture limit. The file tab lets you reopen
the viewer and reports launch errors.

Videos (MP4, MOV, MKV, WebM, AVI, WMV, MPEG, OGV and 3GP) open in the device's
default video player. OpenTerm bundles no video codecs; playback and format
support depend on the installed player. Linux needs `xdg-open` and a video app;
Windows and macOS use their system file associations. The video tab lets you
reopen playback and reports launch errors.

SSH images and videos stream directly to a unique file under the OS cache directory in
`openterm/media-previews`, bypassing the editor's size limit. These local copies
remain available to the player after closing the tab. Previews older than seven
days are removed when another remote media file is opened. Unsupported binary
files retain the download/hex dialog. OpenTerm does not render SVG internally.

### crash reports

The Go agent also supervises the main OpenTerm UI process, including local-only
sessions. A normal exit is silent. A nonzero exit, native exception, signal or
startup failure saves a timestamped `crash-*.log` and opens a separate OpenTerm
native Go notification with the embedded Inter and JetBrains Mono fonts and selected theme.
The notification runs in `otm-agent`, using Win32 on Windows, GTK 3 on Linux,
and AppKit on macOS. It does not launch Rust or depend on OpenGL. The fonts in
`agent/fonts` are shared with the main UI; they do not need to be installed.
It offers Copy report, Open log, Report issue and Close. Reporting opens a blank
GitHub issue; nothing is submitted or uploaded automatically.

The launcher hands off to an independent monitor and exits, leaving one main
OpenTerm UI process. Normal shutdown must explicitly acknowledge completion;
exit code zero alone is not considered proof of a clean exit. This also catches
forced Windows termination that returns zero. Ending the UI process or its
children leaves the monitor available to save the log and show the notification.

Crash logs are stored in:

- Windows: `%LOCALAPPDATA%\openterm\crashes`
- Linux: `$XDG_STATE_HOME/openterm/crashes`, or `~/.local/state/openterm/crashes`
- macOS: `~/Library/Logs/OpenTerm`

The displayed path is the actual saved file. If the profile directory cannot be
written, the agent uses a private temporary directory and displays that path.
Logs include the version, platform, PID, UTC timestamps, actual exit status and
the last 64 KiB of stderr. Rust panics emit a source location and backtrace;
native crashes may provide only an exit status or signal. Reports do not collect
environment variables, terminal buffers, SSH authentication frames or memory dumps. Review
diagnostics before sharing them.

If the notification renderer also fails, the agent falls back to a native Windows
dialog, macOS alert, or available Linux desktop notification tool and stderr.
Keep the matching `otm-agent` beside OpenTerm. A developer build without a matching
agent still starts, but prints that crash monitoring is unavailable. Explicitly
killing the monitor (or its entire process tree) or shutting down the OS cannot
be reported by that monitor.

<!-- codebase-chart:start -->
## codebase composition

Generated by `build-readme.bat` from non-empty Rust, Go, C, and Zig source lines; build scripts, outputs, and dependencies are excluded.

![OpenTerm source composition](assets/codebase-composition.svg)

| Language | Files | Non-empty lines | Share |
|----------|------:|----------------:|------:|
| Rust | 35 | 14760 | 78.3% |
| Go | 6 | 3643 | 19.3% |
| C | 2 | 317 | 1.7% |
| Zig | 1 | 141 | 0.7% |
| **Total** | **44** | **18861** | **100.0%** |
<!-- codebase-chart:end -->

## layout

```
openterm/
├── Cargo.toml           # rust manifest
├── build.rs             # orchestrates cc for vtparse.c + links prebuilt libfastgrid
├── build.bat            # Windows polyglot build orchestrator
├── build-readme.bat     # regenerate README language chart
├── build.sh             # Unix equivalent
├── src/                 # rust source
│   ├── main.rs          # eframe entry
│   ├── app.rs           # application state and frame loop
│   ├── app/             # views, dialogs, sessions, file jobs, and actions
│   ├── theme.rs         # runtime dark/light palette
│   ├── settings.rs      # theme + default-shell persistence
│   ├── pty.rs           # local shell via portable-pty
│   ├── ssh.rs           # shim over the go agent
│   ├── agent.rs         # framed-stdio client for the Go agent
│   ├── native.rs        # FFI to C parser + Zig grid
│   ├── term.rs          # vt renderer in egui
│   ├── editor.rs        # file tabs + syntect highlighting
│   ├── fs_tree.rs       # sidebar directory walker
│   └── system_info.rs   # readable cross-platform SysInfo commands
├── fuzz/                # cargo-fuzz target + VT escape-sequence dictionary
├── native/              # C + Zig sources
│   ├── vtparse.c        # vt100/xterm state-machine parser
│   ├── vtparse.h
│   └── fastgrid.zig     # grid scroll/insert/delete primitives
└── agent/               # go sidecar
    ├── main.go          # ssh + sftp daemon
    └── go.mod
```

## requirements

| Tool | Min version | Install / notes |
|------|-------------|-----------------|
| Rust | 1.77 | https://rustup.rs |
| Zig | 0.13 | https://ziglang.org/download/ |
| Go | 1.25 | https://go.dev/dl/ |
| C compiler | any supported | Windows MSVC targets require Visual Studio Build Tools (`cl.exe`) or `clang-cl`; macOS/Linux can use clang or gcc |

optional: `upx` for the `small` build profile.

## Windows downloads

Choose the regular or portable Windows x64 package from the [latest OpenTerm release](https://github.com/realsusmic/openterm/releases/latest).

- [Regular](https://github.com/realsusmic/openterm/releases/download/v0.2.0/openterm-v0.2.0-windows-x64.zip)
- [Portable](https://github.com/realsusmic/openterm/releases/download/v0.2.0/openterm-v0.2.0-windows-x64-portable.zip)

Extract the whole ZIP and run `openterm.exe`. Keep `otm-agent.exe` beside it
for SSH and SFTP. The portable package also keeps its settings in the adjacent
`openterm.ini`.

## build

### Windows

```cmd
build-readme.bat       :: regenerate README.md + language pie chart
build.bat              :: regular release -> dist\regular\
build.bat regular      :: same as above
build.bat portable     :: dist\portable\ with both exes + adjacent openterm.ini
build.bat debug        :: debug
build.bat small        :: release-small + upx
build.bat run          :: build release and launch
build.bat clean        :: nuke target\ and dist\
```

### macOS / Linux

```sh
./build.sh             # regular release -> dist/regular/
./build.sh regular
./build.sh portable    # dist/portable/ with both binaries + adjacent openterm.ini
./build.sh debug
./build.sh small
./build.sh run
./build.sh clean
```

### Flatpak (Linux)

Download the `.flatpak` file from the latest release, then install and run it:

```sh
flatpak install --user ./openterm-v0.2.0-linux-x86_64.flatpak
flatpak run dev.susmic.openterm
```

Build from source on Linux with Rust, Go, Python 3.11+, `flatpak`, and
`flatpak-builder` installed:

```sh
bash build-flatpak.sh
```

The script prepares locked Rust and Go dependencies, installs the GNOME 49 SDK
and its Rust/Go extensions from Flathub, and builds offline inside that SDK.
Zig 0.13.0 is downloaded with a pinned checksum. It writes the bundle to
`releases/openterm-v0.2.0-linux-<architecture>.flatpak`; x86_64 and aarch64 hosts
are supported. Temporary source and vendor copies are removed afterward.

Local shells use `flatpak-spawn --host --watch-bus`, so they run your host's
commands and exit when OpenTerm disconnects. This requires host-command D-Bus
permission. Home-folder, network, SSH-agent, GPU/display, and desktop secret
service access support the editor, remote sessions, rendering, and vault.
Treat the terminal as able to access your host, rather than as a strict isolation
boundary. The native Go notification uses GTK 3 supplied by the GNOME runtime.

### Releases

The `Build and release` GitHub Actions workflow builds and tests Windows regular,
Windows portable, and Linux x86_64 Flatpak packages from the same commit. It can
be run manually; enable its `publish` input to create the versioned GitHub
release after both builds pass. Version tags must match `Cargo.toml`.
Release packages and `SHA256SUMS.txt` are uploaded to GitHub Releases and remain
excluded from Git history. Release notes are maintained in `RELEASE_NOTES.md`.

The regular Windows and Unix scripts do the same three steps in order:

1. **Zig** → compile `native/fastgrid.zig` into `target/native/libfastgrid.{a,lib}`
2. **Go** → compile `agent/*.go` into the selected package directory
3. **Rust** → `cargo build --release` (invokes `build.rs` → `cc` compiles `vtparse.c`, links fastgrid), then copies `openterm{,.exe}` into that package directory

Regular packages contain the two static binaries. Portable packages contain
those same two binaries plus `openterm.ini`; the portable executable reads and
writes that INI beside itself instead of using the OS configuration directory.

## expected sizes (release, stripped)

- `openterm.exe` : ~9–12 MB
- `otm-agent.exe` : ~6–8 MB
- combined with `small` + upx : ~5 MB total

## security

- SSH host keys are checked against `~/.ssh/known_hosts`. First contact shows
  the SHA-256 fingerprint for explicit approval; changed keys hard-fail.
- SSH passwords and key passphrases are held in zeroizing Rust buffers, sent in
  raw length-prefixed frames outside JSON, and cleared by the Go agent after
  authentication. Agent crash dumps are disabled on Unix, and Windows Error
  Reporting is configured to exclude heap contents.
- Saved credentials are encrypted locally with XChaCha20-Poly1305. Password
  vaults derive their key with Argon2id; the master password is never written
  to disk. The derived key is zeroized and memory-locked while the vault is
  open.
- Optional unlock grace stores only the already-derived unlock key in the OS
  credential store (Windows Credential Manager, macOS Keychain, or Linux
  Secret Service), never the master password.

## runtime

OpenTerm loads `otm-agent` from the same directory as its executable. Keep the two
files together for SSH and SFTP.

The CMD Info command reports `%NUMBER_OF_PROCESSORS%`. On systems with multiple
processor groups, that value may be smaller than the machine's total logical
processor count.

The settings button controls dark/light appearance and the default shell used
for local tabs (PowerShell, WSL, Bash, or CMD). `Ctrl+T` opens a new tab for the
selected device. Regular builds store settings in the platform configuration
directory; portable builds use the adjacent `openterm.ini`.
