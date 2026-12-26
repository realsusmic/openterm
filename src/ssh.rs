//! ssh — thin shim preserving the SshSession/SshConfig API from v0.1.
//! Delegates all actual SSH work to the go `otm-agent` sidecar (see agent.rs).

use crate::agent::{Agent, AgentMsg, AuthSpec, DeviceInfo, DirectoryListing, SyncChange};
use anyhow::{anyhow, Context, Result};
use parking_lot::Mutex;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::Receiver;
use std::sync::Arc;
use std::time::{Duration, Instant};
use zeroize::{Zeroize, ZeroizeOnDrop, Zeroizing};

/// Process-wide handle to the running `otm-agent` sidecar. Spawned on first use.
static AGENT: Mutex<Option<Arc<Agent>>> = Mutex::new(None);

fn agent() -> Result<Arc<Agent>> {
    let mut slot = AGENT.lock();
    if let Some(a) = slot.as_ref().filter(|agent| agent.is_running()) {
        return Ok(a.clone());
    }
    let exe = find_agent_binary()?;
    let a = Arc::new(Agent::spawn(&exe)?);
    *slot = Some(a.clone());
    Ok(a)
}

pub(crate) fn find_agent_binary() -> Result<std::path::PathBuf> {
    let exe = std::env::current_exe().context("locate OpenTerm executable")?;
    let name = if cfg!(windows) {
        "otm-agent.exe"
    } else {
        "otm-agent"
    };
    let candidate = exe.with_file_name(name);
    if candidate.is_file() {
        Ok(candidate)
    } else {
        Err(anyhow!("SSH helper not found at {}", candidate.display()))
    }
}

#[derive(Clone)]
pub struct SshConfig {
    pub host: String,
    pub port: u16,
    pub user: String,
    pub auth: SshAuth,
    pub(crate) trust_host_key: Option<String>,
    pub(crate) replace_host_key: bool,
    pub(crate) known_fingerprints: Vec<String>,
}

#[derive(Clone, Zeroize, ZeroizeOnDrop)]
pub enum SshAuth {
    Password(Zeroizing<String>),
    KeyFile {
        path: String,
        passphrase: Option<Zeroizing<String>>,
    },
    Agent,
}

#[derive(Debug)]
pub struct HostKeyPrompt {
    pub host: String,
    pub fingerprint: String,
    pub key: String,
    pub known_hosts: String,
    pub known_fingerprints: Vec<String>,
    pub changed: bool,
}

impl std::fmt::Display for HostKeyPrompt {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(
            f,
            "unknown SSH host key for {} ({})",
            self.host, self.fingerprint
        )
    }
}

impl std::error::Error for HostKeyPrompt {}

impl SshAuth {
    fn to_spec(&self) -> AuthSpec {
        match self {
            SshAuth::Password(_) => AuthSpec {
                kind: "password".into(),
                key_path: None,
            },
            SshAuth::KeyFile { path, .. } => AuthSpec {
                kind: "key".into(),
                key_path: Some(path.clone()),
            },
            SshAuth::Agent => AuthSpec {
                kind: "agent".into(),
                key_path: None,
            },
        }
    }

    fn secret(&self) -> Option<&[u8]> {
        match self {
            Self::Password(password) => Some(password.as_bytes()),
            Self::KeyFile {
                passphrase: Some(passphrase),
                ..
            } => Some(passphrase.as_bytes()),
            Self::KeyFile {
                passphrase: None, ..
            }
            | Self::Agent => None,
        }
    }
}

pub struct SshSession {
    agent: Arc<Agent>,
    pub session_id: String,
    pub channel_id: String,
    pub label: String,
    /// Held until `attach` hands it to the output thread.
    rx: Mutex<Option<Receiver<AgentMsg>>>,
    ended: Arc<Mutex<Option<String>>>,
    closed: Arc<AtomicBool>,
}

