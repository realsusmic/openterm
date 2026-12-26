//! Lightweight default-app viewing for images and videos.
use anyhow::{Context, Result};
use egui::Ui;
use std::{
    path::{Path, PathBuf},
    sync::mpsc,
};

pub enum FileContent {
    Bytes(Vec<u8>),
    Media(MediaView),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum MediaKind {
    Image,
    Video,
}

fn extension(path: &Path) -> String {
    path.extension()
        .unwrap_or_default()
        .to_string_lossy()
        .to_ascii_lowercase()
}

pub fn media_kind(path: &Path) -> Option<MediaKind> {
    match extension(path).as_str() {
        "png" | "jpg" | "jpeg" | "jpe" | "jfif" | "gif" | "bmp" | "dib" | "ico" | "webp"
        | "tif" | "tiff" | "avif" | "heic" | "heif" | "apng" | "svg" => Some(MediaKind::Image),
        "mp4" | "m4v" | "mov" | "mkv" | "webm" | "avi" | "wmv" | "mpg" | "mpeg" | "ogv" | "3gp" => {
            Some(MediaKind::Video)
        }
        _ => None,
    }
}

fn sniff_image_extension(bytes: &[u8]) -> Option<&'static str> {
    let format = image::guess_format(bytes).ok()?;
    format
        .extensions_str()
        .iter()
        .copied()
        .find(|ext| media_kind(Path::new(&format!("image.{ext}"))) == Some(MediaKind::Image))
}

pub fn prepare_bytes(_path: &Path, bytes: Vec<u8>) -> Result<FileContent> {
    if let Some(ext) = sniff_image_extension(&bytes) {
        // Give extensionless images a safe image suffix for the OS association.
        let path = media_cache_path(&format!("image.{ext}"))?;
        std::fs::write(&path, bytes).context("save image for the default viewer")?;
        return Ok(FileContent::Media(MediaView::new(path)?));
    }
    Ok(FileContent::Bytes(bytes))
}

pub struct MediaView {
    path: PathBuf,
    kind: MediaKind,
    launch: bool,
    pending: Option<mpsc::Receiver<Result<()>>>,
    error: Option<String>,
}

impl MediaView {
    pub fn new(path: PathBuf) -> Result<Self> {
        anyhow::ensure!(path.is_file(), "media must be a regular file");
        let path = path.canonicalize()?;
        let kind = media_kind(&path).context("unsupported media extension")?;
        Ok(Self {
            path,
            kind,
            launch: true,
            pending: None,
            error: None,
        })
    }

    pub fn ui(&mut self, ui: &mut Ui) {
        if let Some(rx) = &self.pending {
            match rx.try_recv() {
                Ok(result) => {
                    self.error = result.err().map(|error| format!("{error:#}"));
                    self.pending = None;
                }
                Err(mpsc::TryRecvError::Disconnected) => {
                    self.error = Some("Default app launcher stopped".into());
                    self.pending = None;
                }
                Err(mpsc::TryRecvError::Empty) => {}
            }
        }
        ui.add_space(20.0);
        ui.heading(if self.kind == MediaKind::Image {
            "Image"
        } else {
            "Video"
        });
        ui.label(if self.kind == MediaKind::Image {
            "This image opens in your device's default image app."
        } else {
            "Playback opens in your device's default video player."
        });
        if self.pending.is_some() {
            ui.spinner();
        }
        let label = if self.kind == MediaKind::Image {
            "Open image viewer"
        } else {
            "Open video player"
        };
        if ui
            .add_enabled(self.pending.is_none(), egui::Button::new(label))
            .clicked()
        {
            self.launch = true;
        }
        if let Some(error) = &self.error {
            ui.colored_label(crate::theme::red(), error);
        }
        if self.launch && self.pending.is_none() {
            self.launch = false;
            self.error = None;
            let path = self.path.clone();
            let (tx, rx) = mpsc::channel();
            std::thread::spawn(move || {
                let _ = tx.send(open_local_file(&path));
                crate::wake::poke();
            });
            self.pending = Some(rx);
        }
    }
}

