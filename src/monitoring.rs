//! Background host sampling and conversion of cumulative counters to live rates.

use serde::{Deserialize, Serialize};
use std::sync::mpsc::{self, Receiver};
use std::time::{Duration, Instant};
use sysinfo::{Disks, Networks, System};

pub const INTERVAL: Duration = Duration::from_secs(2);

#[derive(Clone, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct NetworkCounters {
    pub name: String,
    pub received: u64,
    pub transmitted: u64,
}

#[derive(Clone, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct DiskUsage {
    pub mount: String,
    pub total: u64,
    pub available: u64,
}

#[derive(Clone, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct RawMetrics {
    pub cpu_total: Option<u64>,
    pub cpu_idle: Option<u64>,
    pub cpu_percent: Option<f32>,
    pub memory_total: Option<u64>,
    pub memory_available: Option<u64>,
    pub networks: Vec<NetworkCounters>,
    pub disks: Vec<DiskUsage>,
    pub connections: Option<u64>,
}

pub struct Usage {
    pub cpu: Option<f32>,
    pub memory_total: Option<u64>,
    pub memory_used: Option<u64>,
    pub upload: Option<f64>,
    pub download: Option<f64>,
    pub disks: Vec<DiskUsage>,
    pub connections: Option<u64>,
    pub sampled_at: Instant,
}

#[derive(Default)]
pub struct Sampler {
    previous: Option<(Instant, RawMetrics)>,
}

impl Sampler {
    pub fn sample(&mut self, raw: RawMetrics, at: Instant) -> Usage {
        let cpu = raw
            .cpu_percent
            .filter(|value| value.is_finite())
            .map(|value| value.clamp(0.0, 100.0))
            .or_else(|| {
                let (_, previous) = self.previous.as_ref()?;
                let total = raw.cpu_total?.checked_sub(previous.cpu_total?)?;
                let idle = raw.cpu_idle?.checked_sub(previous.cpu_idle?)?;
                (total > 0 && idle <= total).then(|| 100.0 * (total - idle) as f32 / total as f32)
            });
        let rates = self.previous.as_ref().and_then(|(before, previous)| {
            let elapsed = at.saturating_duration_since(*before).as_secs_f64();
            if elapsed <= 0.0 {
                return None;
            }
            let mut received = 0u64;
            let mut transmitted = 0u64;
            for network in &raw.networks {
                if let Some(old) = previous
                    .networks
                    .iter()
                    .find(|old| old.name == network.name)
                {
                    received = received
                        .saturating_add(network.received.checked_sub(old.received).unwrap_or(0));
                    transmitted = transmitted.saturating_add(
                        network
                            .transmitted
                            .checked_sub(old.transmitted)
                            .unwrap_or(0),
                    );
                }
            }
            Some((received as f64 / elapsed, transmitted as f64 / elapsed))
        });
        let usage = Usage {
            cpu,
            memory_total: raw.memory_total.filter(|&total| total > 0),
            memory_used: raw
                .memory_total
                .zip(raw.memory_available)
                .map(|(total, available)| total.saturating_sub(available)),
            download: rates.map(|(received, _)| received),
            upload: rates.map(|(_, transmitted)| transmitted),
            disks: raw.disks.clone(),
            connections: raw.connections,
            sampled_at: at,
        };
        self.previous = Some((at, raw));
        usage
    }
}

/// This worker never refreshes processes or performs disk queries on the UI thread.
pub fn local_monitor(ctx: egui::Context) -> Receiver<Usage> {
    let (tx, rx) = mpsc::sync_channel(1);
    std::thread::spawn(move || {
        let mut system = System::new();
        let mut disks = Disks::new_with_refreshed_list();
        let mut networks = Networks::new_with_refreshed_list();
        let mut sampler = Sampler::default();
        let mut first = true;
        loop {
            system.refresh_memory();
            system.refresh_cpu_usage();
            disks.refresh();
            networks.refresh();
            let raw = RawMetrics {
                cpu_percent: (!first).then(|| system.global_cpu_usage()),
                memory_total: Some(system.total_memory()),
                memory_available: Some(system.available_memory()),
                networks: networks
                    .iter()
                    .filter(|(name, _)| {
                        let name = name.to_ascii_lowercase();
                        name != "lo" && name != "lo0" && !name.contains("loopback")
                    })
                    .map(|(name, data)| NetworkCounters {
                        name: name.clone(),
                        received: data.total_received(),
                        transmitted: data.total_transmitted(),
                    })
                    .collect(),
                disks: disks
                    .iter()
                    .filter(|disk| disk.total_space() > 0)
                    .map(|disk| DiskUsage {
                        mount: disk.mount_point().display().to_string(),
                        total: disk.total_space(),
                        available: disk.available_space(),
                    })
                    .collect(),
                connections: local_connections(),
                ..Default::default()
            };
            let usage = sampler.sample(raw, Instant::now());
            if tx.send(usage).is_err() {
                break;
            }
            ctx.request_repaint();
            first = false;
            std::thread::sleep(INTERVAL);
        }
    });
    rx
}

