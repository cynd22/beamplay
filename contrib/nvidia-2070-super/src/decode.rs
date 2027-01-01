//! ffmpeg-CLI decode backend.
//!
//! The whole backend is the `ffmpeg` *binary* as a subprocess — no libav
//! linkage. ffmpeg decodes the file to raw RGBA frames on stdout; a reader
//! thread parses fixed-size frames and hands them over a bounded channel.
//!
//! Two nice properties fall out of the bounded channel:
//!   * **Backpressure = pause for free.** When the render side stops consuming,
//!     the channel fills, the reader blocks, and `ffmpeg` blocks on the
//!     pipe. Resume by consuming again. No pause plumbing into ffmpeg.
//!   * **No unbounded memory.** At most `CHANNEL_DEPTH` frames buffered.

use std::io::Read;
use std::process::{Child, Command, Stdio};
use std::sync::mpsc::{Receiver, SyncSender, sync_channel};
use std::thread;

/// Lookahead buffer. The host consumes on its master clock (see main.rs), so a
/// few frames of slack absorb decode/scheduler jitter and catch-up; still shallow
/// enough that pause backpressures ffmpeg within a fraction of a second.
const CHANNEL_DEPTH: usize = 8;

#[derive(Clone, Copy)]
pub struct VideoInfo {
    pub width: u32,
    pub height: u32,
    pub fps: f32,
    pub duration: f32,
}

/// A running decode. Dropping it kills ffmpeg and joins nothing (the reader
/// thread exits on the pipe closing).
pub struct Decoder {
    pub info: VideoInfo,
    /// Raw RGBA8 frames, `width * height * 4` bytes each, in presentation order.
    pub frames: Receiver<Vec<u8>>,
    child: Child,
}

impl Drop for Decoder {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

/// Probe stream dimensions + frame rate + duration with ffprobe.
fn probe(path: &str) -> Result<VideoInfo, String> {
    let out = Command::new("ffprobe")
        .args([
            "-v",
            "error",
            "-select_streams",
            "v:0",
            "-show_entries",
            "stream=width,height,r_frame_rate",
            "-show_entries",
            "format=duration",
            "-of",
            "default=noprint_wrappers=1:nokey=0",
            "-i",
            path,
        ])
        .output()
        .map_err(|e| format!("spawn ffprobe: {e}"))?;
    if !out.status.success() {
        // ffprobe diagnostics can contain the file name.
        return Err("ffprobe could not read the input".into());
    }

    let text = String::from_utf8_lossy(&out.stdout);
    let (mut width, mut height, mut fps, mut duration) = (0u32, 0u32, 0.0f32, 0.0f32);
    for line in text.lines() {
        let Some((key, val)) = line.split_once('=') else {
            continue;
        };
        let val = val.trim();
        match key {
            "width" => width = val.parse().unwrap_or(0),
            "height" => height = val.parse().unwrap_or(0),
            "r_frame_rate" => {
                // e.g. "24000/1001" or "25/1".
                if let Some((n, d)) = val.split_once('/') {
                    let n = n.parse::<f32>().unwrap_or(0.0);
                    let d = d.parse::<f32>().unwrap_or(0.0);
                    if d != 0.0 {
                        fps = n / d;
                    }
                }
            }
            "duration" => duration = val.parse().unwrap_or(0.0),
            _ => {}
        }
    }

    if width == 0 || height == 0 {
        return Err("ffprobe: no decodable video stream (0x0)".into());
    }
    // A full decode queue and the ring each hold several RGBA images.
    // Reject bogus dimensions before allocating even the first buffer.
    if width.max(height) > 8192 {
        return Err("video exceeds the default 8192 pixel texture limit".into());
    }
    if !fps.is_finite() || fps <= 0.0 {
        return Err("ffprobe: unknown video rate".into());
    }
    if !duration.is_finite() || duration < 0.0 {
        duration = 0.0;
    }
    Ok(VideoInfo {
        width,
        height,
        fps,
        duration,
    })
}

/// Open `path` for decode from the start.
pub fn open(path: &str) -> Result<Decoder, String> {
    open_at(path, 0.0)
}

/// Open `path`, seeking to `start_secs` first (used for scrub/seek). `-ss` before
/// `-i` is a fast keyframe-accurate input seek — right for interactive scrubbing.
pub fn open_at(path: &str, start_secs: f32) -> Result<Decoder, String> {
    let info = probe(path)?;
    let frame_bytes = info.width as usize * info.height as usize * 4;

    let mut cmd = Command::new("ffmpeg");
    cmd.args(["-nostdin", "-hide_banner", "-loglevel", "error"]);
    if start_secs > 0.0 {
        // Seek on the input side (fast). No -re: the host consumes on its master
        // clock (see main.rs); ffmpeg decodes ahead into the bounded channel.
        cmd.args(["-ss", &format!("{start_secs}")]);
    }
    // Match the probed stream and keep frame boundaries fixed.
    cmd.args([
        "-noautorotate",
        "-i",
        path,
        "-map",
        "0:v:0",
        "-s",
        &format!("{}x{}", info.width, info.height),
        "-f",
        "rawvideo",
        "-pix_fmt",
        "rgba",
        "-",
    ]);

    let mut child = cmd
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("spawn ffmpeg: {e}"))?;

    let mut stdout = child
        .stdout
        .take()
        .ok_or_else(|| "ffmpeg produced no stdout pipe".to_string())?;

    // Above 4K, shorten the queue to keep buffered bytes bounded.
    let depth = (CHANNEL_DEPTH * 4096 * 2160 * 4 / frame_bytes).clamp(1, CHANNEL_DEPTH);
    let (tx, rx): (SyncSender<Vec<u8>>, Receiver<Vec<u8>>) = sync_channel(depth);
    thread::Builder::new()
        .name("ffmpeg-reader".into())
        .spawn(move || {
            loop {
                let mut buf = vec![0u8; frame_bytes];
                match stdout.read_exact(&mut buf) {
                    Ok(()) => {
                        // send() blocks when the channel is full → the pause path.
                        // Err means the receiver is gone → shut the reader down.
                        if tx.send(buf).is_err() {
                            break;
                        }
                    }
                    // EOF (clean end) or a broken pipe (ffmpeg killed) → done.
                    Err(_) => break,
                }
            }
        })
        .map_err(|e| format!("spawn reader thread: {e}"))?;

    Ok(Decoder {
        info,
        frames: rx,
        child,
    })
}