/// Cloneable SFTP-only view of an SSH connection. It deliberately does not
/// disconnect the session when dropped, so directory loads can run on worker
/// threads while the terminal remains owned by `SshSession`.
#[derive(Clone)]
pub struct SftpHandle {
    agent: Arc<Agent>,
    session_id: String,
}

impl SftpHandle {
    pub fn list_dir(&self, path: &str) -> Result<DirectoryListing> {
        self.agent.sftp_list(&self.session_id, path)
    }

    pub fn read_file(&self, path: &str) -> Result<Vec<u8>> {
        self.agent.sftp_read(&self.session_id, path)
    }

    pub fn write_file(&self, path: &str, data: &[u8]) -> Result<()> {
        self.agent.sftp_write(&self.session_id, path, data)
    }

    pub fn download(&self, remote: &str, local: &str, recursive: bool) -> Result<String> {
        self.agent.sftp_transfer(
            &self.session_id,
            if recursive {
                "sftp_get_tree"
            } else {
                "sftp_get"
            },
            remote,
            local,
        )
    }

    pub fn upload(&self, local: &str, remote: &str, recursive: bool) -> Result<String> {
        self.agent.sftp_transfer(
            &self.session_id,
            if recursive {
                "sftp_put_tree"
            } else {
                "sftp_put"
            },
            remote,
            local,
        )
    }

    pub fn sync_plan(&self, remote: &str, local: &str, direction: &str) -> Result<Vec<SyncChange>> {
        self.agent
            .sftp_sync_plan(&self.session_id, remote, local, direction)
    }

    pub fn sync_apply(&self, remote: &str, local: &str, direction: &str) -> Result<String> {
        self.agent
            .sftp_sync_apply(&self.session_id, remote, local, direction)
    }

    pub fn device_info(&self) -> Result<DeviceInfo> {
        self.agent.device_info(&self.session_id)
    }

    pub fn device_metrics(&self) -> Result<crate::monitoring::RawMetrics> {
        self.agent.device_metrics(&self.session_id)
    }
}

impl SshSession {
    /// Connect — matches the v0.1 API. Lazily boots the shared agent on first call.
    pub fn connect(cfg: SshConfig, cols: u16, rows: u16) -> Result<Self> {
        let agent = agent()?;
        let session_id = uuid::Uuid::new_v4().to_string();
        let channel_id = uuid::Uuid::new_v4().to_string();
        let rx = agent.subscribe();

        agent.dial(
            &session_id,
            &cfg.host,
            cfg.port,
            &cfg.user,
            cfg.auth.to_spec(),
            cfg.auth.secret(),
            cfg.trust_host_key.clone(),
            cfg.replace_host_key,
            cfg.known_fingerprints.clone(),
        )?;

        // wait for dial reply (bounded)
        let deadline = Instant::now() + Duration::from_secs(15);
        let mut connected = false;
        let mut err_msg = String::new();
        while Instant::now() < deadline {
            match rx.recv_timeout(Duration::from_millis(200)) {
                Ok(m) if m.op.as_deref() == Some("agent_exit") => {
                    return Err(anyhow!(m
                        .err
                        .unwrap_or_else(|| "SSH helper exited unexpectedly".into())));
                }
                Ok(m) if m.id.as_deref() == Some(session_id.as_str()) => {
                    if m.op.as_deref() == Some("host_key") {
                        return Err(HostKeyPrompt {
                            host: format!("{}:{}", cfg.host, cfg.port),
                            fingerprint: m
                                .fingerprint
                                .unwrap_or_else(|| "unknown fingerprint".into()),
                            key: m.host_key.unwrap_or_default(),
                            known_hosts: m.known_hosts.unwrap_or_default(),
                            known_fingerprints: m.known_fingerprints.unwrap_or_default(),
                            changed: m.replace_host_key.unwrap_or(false),
                        }
                        .into());
                    }
                    if m.ok.unwrap_or(false) {
                        connected = true;
                        break;
                    }
                    err_msg = m.err.unwrap_or_else(|| "unknown error".into());
                    break;
                }
                Ok(_) | Err(std::sync::mpsc::RecvTimeoutError::Timeout) => continue,
                Err(_) => break,
            }
        }
        if !connected {
            return Err(anyhow!("ssh dial failed: {err_msg}"));
        }

        let session = Self {
            agent,
            session_id,
            channel_id,
            label: format!("ssh · {}@{}", cfg.user, cfg.host),
            rx: Mutex::new(None),
            ended: Arc::default(),
            closed: Arc::default(),
        };
        session.open_shell(&rx, cols, rows)?;
        *session.rx.lock() = Some(rx);
        Ok(session)
    }

