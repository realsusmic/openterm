//! Sampling lifecycle and the compact host-monitor row.

use super::OpenTerm;
use crate::monitoring::{format_bytes, local_monitor, RawMetrics, Sampler, Usage, INTERVAL};
use crate::ssh::SftpHandle;
use crate::theme::*;
use std::sync::mpsc::{self, Receiver};
use std::time::{Duration, Instant};

pub(super) struct Monitoring {
    local_rx: Receiver<Usage>,
    local: Option<Usage>,
    remote_id: Option<u64>,
    remote: Option<Usage>,
    sampler: Sampler,
    pending: Option<(u64, Receiver<anyhow::Result<RawMetrics>>)>,
    last_request: Option<Instant>,
    error: Option<String>,
}

impl Monitoring {
    pub(super) fn new(ctx: egui::Context) -> Self {
        Self {
            local_rx: local_monitor(ctx),
            local: None,
            remote_id: None,
            remote: None,
            sampler: Sampler::default(),
            pending: None,
            last_request: None,
            error: None,
        }
    }

    fn poll(&mut self, ctx: &egui::Context, local: bool, source: Option<(u64, SftpHandle)>) {
        while let Ok(usage) = self.local_rx.try_recv() {
            self.local = Some(usage);
        }
        let id = source.as_ref().map(|(id, _)| *id);
        if self.remote_id != id {
            self.remote_id = id;
            self.remote = None;
            self.sampler = Sampler::default();
            self.last_request = None;
            self.error = None;
        }
        if let Some((request_id, rx)) = self.pending.as_ref() {
            let result = match rx.try_recv() {
                Ok(result) => Some(result),
                Err(mpsc::TryRecvError::Disconnected) => {
                    Some(Err(anyhow::anyhow!("host monitoring stopped")))
                }
                Err(mpsc::TryRecvError::Empty) => None,
            };
            if let Some(result) = result {
                if Some(*request_id) == id {
                    match result {
                        Ok(raw) => {
                            self.remote = Some(self.sampler.sample(raw, Instant::now()));
                            self.error = None;
                        }
                        Err(error) => {
                            self.error = Some(error.to_string());
                            self.last_request = Some(Instant::now());
                        }
                    }
                }
                self.pending = None;
            }
        }
        if local {
            return;
        }
        let interval = if self.error.is_some() {
            Duration::from_secs(5)
        } else {
            INTERVAL
        };
        if let Some((id, sftp)) = source {
            if self.pending.is_none()
                && self
                    .last_request
                    .map_or(true, |last| last.elapsed() >= interval)
            {
                let (tx, rx) = mpsc::channel();
                let ctx = ctx.clone();
                std::thread::spawn(move || {
                    let _ = tx.send(sftp.device_metrics());
                    ctx.request_repaint();
                });
                self.pending = Some((id, rx));
                self.last_request = Some(Instant::now());
            }
            ctx.request_repaint_after(INTERVAL);
        }
    }

    fn usage(&self, local: bool, session: Option<u64>) -> Option<&Usage> {
        let usage = if local {
            self.local.as_ref()
        } else if session == self.remote_id {
            self.remote.as_ref()
        } else {
            None
        };
        usage.filter(|usage| usage.sampled_at.elapsed() < Duration::from_secs(10))
    }
}

impl OpenTerm {
    pub(super) fn poll_metrics(&mut self, ctx: &egui::Context) {
        let remote = self.active_session().and_then(|session| {
            session
                .backend
                .as_ref()?
                .sftp()
                .map(|sftp| (session.id, sftp))
        });
        self.monitoring.poll(ctx, self.selected == "local", remote);
    }
}

pub(super) fn status_metrics(ui: &mut egui::Ui, app: &OpenTerm, rect: egui::Rect) {
    let local = app.selected == "local";
    let usage = app
        .monitoring
        .usage(local, app.active_session().map(|session| session.id));
    let unavailable =
        app.monitoring.error.as_deref().unwrap_or(
            "Waiting for host metrics. Monitoring is available for local and SSH sessions.",
        );
    draw_metrics(ui, usage, unavailable, local, rect);
}