pub(crate) fn open_local_file(path: &Path) -> Result<()> {
    anyhow::ensure!(
        path.is_absolute() && path.is_file(),
        "file is no longer available"
    );
    #[cfg(windows)]
    {
        use std::os::windows::ffi::OsStrExt;
        use windows_sys::Win32::{System::Com::*, UI::Shell::*};
        // Select the existing media association; never build a shell command.
        // Strip canonicalize's extended-path prefix for media players that reject it.
        let display = path.to_string_lossy();
        let display = display
            .strip_prefix(r"\\?\UNC\")
            .map(|s| format!(r"\\{s}"))
            .unwrap_or_else(|| display.strip_prefix(r"\\?\").unwrap_or(&display).to_owned());
        let file: Vec<u16> = std::ffi::OsStr::new(&display)
            .encode_wide()
            .chain(Some(0))
            .collect();
        let verb: Vec<u16> = "open\0".encode_utf16().collect();
        // Default media apps may be COM delegates. Complete the shell handoff
        // before this worker exits; its thread has no message loop.
        let initialized = unsafe {
            CoInitializeEx(
                std::ptr::null(),
                (COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE) as u32,
            )
        };
        anyhow::ensure!(
            initialized >= 0,
            "couldn't initialize the file viewer ({initialized:#x})"
        );
        let mut info: SHELLEXECUTEINFOW = unsafe { std::mem::zeroed() };
        info.cbSize = std::mem::size_of::<SHELLEXECUTEINFOW>() as u32;
        info.fMask = SEE_MASK_NOASYNC | SEE_MASK_FLAG_NO_UI;
        info.lpVerb = verb.as_ptr();
        info.lpFile = file.as_ptr();
        info.nShow = windows_sys::Win32::UI::WindowsAndMessaging::SW_SHOWNORMAL;
        let opened = unsafe { ShellExecuteExW(&mut info) } != 0;
        let error = std::io::Error::last_os_error();
        unsafe {
            CoUninitialize();
        }
        anyhow::ensure!(
            opened,
            "couldn't open the file: {error}; choose a default app in Windows Settings"
        );
    }
    #[cfg(not(windows))]
    {
        let status = std::process::Command::new(if cfg!(target_os = "macos") {
            "open"
        } else {
            "xdg-open"
        })
        .arg(path)
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
        .status()
        .context("open the default file viewer")?;
        anyhow::ensure!(
            status.success(),
            "couldn't open the default file viewer; associate this file type with an installed app"
        );
    }
    Ok(())
}

/// Retain downloaded media while an external viewer may still be reading it.
pub fn media_cache_path(remote: &str) -> Result<PathBuf> {
    let source = Path::new(remote);
    anyhow::ensure!(media_kind(source).is_some(), "unsupported media extension");
    let base = dirs::cache_dir()
        .context("no media cache directory available")?
        .join("openterm");
    let dir = base.join("media-previews");
    std::fs::create_dir_all(&dir)?;
    let now = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)?
        .as_secs();
    // Also expire video previews created before images shared the media cache.
    for directory in [&dir, &base.join("video-previews")] {
        if let Ok(entries) = std::fs::read_dir(directory) {
            for entry in entries.flatten() {
                let name = entry.file_name().to_string_lossy().into_owned();
                if expired_preview(&name, now) && media_kind(&entry.path()).is_some() {
                    if let Ok(metadata) = entry.path().symlink_metadata() {
                        if metadata.is_file() {
                            let _ = std::fs::remove_file(entry.path());
                        }
                    }
                }
            }
        }
    }
    Ok(dir.join(format!(
        "{}.{now}.{}",
        uuid::Uuid::new_v4(),
        extension(source)
    )))
}

fn expired_preview(name: &str, now: u64) -> bool {
    let mut parts = name.split('.');
    if !parts
        .next()
        .is_some_and(|id| uuid::Uuid::parse_str(id).is_ok())
    {
        return false;
    }
    parts
        .next()
        .and_then(|time| time.parse::<u64>().ok())
        .is_some_and(|created| now.saturating_sub(created) > 7 * 24 * 3600)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn media_uses_image_or_video_associations_and_rejects_executable_suffixes() {
        assert_eq!(media_kind(Path::new("photo.PNG")), Some(MediaKind::Image));
        assert_eq!(media_kind(Path::new("photo.heic")), Some(MediaKind::Image));
        assert_eq!(media_kind(Path::new("photo.tiff")), Some(MediaKind::Image));
        assert_eq!(media_kind(Path::new("movie.MP4")), Some(MediaKind::Video));
        assert_eq!(media_kind(Path::new("photo.png.exe")), None);
        assert_eq!(media_kind(Path::new("readme.txt")), None);
    }

    #[test]
    fn signatures_are_identified_without_decoding_and_other_files_remain_bytes() {
        let png = include_bytes!("../assets/icons/openterm.png");
        assert_eq!(sniff_image_extension(png), Some("png"));
        assert_eq!(sniff_image_extension(b"GIF89a"), Some("gif"));
        assert_eq!(sniff_image_extension(b"plain text"), None);
        assert!(matches!(
            prepare_bytes(Path::new("hello.txt"), b"hello".to_vec()).unwrap(),
            FileContent::Bytes(_)
        ));
        assert!(MediaView::new(PathBuf::from("missing-image.png")).is_err());
    }

    #[test]
    fn cache_expiry_uses_download_time_and_ignores_unrelated_names() {
        let id = uuid::Uuid::new_v4();
        let created = 1_000_000;
        let name = format!("{id}.{created}.png");
        assert!(!expired_preview(&name, created + 1));
        assert!(!expired_preview(&name, created - 1));
        assert!(expired_preview(&name, created + 8 * 24 * 3600));
        assert!(!expired_preview("personal.0.png", created));
    }
}
