OpenTerm v0.2.0 adds Linux Flatpak packaging and updates the terminal, transfers, and crash reporting.

- Native Go crash notifications with OpenTerm's bundled fonts, theme, rounded buttons, and a custom scrollbar. Real crash logs stay on the device until shared.
- Image and video files open in the system's default viewer; other binary files retain download and hex-view options.
- A device status bar shows CPU, memory, network rates, disk usage, and connection counts.
- Better Braille/block-character rendering for terminal applications, compact scrollback, cached text layout, and background parsing of local terminal output.
- Settings files are initialized explicitly, save errors remain visible, and startup respects the saved window position.
- Updated SSH/SFTP agent, persistent labeled Linux metrics collector, and consolidated platform implementation files.
- Source-based Flatpak builds with offline dependencies, desktop integration, and host shell support.

Downloads:

- `windows-x64.zip`: extract both executables into the same folder.
- `windows-x64-portable.zip`: includes an adjacent `openterm.ini`.
- `linux-x86_64.flatpak`: install with `flatpak install --user ./openterm-v0.2.0-linux-x86_64.flatpak`.

Flatpak requires home-folder access for files and SSH keys, network access for remote sessions, the desktop secret service for the vault, and permission to launch host commands for local shells. It does not provide strict host isolation for commands you run.

Checksums are in `SHA256SUMS.txt`. No application binaries are committed to the source repository.