fn draw_metrics(
    ui: &mut egui::Ui,
    usage: Option<&Usage>,
    unavailable: &str,
    local: bool,
    rect: egui::Rect,
) {
    let cpu = usage
        .and_then(|usage| usage.cpu)
        .map(|value| format!("{value:.0}%"))
        .unwrap_or_else(|| "—".into());
    let memory = usage
        .and_then(|usage| usage.memory_used.zip(usage.memory_total))
        .map(|(used, total)| {
            format!(
                "{} / {}",
                format_bytes(used as f64),
                format_bytes(total as f64)
            )
        })
        .unwrap_or_else(|| "—".into());
    let upload = usage
        .and_then(|usage| usage.upload)
        .map(|rate| format!("{}/s", format_bytes(rate)))
        .unwrap_or_else(|| "—".into());
    let download = usage
        .and_then(|usage| usage.download)
        .map(|rate| format!("{}/s", format_bytes(rate)))
        .unwrap_or_else(|| "—".into());
    let system_drive = std::env::var("SystemDrive").unwrap_or_else(|_| "C:".into());
    let disk = usage.and_then(|usage| {
        usage
            .disks
            .iter()
            .find(|disk| {
                disk.mount == "/"
                    || (local
                        && disk
                            .mount
                            .to_ascii_lowercase()
                            .starts_with(&system_drive.to_ascii_lowercase()))
            })
            .or_else(|| usage.disks.first())
    });
    let disk_text = disk
        .map(|disk| {
            format!(
                "{} {:.0}%",
                disk.mount,
                100.0 * disk.total.saturating_sub(disk.available) as f64 / disk.total.max(1) as f64
            )
        })
        .unwrap_or_else(|| "—".into());
    let disk_tip = usage
        .map(|usage| {
            usage
                .disks
                .iter()
                .map(|disk| {
                    format!(
                        "{}  {} / {} used",
                        disk.mount,
                        format_bytes(disk.total.saturating_sub(disk.available) as f64),
                        format_bytes(disk.total as f64)
                    )
                })
                .collect::<Vec<_>>()
                .join("\n")
        })
        .filter(|value| !value.is_empty())
        .unwrap_or_else(|| unavailable.into());
    let connections = usage
        .and_then(|usage| usage.connections)
        .map(|count| count.to_string())
        .unwrap_or_else(|| "—".into());

    ui.painter().line_segment(
        [rect.left_top(), rect.right_top()],
        egui::Stroke::new(1.0_f32, border()),
    );
    ui.allocate_new_ui(egui::UiBuilder::new().max_rect(rect.shrink2(egui::vec2(10.0, 1.0))), |ui| {
        egui::ScrollArea::horizontal().id_salt("ot_host_metrics").auto_shrink([false, false]).show(ui, |ui| {
            ui.horizontal(|ui| {
                ui.spacing_mut().item_spacing.x = 10.0;
                for (index, (label, value, tooltip)) in [
                    ("CPU", cpu, "Total processor usage on the selected device"),
                    ("RAM", memory, "Used / total physical memory on the selected device"),
                    ("↑", upload, "Upload rate across the selected device's non-loopback network interfaces"),
                    ("↓", download, "Download rate across the selected device's non-loopback network interfaces"),
                    ("Disk", disk_text, disk_tip.as_str()),
                    ("Connections", connections, "Established TCP connections on the selected device (IPv4 and IPv6)"),
                ].into_iter().enumerate() {
                    if index > 0 { ui.separator(); }
                    let tip = if usage.is_none() { unavailable } else { tooltip };
                    ui.label(egui::RichText::new(format!("{label} {value}")).font(mono(10.5)).color(if usage.is_some() { fg_dim() } else { fg_muted() })).on_hover_text(tip);
                }
            });
        });
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn bottom_row_renders_all_requested_metrics() {
        let ctx = egui::Context::default();
        let usage = Usage {
            cpu: Some(12.0),
            memory_total: Some(16 * 1024 * 1024 * 1024),
            memory_used: Some(512 * 1024 * 1024),
            upload: Some(1024.0),
            download: Some(2048.0),
            disks: vec![crate::monitoring::DiskUsage {
                mount: "/".into(),
                total: 100,
                available: 20,
            }],
            connections: Some(7),
            sampled_at: Instant::now(),
        };
        let output = ctx.run(
            egui::RawInput {
                screen_rect: Some(egui::Rect::from_min_size(
                    egui::Pos2::ZERO,
                    egui::vec2(1000.0, 28.0),
                )),
                ..Default::default()
            },
            |ctx| {
                egui::CentralPanel::default()
                    .frame(egui::Frame::none())
                    .show(ctx, |ui| {
                        draw_metrics(ui, Some(&usage), "unavailable", false, ui.max_rect());
                    });
            },
        );
        let labels: Vec<_> = output
            .shapes
            .iter()
            .filter_map(|shape| match &shape.shape {
                egui::Shape::Text(text) => Some(text.galley.job.text.as_str()),
                _ => None,
            })
            .collect();
        for expected in [
            "CPU 12%",
            "RAM 512.0 MiB / 16.0 GiB",
            "↑ 1.0 KiB/s",
            "↓ 2.0 KiB/s",
            "Disk / 80%",
            "Connections 7",
        ] {
            assert!(
                labels.contains(&expected),
                "missing {expected} in {labels:?}"
            );
        }
    }

    #[test]
    fn late_remote_reply_is_discarded_after_changing_device() {
        let (_, local_rx) = mpsc::channel();
        let (tx, rx) = mpsc::channel();
        let mut monitor = Monitoring {
            local_rx,
            local: None,
            remote_id: Some(7),
            remote: None,
            sampler: Sampler::default(),
            pending: Some((7, rx)),
            last_request: None,
            error: None,
        };
        tx.send(Ok(RawMetrics {
            cpu_percent: Some(90.0),
            ..Default::default()
        }))
        .unwrap();
        monitor.poll(&egui::Context::default(), true, None);
        assert!(monitor.remote.is_none() && monitor.pending.is_none());
        assert!(monitor.usage(false, None).is_none());
    }
}