    fn open_shell(&self, rx: &Receiver<AgentMsg>, cols: u16, rows: u16) -> Result<()> {
        self.agent
            .exec_shell(&self.session_id, &self.channel_id, cols, rows)?;
        let deadline = Instant::now() + Duration::from_secs(15);
        while Instant::now() < deadline {
            let Ok(msg) = rx.recv_timeout(deadline.saturating_duration_since(Instant::now()))
            else {
                break;
            };
            if msg.op.as_deref() == Some("agent_exit") {
                return Err(anyhow!(msg
                    .err
                    .unwrap_or_else(|| "SSH helper exited".into())));
            }
            if msg.channel.as_deref() == Some(self.channel_id.as_str()) {
                return if msg.ok == Some(true) {
                    Ok(())
                } else {
                    Err(anyhow!(msg
                        .err
                        .unwrap_or_else(|| "couldn't open SSH shell".into())))
                };
            }
        }
        Err(anyhow!("SSH shell did not open before the timeout"))
    }

    pub fn write(&self, data: &[u8]) -> Result<()> {
        self.agent
            .write(&self.channel_id, data)
            .context("write to SSH helper")
    }
    pub fn resize(&self, cols: u16, rows: u16) -> Result<()> {
        self.agent
            .resize(&self.channel_id, cols, rows)
            .context("resize SSH shell")
    }
    /// Feed shell output into `term` from a background thread, so nothing
    /// queues up if the UI stops drawing.
    pub fn attach(&self, term: Arc<crate::term::TermView>) {
        let Some(rx) = self.rx.lock().take() else {
            return;
        };
        let ended = self.ended.clone();
        let closed = self.closed.clone();
        let channel_id = self.channel_id.clone();
        std::thread::spawn(move || {
            while let Ok(m) = rx.recv() {
                // `drop` sets this before asking the helper to disconnect; the
                // helper's reply then wakes this loop.
                if closed.load(Ordering::Acquire) {
                    break;
                }
                if m.op.as_deref() == Some("agent_exit") {
                    ended
                        .lock()
                        .get_or_insert_with(|| m.err.unwrap_or_else(|| "SSH helper exited".into()));
                } else if m.channel.as_deref() == Some(channel_id.as_str()) {
                    if let Some(error) = m.err {
                        ended.lock().get_or_insert(error);
                    } else if m.stream.as_deref() == Some("exit") {
                        ended
                            .lock()
                            .get_or_insert_with(|| "Remote shell exited".into());
                    } else if let Some(data) = crate::agent::decode_data(&m) {
                        term.feed(&data);
                    }
                } else {
                    continue;
                }
                crate::wake::poke();
            }
        });
    }
    pub fn ended(&self) -> Option<String> {
        self.ended.lock().clone()
    }
    pub fn sftp(&self) -> SftpHandle {
        SftpHandle {
            agent: self.agent.clone(),
            session_id: self.session_id.clone(),
        }
    }
}

impl Drop for SshSession {
    fn drop(&mut self) {
        self.closed.store(true, Ordering::Release);
        let _ = self.agent.disconnect(&self.session_id);
    }
}
