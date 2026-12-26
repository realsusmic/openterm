//! local pty backend (ConPTY on windows, openpty on unix) via portable-pty.

use crate::term::TermView;
use anyhow::{Context, Result};
use parking_lot::Mutex;
use portable_pty::{native_pty_system, ChildKiller, CommandBuilder, MasterPty, PtySize};
use std::io::{Read, Write};
use std::sync::Arc;
use std::thread;

pub struct LocalPty {
    master: Mutex<Box<dyn MasterPty + Send>>,
    writer: Mutex<Box<dyn Write + Send>>,
    killer: Option<Box<dyn ChildKiller + Send + Sync>>,
}

struct ReaderDone(Arc<TermView>);

impl Drop for ReaderDone {
    fn drop(&mut self) {
        let message: &[u8] = if thread::panicking() {
            b"\r\n\x1b[31m[PTY reader stopped unexpectedly]\x1b[0m\r\n"
        } else {
            b"\r\n\x1b[90m[process exited]\x1b[0m\r\n"
        };
        self.0.feed(message);
        crate::wake::poke();
    }
}

#[cfg(test)]
mod tests {
    #[test]
    fn reader_panic_still_notifies_the_terminal() {
        let term = super::Arc::new(super::TermView::new());
        let done = super::ReaderDone(term.clone());
        let reader = super::thread::spawn(move || {
            let _done = done;
            panic!("test reader panic");
        });
        assert!(reader.join().is_err());
        assert!(term
            .screen_text()
            .contains("PTY reader stopped unexpectedly"));
    }

    /// Output must reach the bounded terminal history even if the UI never
    /// draws a frame.
    #[test]
    fn output_is_consumed_without_ui_frames() {
        let (program, args) = if cfg!(windows) {
            (
                "cmd.exe",
                ["/d", "/c", "for /l %i in (1,1,7000) do @echo line %i"],
            )
        } else {
            ("/bin/sh", ["-e", "-c", "seq -f 'line %.0f' 1 7000"])
        };
        let term = super::Arc::new(super::TermView::new());
        let args = args.map(String::from);
        let pty = super::LocalPty::spawn_program(program, &args, 100, 30, term.clone()).unwrap();
        let deadline = std::time::Instant::now() + std::time::Duration::from_secs(40);
        while !term.screen_text().contains("line 7000") {
            assert!(
                std::time::Instant::now() < deadline,
                "{}",
                term.screen_text()
            );
            // ConPTY waits for the reply to its startup cursor query.
            let input = term.take_input();
            if !input.is_empty() {
                pty.write(&input);
            }
            std::thread::sleep(std::time::Duration::from_millis(20));
        }
        assert_eq!(term.history_len(), 5000);
    }
}

impl LocalPty {
    /// Output goes straight from the reader thread into `term`, whose history
    /// is bounded. Queueing it for the next frame would grow without limit
    /// whenever the UI stops drawing.
    pub fn spawn_program(
        program: &str,
        args: &[String],
        cols: u16,
        rows: u16,
        term: Arc<TermView>,
    ) -> Result<Self> {
        let pair = native_pty_system()
            .openpty(PtySize {
                rows,
                cols,
                pixel_width: 0,
                pixel_height: 0,
            })
            .context("openpty failed")?;

        let mut cmd = if cfg!(target_os = "linux") && std::env::var_os("FLATPAK_ID").is_some() {
            // Keep the PTY here, forwarding its descriptors to the host shell.
            // --watch-bus also ends that shell when the app disappears.
            let mut command = CommandBuilder::new("/usr/bin/flatpak-spawn");
            command.args([
                "--host",
                "--watch-bus",
                "--env=TERM=xterm-256color",
                "--env=COLORTERM=truecolor",
                "--env=TERM_PROGRAM=OpenTerm",
                program,
            ]);
            command
        } else {
            CommandBuilder::new(program)
        };
        for arg in args {
            cmd.arg(arg);
        }
        if let Some(home) = dirs::home_dir() {
            cmd.cwd(home);
        }
        cmd.env("TERM", "xterm-256color");
        cmd.env("COLORTERM", "truecolor");
        cmd.env("TERM_PROGRAM", "OpenTerm");

        let mut child = pair.slave.spawn_command(cmd).context("spawn shell")?;
        let killer = child.clone_killer();
        drop(pair.slave);

        let writer = pair.master.take_writer().context("take writer")?;
        let mut reader = pair.master.try_clone_reader().context("clone reader")?;

        thread::spawn(move || {
            let done = ReaderDone(term);
            let mut buf = [0u8; 16384];
            loop {
                match reader.read(&mut buf) {
                    Ok(0) | Err(_) => break,
                    Ok(n) => {
                        done.0.feed(&buf[..n]);
                        crate::wake::poke();
                    }
                }
            }
        });
        thread::spawn(move || {
            let _ = child.wait();
        });

        Ok(Self {
            master: Mutex::new(pair.master),
            writer: Mutex::new(writer),
            killer: Some(killer),
        })
    }

    pub fn write(&self, data: &[u8]) {
        let mut w = self.writer.lock();
        let _ = w.write_all(data);
        let _ = w.flush();
    }

    pub fn resize(&self, cols: u16, rows: u16) {
        let _ = self.master.lock().resize(PtySize {
            rows,
            cols,
            pixel_width: 0,
            pixel_height: 0,
        });
    }
}

impl Drop for LocalPty {
    fn drop(&mut self) {
        if let Some(mut k) = self.killer.take() {
            let _ = k.kill();
        }
    }
}

pub fn powershell_shell() -> Option<String> {
    if cfg!(windows) {
        which("pwsh.exe").or_else(|| which("powershell.exe"))
    } else {
        which("pwsh")
    }
}

pub fn posix_shell() -> Option<String> {
    if cfg!(windows) {
        return None;
    }
    std::env::var_os("SHELL")
        .map(std::path::PathBuf::from)
        .filter(|path| path.is_file())
        .map(|path| path.to_string_lossy().into_owned())
        .or_else(|| which("bash"))
        .or_else(|| which("zsh"))
        .or_else(|| which("sh"))
        .or_else(|| {
            std::path::Path::new("/bin/sh")
                .is_file()
                .then(|| "/bin/sh".into())
        })
}

pub fn cmd_shell() -> Option<String> {
    std::env::var_os("ComSpec")
        .map(std::path::PathBuf::from)
        .filter(|path| path.is_file())
        .map(|path| path.to_string_lossy().into_owned())
        .or_else(|| which("cmd.exe"))
        .or_else(|| which("cmd"))
}

pub fn wsl_shell() -> Option<String> {
    cfg!(windows).then(|| which("wsl.exe")).flatten()
}

fn which(bin: &str) -> Option<String> {
    let path = std::env::var_os("PATH")?;
    std::env::split_paths(&path)
        .map(|p| p.join(bin))
        .find(|p| p.is_file())
        .map(|p| p.to_string_lossy().into_owned())
}