#[cfg(windows)]
fn local_connections() -> Option<u64> {
    use windows_sys::Win32::NetworkManagement::IpHelper::{GetTcpStatisticsEx, MIB_TCPSTATS_LH};
    use windows_sys::Win32::Networking::WinSock::{AF_INET, AF_INET6};
    let mut count = 0;
    let mut available = false;
    for family in [AF_INET, AF_INET6] {
        let mut stats: MIB_TCPSTATS_LH = unsafe { std::mem::zeroed() };
        if unsafe { GetTcpStatisticsEx(&mut stats, family as u32) } == 0 {
            count += u64::from(stats.dwCurrEstab);
            available = true;
        }
    }
    available.then_some(count)
}

#[cfg(target_os = "linux")]
fn local_connections() -> Option<u64> {
    let mut count = 0;
    let mut available = false;
    for path in ["/proc/net/tcp", "/proc/net/tcp6"] {
        if let Ok(contents) = std::fs::read_to_string(path) {
            count += contents
                .lines()
                .filter(|line| line.split_whitespace().nth(3) == Some("01"))
                .count() as u64;
            available = true;
        }
    }
    available.then_some(count)
}

#[cfg(all(not(windows), not(target_os = "linux")))]
fn local_connections() -> Option<u64> {
    std::process::Command::new("netstat")
        .args(["-an", "-p", "tcp"])
        .output()
        .ok()
        .filter(|output| output.status.success())
        .map(|output| {
            String::from_utf8_lossy(&output.stdout)
                .lines()
                .filter(|line| line.split_whitespace().last() == Some("ESTABLISHED"))
                .count() as u64
        })
}

pub fn format_bytes(bytes: f64) -> String {
    if bytes >= 1024.0 * 1024.0 * 1024.0 {
        format!("{:.1} GiB", bytes / (1024.0 * 1024.0 * 1024.0))
    } else if bytes >= 1024.0 * 1024.0 {
        format!("{:.1} MiB", bytes / (1024.0 * 1024.0))
    } else if bytes >= 1024.0 {
        format!("{:.1} KiB", bytes / 1024.0)
    } else {
        format!("{bytes:.0} B")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rates_use_elapsed_time_and_ignore_new_or_reset_interfaces() {
        let at = Instant::now();
        let mut sampler = Sampler::default();
        let mut raw = RawMetrics {
            cpu_total: Some(1000),
            cpu_idle: Some(700),
            memory_total: Some(1024),
            memory_available: Some(0),
            networks: vec![NetworkCounters {
                name: "eth0".into(),
                received: 100,
                transmitted: 200,
            }],
            ..Default::default()
        };
        let first = sampler.sample(raw.clone(), at);
        assert!(first.cpu.is_none() && first.upload.is_none());
        assert_eq!(first.memory_used, Some(1024));
        raw.cpu_total = Some(1200);
        raw.cpu_idle = Some(850);
        raw.networks[0].received = 500;
        raw.networks[0].transmitted = 300;
        raw.networks.push(NetworkCounters {
            name: "new".into(),
            received: 1_000_000,
            transmitted: 2_000_000,
        });
        let second = sampler.sample(raw.clone(), at + Duration::from_secs(2));
        assert_eq!(second.cpu, Some(25.0));
        assert_eq!(second.download, Some(200.0));
        assert_eq!(second.upload, Some(50.0));
        raw.cpu_total = Some(10);
        raw.cpu_idle = Some(5);
        raw.networks[0].received = 0;
        raw.networks[0].transmitted = 0;
        let reset = sampler.sample(raw, at + Duration::from_secs(4));
        assert!(reset.cpu.is_none());
        assert_eq!(reset.upload, Some(0.0));
        assert_eq!(reset.download, Some(0.0));
    }

    #[test]
    fn missing_metrics_remain_unknown_and_bad_memory_cannot_underflow() {
        let mut sampler = Sampler::default();
        let empty = sampler.sample(RawMetrics::default(), Instant::now());
        assert!(empty.memory_total.is_none() && empty.memory_used.is_none() && empty.cpu.is_none());
        let clamped = sampler.sample(
            RawMetrics {
                memory_total: Some(100),
                memory_available: Some(200),
                cpu_percent: Some(f32::NAN),
                ..Default::default()
            },
            Instant::now(),
        );
        assert_eq!(clamped.memory_used, Some(0));
        assert!(clamped.cpu.is_none());
        let reply: crate::agent::AgentMsg = serde_json::from_str(
            r#"{"ok":true,"metrics":{"memory_total":1024,"memory_available":512,"connections":0}}"#,
        )
        .unwrap();
        assert_eq!(reply.metrics.unwrap().connections, Some(0));
    }

    #[test]
    fn local_monitor_samples_live_memory_and_warms_up_cpu_rates() {
        let receiver = local_monitor(egui::Context::default());
        let first = receiver
            .recv_timeout(Duration::from_secs(15))
            .expect("local sampler did not start");
        assert!(first.memory_total.is_some_and(|total| total > 0));
        assert!(first.cpu.is_none() && first.upload.is_none());
        let second = receiver
            .recv_timeout(Duration::from_secs(8))
            .expect("local sampler did not refresh");
        assert!(second.cpu.is_some_and(|cpu| (0.0..=100.0).contains(&cpu)));
        assert!(second.upload.is_some_and(|rate| rate >= 0.0));
        assert!(second.download.is_some_and(|rate| rate >= 0.0));
        #[cfg(windows)]
        assert!(second.connections.is_some());
    }
}
