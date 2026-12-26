//! Bootstrap the independent Go crash supervisor.

use std::process::{Command, Stdio};

fn hidden(command: &mut Command) {
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        command.creation_flags(0x0800_0000);
    }
    #[cfg(not(windows))]
    let _ = command;
}

pub fn supervise() -> Option<i32> {
    if std::env::args_os().nth(1).as_deref() == Some(std::ffi::OsStr::new("--otm-supervised")) {
        return None;
    }
    let result = (|| -> anyhow::Result<i32> {
        let agent = crate::ssh::find_agent_binary()?;
        let mut probe = Command::new(&agent);
        hidden(&mut probe);
        let protocol = probe
            .arg("--crash-handler-version")
            .stdin(Stdio::null())
            .stderr(Stdio::null())
            .output()?;
        anyhow::ensure!(
            protocol.status.success() && protocol.stdout == b"openterm-crash-handler/2\n",
            "SSH helper lacks the crash supervisor; rebuild both binaries"
        );
        let mut command = Command::new(agent);
        hidden(&mut command);
        command
            .arg("--supervise")
            .arg("--app")
            .arg(std::env::current_exe()?)
            .arg("--settings")
            .arg(crate::settings::Settings::path()?)
            .arg("--version")
            .arg(env!("CARGO_PKG_VERSION"))
            .arg("--")
            .args(std::env::args_os().skip(1))
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null());
        // The launcher exits after handoff. The monitor must not remain inside
        // a live OpenTerm launcher tree that Task Manager can terminate.
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            const INDEPENDENT: u32 = 0x0800_0000 | 0x0000_0200;
            command.creation_flags(INDEPENDENT | 0x0100_0000); // break away when the host job permits it
            match command.spawn() {
                Ok(child) => drop(child),
                Err(error) if error.raw_os_error() == Some(5) => {
                    // Restricted host jobs may forbid breakaway. Still remove
                    // the extra launcher and create a separate process group.
                    command.creation_flags(INDEPENDENT);
                    drop(command.spawn()?);
                }
                Err(error) => return Err(error.into()),
            }
        }
        #[cfg(unix)]
        {
            use std::os::unix::process::CommandExt;
            unsafe {
                command.pre_exec(|| {
                    if libc::setsid() == -1 {
                        return Err(std::io::Error::last_os_error());
                    }
                    Ok(())
                });
            }
            drop(command.spawn()?);
        }
        Ok(0)
    })();
    match result {
        Ok(code) => Some(code),
        Err(error) => {
            // Local terminals still work if a developer runs cargo without
            // staging a matching sidecar. Packaged builds always include it.
            eprintln!("OpenTerm crash monitoring unavailable: {error:#}");
            None
        }
    }
}

pub fn mark_clean_shutdown() {
    let mut args = std::env::args_os().skip(1);
    if args.next().as_deref() != Some(std::ffi::OsStr::new("--otm-supervised"))
        || args.next().as_deref() != Some(std::ffi::OsStr::new("--otm-clean-exit"))
    {
        return;
    }
    if let Some(path) = args.next() {
        // Written only after run_native returns normally, never from Drop or
        // a panic handler. Exit code zero alone can also mean forced termination.
        if let Err(error) = std::fs::write(path, b"OpenTerm clean shutdown\n") {
            eprintln!("Could not confirm normal OpenTerm shutdown: {error}");
        }
    }
}

pub fn install_panic_hook() {
    std::panic::set_hook(Box::new(|info| {
        eprintln!(
            "OpenTerm {} panic: {info}\n{}",
            env!("CARGO_PKG_VERSION"),
            std::backtrace::Backtrace::force_capture()
        );
    }));
}
