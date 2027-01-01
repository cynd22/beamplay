//! crt-beam-player — CRT electron-beam-simulator video player.
//!
//! ffmpeg feeds a three-sweep history. FIFO pacing is only a CPU estimate.
//! Start in SDR with the beam off. See README.md before pressing B.

mod beam;
mod decode;
mod pacing;

use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Instant;

use winit::application::ApplicationHandler;
use winit::event::{ElementState, KeyEvent, WindowEvent};
use winit::event_loop::{ActiveEventLoop, ControlFlow, EventLoop};
use winit::keyboard::{Key, NamedKey};
use winit::monitor::MonitorHandle;
use winit::window::{Fullscreen, Window, WindowId};

use beam::Beam;
use decode::Decoder;

/// scRGB reference white is 80 nits at value 1.0; HDR scale maps paper-white to it.
const SCRGB_REFERENCE_NITS: f32 = 80.0;

struct Args {
    file: String,
    hdr: bool,
    paper_white: f32,
    fullscreen: bool,
    no_spatial: bool,
    crt_hz: Option<f64>,
    gain: f32,
    win: Option<(u32, u32)>,
}

fn parse_args(mut it: impl Iterator<Item = String>) -> Result<Args, String> {
    let mut args = Args {
        file: String::new(),
        hdr: false,
        paper_white: 200.0,
        fullscreen: false,
        no_spatial: false,
        crt_hz: None,
        gain: 0.7,
        win: None,
    };
    while let Some(a) = it.next() {
        match a.as_str() {
            "--file" => args.file = it.next().ok_or("--file needs a path")?,
            "--hdr" => args.hdr = true,
            "--sdr" => args.hdr = false,
            "--fullscreen" => args.fullscreen = true,
            "--no-spatial" => args.no_spatial = true,
            "--crt-hz" => {
                args.crt_hz = Some(
                    it.next()
                        .and_then(|v| v.parse().ok())
                        .ok_or("--crt-hz needs a number")?,
                );
            }
            "--gain" => {
                args.gain = it
                    .next()
                    .and_then(|v| v.parse().ok())
                    .ok_or("--gain needs a number (0..1)")?;
            }
            "--paper-white" => {
                args.paper_white = it
                    .next()
                    .and_then(|v| v.parse().ok())
                    .ok_or("--paper-white needs a number")?;
            }
            "--win" => {
                let w = it.next().and_then(|v| v.parse().ok());
                let h = it.next().and_then(|v| v.parse().ok());
                match (w, h) {
                    (Some(w), Some(h)) if w > 0 && h > 0 => args.win = Some((w, h)),
                    _ => return Err("--win needs W H".into()),
                }
            }
            _ => return Err("unknown argument".into()),
        }
    }
    if args.file.is_empty() {
        return Err("no --file given".into());
    }
    if !(0.0..=1.0).contains(&args.gain) {
        return Err("--gain must be in 0..1".into());
    }
    if !(1.0..=10000.0).contains(&args.paper_white) {
        return Err("--paper-white must be in 1..10000 nits".into());
    }
    if args.crt_hz.is_some_and(|hz| !hz.is_finite() || hz < 49.5) {
        return Err("--crt-hz must be at least 49.5 sweeps/s".into());
    }
    Ok(args)
}

/// Beam-sim uniforms. Laid out to match `struct U` in beam.wgsl (64 bytes).
#[repr(C)]
#[derive(Clone, Copy, bytemuck::Pod, bytemuck::Zeroable)]
struct Uniforms {
    resolution: [f32; 2],
    frames_per_hz: f32,
    raster_pos: f32,
    gamma: f32,
    gain: f32,
    scan_dir: f32,
    out_mode: f32,
    hdr_scale: f32,
    spatial_mode: f32,
    scanline_strength: f32,
    mask_strength: f32,
    scanlines: f32,
    beam_on: f32,
    _pad: [f32; 2],
}

/// Spatial-stage variants, cycled by `S`. Index 0 = off.
const SPATIAL_MODES: [&str; 4] = [
    "off",
    "aperture-grille (mine)",
    "megatron-ish HDR",
    "shadow-mask",
];

/// Transport-bar uniforms. Matches `struct O` in overlay.wgsl (32 bytes, no pad).
#[repr(C)]
#[derive(Clone, Copy, bytemuck::Pod, bytemuck::Zeroable)]
struct OverlayU {
    resolution: [f32; 2],
    progress: f32,
    alpha: f32,
    paused: f32,
    out_mode: f32,
    hdr_scale: f32,
    bar_h: f32,
}

/// Transport-bar height in px for a given surface height — shared by the shader
/// and the click hit-test so they agree on geometry.
fn bar_height(surface_h: u32) -> f32 {
    (surface_h as f32 * 0.055).clamp(48.0, 90.0)
}

/// Output encoding the fragment shader applies, chosen from the surface format.
fn out_mode_for(format: wgpu::TextureFormat) -> f32 {
    if format == wgpu::TextureFormat::Rgba16Float {
        1.0 // linear scRGB HDR
    } else if format.is_srgb() {
        2.0 // clamp linear; the surface's sRGB view does the encode
    } else {
        0.0 // manual sRGB encode in-shader
    }
}

fn surface_format(
    formats: &[wgpu::TextureFormat],
    hdr: bool,
) -> Result<wgpu::TextureFormat, &'static str> {
    use wgpu::TextureFormat::*;
    if hdr && formats.contains(&Rgba16Float) {
        return Ok(Rgba16Float);
    }
    if hdr {
        log::warn!("no Rgba16Float surface, falling back to SDR");
    }
    formats
        .iter()
        .copied()
        .find(|f| matches!(f, Bgra8UnormSrgb | Bgra8Unorm | Rgba8UnormSrgb | Rgba8Unorm))
        .ok_or("no supported SDR surface format")
}

/// Pick the highest-resolution monitor — on this rig that's the 4K QD-OLED, not
/// the portrait 1440p secondary. Beats the RetroArch "lands on the wrong screen"
/// failure by choosing explicitly instead of leaving it to the compositor.
fn largest_monitor(monitors: impl Iterator<Item = MonitorHandle>) -> Option<MonitorHandle> {
    monitors.max_by_key(|m| {
        let s = m.size();
        s.width as u64 * s.height as u64
    })
}

/// Three source frames on the GPU + the head of the ring (newest cycle).
struct VideoRing {
    textures: [wgpu::Texture; 3],
    views: [wgpu::TextureView; 3],
    head: usize,
    history: usize,
    width: u32,
    height: u32,
}

impl VideoRing {
    fn new(device: &wgpu::Device, queue: &wgpu::Queue, width: u32, height: u32) -> VideoRing {
        let make = || {
            device.create_texture(&wgpu::TextureDescriptor {
                label: Some("video ring frame"),
                size: wgpu::Extent3d {
                    width,
                    height,
                    depth_or_array_layers: 1,
                },
                mip_level_count: 1,
                sample_count: 1,
                dimension: wgpu::TextureDimension::D2,
                // Non-sRGB: the shader linearizes manually (srgb2linear), so the
                // sampler must return the raw stored sRGB-encoded values.
                format: wgpu::TextureFormat::Rgba8Unorm,
                usage: wgpu::TextureUsages::TEXTURE_BINDING | wgpu::TextureUsages::COPY_DST,
                view_formats: &[],
            })
        };
        // Zero-fill so the first frames read black rather than undefined memory.
        let zero = vec![0u8; width as usize * height as usize * 4];
        let textures: [wgpu::Texture; 3] = std::array::from_fn(|_| {
            let t = make();
            write_texture(queue, &t, width, height, &zero);
            t
        });
        let views = std::array::from_fn(|i| textures[i].create_view(&Default::default()));
        VideoRing {
            textures,
            views,
            head: 0,
            history: 0,
            width,
            height,
        }
    }

    /// Push a fresh source frame: advance the head, upload into it.
    fn push(&mut self, queue: &wgpu::Queue, rgba: &[u8]) {
        self.history = (self.history + 1).min(2);
        self.head = (self.head + 1) % 3;
        write_texture(
            queue,
            &self.textures[self.head],
            self.width,
            self.height,
            rgba,
        );
    }

    fn curr(&self) -> &wgpu::TextureView {
        &self.views[self.head]
    }
    fn prev1(&self) -> &wgpu::TextureView {
        &self.views[(self.head + 3 - self.history.min(1)) % 3]
    }
    fn prev2(&self) -> &wgpu::TextureView {
        &self.views[(self.head + 3 - self.history) % 3]
    }
}

fn write_texture(queue: &wgpu::Queue, tex: &wgpu::Texture, width: u32, height: u32, rgba: &[u8]) {
    queue.write_texture(
        wgpu::TexelCopyTextureInfo {
            texture: tex,
            mip_level: 0,
            origin: wgpu::Origin3d::ZERO,
            aspect: wgpu::TextureAspect::All,
        },
        rgba,
        wgpu::TexelCopyBufferLayout {
            offset: 0,
            bytes_per_row: Some(width * 4),
            rows_per_image: Some(height),
        },
        wgpu::Extent3d {
            width,
            height,
            depth_or_array_layers: 1,
        },
    );
}

fn source_target(seconds: f64, fps: f32) -> u64 {
    ((seconds * f64::from(fps)).floor() as u64).saturating_add(1)
}

struct State {
    window: Arc<Window>,
    surface: wgpu::Surface<'static>,
    device: wgpu::Device,
    gpu_failed: Arc<AtomicBool>,
    queue: wgpu::Queue,
    config: wgpu::SurfaceConfiguration,

    pipeline: wgpu::RenderPipeline,
    bgl: wgpu::BindGroupLayout,
    sampler: wgpu::Sampler,
    uniform_buf: wgpu::Buffer,
    bind_group: wgpu::BindGroup,

    overlay_pipeline: wgpu::RenderPipeline,
    overlay_buf: wgpu::Buffer,
    overlay_bg: wgpu::BindGroup,

    /// Source path + duration, for scrub/seek (reopen the decoder at an offset).
    file: String,
    duration: f32,
    /// Cursor position (px) and last-activity time, for the auto-hiding bar.
    cursor: (f32, f32),
    last_activity: Instant,

    ring: VideoRing,
    decoder: Decoder,
    src_fps: f32,

    out_mode: f32,
    hdr_scale: f32,
    /// GAIN_VS_BLUR — beam brightness vs motion clarity / flicker depth.
    gain: f32,
    /// Spatial CRT stage index into SPATIAL_MODES (0 = off). Cycled by `S`.
    spatial_mode: u32,
    /// Scanline count for the spatial stage — the source's line height.
    scanlines: f32,

    paused: bool,
    last_frame: Instant,
    play_time: f64,
    requested_hz: Option<f64>,
    beam: Beam,
    started: Instant,
    occluded: bool,
    drawable: bool,
    fullscreen: bool,
    /// Source frames pulled from the decoder so far. Per-source cadence: consume
    /// frame k when the media clock crosses k / src_fps — locks source rate to
    /// the beam's master clock instead of ffmpeg's independent wall pacing.
    frames_consumed: u64,
    /// Newest decoded frame, held until the next CRT-Hz boundary consumes it.
    latest: Option<Vec<u8>>,
    pending_upload: bool,

    title_since: Instant,
    pacing_log_since: Instant,
}

impl State {
    fn build_bind_group(
        device: &wgpu::Device,
        bgl: &wgpu::BindGroupLayout,
        uniform_buf: &wgpu::Buffer,
        sampler: &wgpu::Sampler,
        ring: &VideoRing,
    ) -> wgpu::BindGroup {
        device.create_bind_group(&wgpu::BindGroupDescriptor {
            label: Some("beam bind group"),
            layout: bgl,
            entries: &[
                wgpu::BindGroupEntry {
                    binding: 0,
                    resource: uniform_buf.as_entire_binding(),
                },
                wgpu::BindGroupEntry {
                    binding: 1,
                    resource: wgpu::BindingResource::Sampler(sampler),
                },
                wgpu::BindGroupEntry {
                    binding: 2,
                    resource: wgpu::BindingResource::TextureView(ring.curr()),
                },
                wgpu::BindGroupEntry {
                    binding: 3,
                    resource: wgpu::BindingResource::TextureView(ring.prev1()),
                },
                wgpu::BindGroupEntry {
                    binding: 4,
                    resource: wgpu::BindingResource::TextureView(ring.prev2()),
                },
            ],
        })
    }

    fn new(event_loop: &ActiveEventLoop, args: &Args) -> Result<State, String> {
        let decoder = decode::open(&args.file)?;
        let info = decoder.info;
        log::info!(
            "video {}x{} @ {:.3} fps, {:.1}s",
            info.width,
            info.height,
            info.fps,
            info.duration
        );

        let attrs = Window::default_attributes().with_title("crt-beam-player");
        let attrs = match args.win {
            Some((w, h)) => attrs.with_inner_size(winit::dpi::PhysicalSize::new(w, h)),
            None => attrs.with_inner_size(winit::dpi::LogicalSize::new(1280, 720)),
        };
        let attrs = if args.fullscreen {
            match largest_monitor(event_loop.available_monitors()) {
                Some(m) => {
                    log::info!(
                        "fullscreen on {:?} ({}x{})",
                        m.name(),
                        m.size().width,
                        m.size().height
                    );
                    attrs.with_fullscreen(Some(Fullscreen::Borderless(Some(m))))
                }
                None => attrs,
            }
        } else {
            attrs
        };
        let window = Arc::new(
            event_loop
                .create_window(attrs)
                .map_err(|e| format!("create window: {e}"))?,
        );

        let instance = wgpu::Instance::new(wgpu::InstanceDescriptor::new_without_display_handle());
        let surface = instance
            .create_surface(window.clone())
            .map_err(|e| format!("create surface: {e}"))?;

        let adapter = pollster::block_on(instance.request_adapter(&wgpu::RequestAdapterOptions {
            power_preference: wgpu::PowerPreference::HighPerformance,
            compatible_surface: Some(&surface),
            force_fallback_adapter: false,
        }))
        .map_err(|e| format!("no suitable GPU adapter: {e}"))?;
        let gpu = adapter.get_info();
        log::info!(
            "adapter {} ({:?}), driver {} {}",
            gpu.name,
            gpu.backend,
            gpu.driver,
            gpu.driver_info
        );

        let (device, queue) = pollster::block_on(adapter.request_device(&wgpu::DeviceDescriptor {
            label: Some("crt-beam-player device"),
            ..Default::default()
        }))
        .map_err(|e| format!("request device: {e}"))?;

        // wgpu otherwise panics on uncaptured validation errors. Stop
        // drawing and let the event loop close the window on failure.
        let gpu_failed = Arc::new(AtomicBool::new(false));
        let failed = gpu_failed.clone();
        device.on_uncaptured_error(Arc::new(move |error| {
            failed.store(true, Ordering::Relaxed);
            log::error!("GPU error: {error}");
        }));
        let failed = gpu_failed.clone();
        device.set_device_lost_callback(move |reason, message| {
            if reason != wgpu::DeviceLostReason::Destroyed {
                failed.store(true, Ordering::Relaxed);
                log::error!("GPU lost: {message}");
            }
        });

        let size = window.inner_size();
        let caps = surface.get_capabilities(&adapter);
        let limit = device.limits().max_texture_dimension_2d;
        if info.width.max(info.height).max(size.width).max(size.height) > limit {
            return Err(format!(
                "window or video exceeds device texture limit {limit}"
            ));
        }
        if !caps.present_modes.contains(&wgpu::PresentMode::Fifo) {
            return Err("FIFO presentation unavailable".into());
        }
        let format = surface_format(&caps.formats, args.hdr)?;
        let out_mode = out_mode_for(format);
        let hdr_scale = args.paper_white / SCRGB_REFERENCE_NITS;
        log::info!(
            "surface format {format:?} (out_mode {out_mode}), paper-white {} nits",
            args.paper_white
        );

        let config = wgpu::SurfaceConfiguration {
            usage: wgpu::TextureUsages::RENDER_ATTACHMENT,
            format,
            width: size.width.max(1),
            height: size.height.max(1),
            present_mode: wgpu::PresentMode::Fifo,
            desired_maximum_frame_latency: 2,
            alpha_mode: *caps.alpha_modes.first().ok_or("no surface alpha mode")?,
            view_formats: vec![],
        };
        let drawable = size.width > 0 && size.height > 0;
        if drawable {
            surface.configure(&device, &config);
        }

        let module = device.create_shader_module(wgpu::ShaderModuleDescriptor {
            label: Some("beam-sim"),
            source: wgpu::ShaderSource::Wgsl(include_str!("../shaders/beam.wgsl").into()),
        });

        let bgl = device.create_bind_group_layout(&wgpu::BindGroupLayoutDescriptor {
            label: Some("beam bgl"),
            entries: &[
                wgpu::BindGroupLayoutEntry {
                    binding: 0,
                    visibility: wgpu::ShaderStages::FRAGMENT,
                    ty: wgpu::BindingType::Buffer {
                        ty: wgpu::BufferBindingType::Uniform,
                        has_dynamic_offset: false,
                        min_binding_size: None,
                    },
                    count: None,
                },
                wgpu::BindGroupLayoutEntry {
                    binding: 1,
                    visibility: wgpu::ShaderStages::FRAGMENT,
                    ty: wgpu::BindingType::Sampler(wgpu::SamplerBindingType::Filtering),
                    count: None,
                },
                wgpu::BindGroupLayoutEntry {
                    binding: 2,
                    visibility: wgpu::ShaderStages::FRAGMENT,
                    ty: wgpu::BindingType::Texture {
                        sample_type: wgpu::TextureSampleType::Float { filterable: true },
                        view_dimension: wgpu::TextureViewDimension::D2,
                        multisampled: false,
                    },
                    count: None,
                },
                wgpu::BindGroupLayoutEntry {
                    binding: 3,
                    visibility: wgpu::ShaderStages::FRAGMENT,
                    ty: wgpu::BindingType::Texture {
                        sample_type: wgpu::TextureSampleType::Float { filterable: true },
                        view_dimension: wgpu::TextureViewDimension::D2,
                        multisampled: false,
                    },
                    count: None,
                },
                wgpu::BindGroupLayoutEntry {
                    binding: 4,
                    visibility: wgpu::ShaderStages::FRAGMENT,
                    ty: wgpu::BindingType::Texture {
                        sample_type: wgpu::TextureSampleType::Float { filterable: true },
                        view_dimension: wgpu::TextureViewDimension::D2,
                        multisampled: false,
                    },
                    count: None,
                },
            ],
        });

        let sampler = device.create_sampler(&wgpu::SamplerDescriptor {
            label: Some("video sampler"),
            address_mode_u: wgpu::AddressMode::ClampToEdge,
            address_mode_v: wgpu::AddressMode::ClampToEdge,
            address_mode_w: wgpu::AddressMode::ClampToEdge,
            mag_filter: wgpu::FilterMode::Linear,
            min_filter: wgpu::FilterMode::Linear,
            mipmap_filter: wgpu::MipmapFilterMode::Nearest,
            ..Default::default()
        });

        let uniform_buf = device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("beam uniforms"),
            size: std::mem::size_of::<Uniforms>() as u64,
            usage: wgpu::BufferUsages::UNIFORM | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });

        let ring = VideoRing::new(&device, &queue, info.width, info.height);
        let bind_group = State::build_bind_group(&device, &bgl, &uniform_buf, &sampler, &ring);

        let layout = device.create_pipeline_layout(&wgpu::PipelineLayoutDescriptor {
            label: Some("beam layout"),
            bind_group_layouts: &[Some(&bgl)],
            ..Default::default()
        });

        let pipeline = device.create_render_pipeline(&wgpu::RenderPipelineDescriptor {
            label: Some("beam pipeline"),
            layout: Some(&layout),
            vertex: wgpu::VertexState {
                module: &module,
                entry_point: Some("vs_main"),
                compilation_options: Default::default(),
                buffers: &[],
            },
            primitive: wgpu::PrimitiveState {
                topology: wgpu::PrimitiveTopology::TriangleList,
                cull_mode: None,
                ..Default::default()
            },
            depth_stencil: None,
            multisample: Default::default(),
            fragment: Some(wgpu::FragmentState {
                module: &module,
                entry_point: Some("fs_main"),
                compilation_options: Default::default(),
                targets: &[Some(wgpu::ColorTargetState {
                    format,
                    blend: Some(wgpu::BlendState::REPLACE),
                    write_mask: wgpu::ColorWrites::ALL,
                })],
            }),
            multiview_mask: None,
            cache: None,
        });

        // --- Transport-bar overlay pipeline: one uniform, alpha-blended onto the
        // surface in a second pass (loads the beam output, doesn't clear it).
        let overlay_module = device.create_shader_module(wgpu::ShaderModuleDescriptor {
            label: Some("overlay"),
            source: wgpu::ShaderSource::Wgsl(include_str!("../shaders/overlay.wgsl").into()),
        });
        let overlay_bgl = device.create_bind_group_layout(&wgpu::BindGroupLayoutDescriptor {
            label: Some("overlay bgl"),
            entries: &[wgpu::BindGroupLayoutEntry {
                binding: 0,
                visibility: wgpu::ShaderStages::FRAGMENT,
                ty: wgpu::BindingType::Buffer {
                    ty: wgpu::BufferBindingType::Uniform,
                    has_dynamic_offset: false,
                    min_binding_size: None,
                },
                count: None,
            }],
        });
        let overlay_buf = device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("overlay uniforms"),
            size: std::mem::size_of::<OverlayU>() as u64,
            usage: wgpu::BufferUsages::UNIFORM | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });
        let overlay_bg = device.create_bind_group(&wgpu::BindGroupDescriptor {
            label: Some("overlay bg"),
            layout: &overlay_bgl,
            entries: &[wgpu::BindGroupEntry {
                binding: 0,
                resource: overlay_buf.as_entire_binding(),
            }],
        });
        let overlay_layout = device.create_pipeline_layout(&wgpu::PipelineLayoutDescriptor {
            label: Some("overlay layout"),
            bind_group_layouts: &[Some(&overlay_bgl)],
            ..Default::default()
        });
        let overlay_pipeline = device.create_render_pipeline(&wgpu::RenderPipelineDescriptor {
            label: Some("overlay pipeline"),
            layout: Some(&overlay_layout),
            vertex: wgpu::VertexState {
                module: &overlay_module,
                entry_point: Some("vs_main"),
                compilation_options: Default::default(),
                buffers: &[],
            },
            primitive: wgpu::PrimitiveState {
                topology: wgpu::PrimitiveTopology::TriangleList,
                cull_mode: None,
                ..Default::default()
            },
            depth_stencil: None,
            multisample: Default::default(),
            fragment: Some(wgpu::FragmentState {
                module: &overlay_module,
                entry_point: Some("fs_main"),
                compilation_options: Default::default(),
                targets: &[Some(wgpu::ColorTargetState {
                    format,
                    blend: Some(wgpu::BlendState::ALPHA_BLENDING),
                    write_mask: wgpu::ColorWrites::ALL,
                })],
            }),
            multiview_mask: None,
            cache: None,
        });

        log::info!("beam off, waiting for steady FIFO timing");
        let now = Instant::now();
        Ok(State {
            window,
            surface,
            device,
            gpu_failed,
            queue,
            config,
            pipeline,
            bgl,
            sampler,
            uniform_buf,
            bind_group,
            overlay_pipeline,
            overlay_buf,
            overlay_bg,
            file: args.file.clone(),
            duration: info.duration,
            cursor: (0.0, 0.0),
            last_activity: now,
            ring,
            decoder,
            src_fps: info.fps,
            out_mode,
            hdr_scale,
            gain: args.gain,
            spatial_mode: if args.no_spatial { 0 } else { 1 },
            scanlines: info.height as f32,
            paused: false,
            last_frame: now,
            play_time: 0.0,
            requested_hz: args.crt_hz,
            beam: Beam::default(),
            started: now,
            occluded: false,
            drawable,
            fullscreen: false,
            frames_consumed: 0,
            latest: None,
            pending_upload: false,
            title_since: now,
            pacing_log_since: now,
        })
    }

    fn resize(&mut self, width: u32, height: u32) {
        self.beam.reset("resize");
        self.drawable = width > 0
            && height > 0
            && width.max(height) <= self.device.limits().max_texture_dimension_2d;
        if !self.drawable {
            return;
        }
        self.config.width = width;
        self.config.height = height;
        self.surface.configure(&self.device, &self.config);
    }

    /// Toggle borderless fullscreen on the largest monitor.
    fn toggle_fullscreen(&mut self) {
        self.beam.reset("fullscreen change");
        if self.window.fullscreen().is_some() {
            self.window.set_fullscreen(None);
        } else {
            let m = largest_monitor(self.window.available_monitors());
            self.window.set_fullscreen(Some(Fullscreen::Borderless(m)));
        }
    }

    /// Reopen the decoder at `secs` and reset the media clock to match.
    fn seek(&mut self, secs: f32) {
        self.beam.reset("seek");
        let secs = secs.clamp(0.0, self.duration.max(0.0));
        match decode::open_at(&self.file, secs) {
            Ok(d)
                if (d.info.width, d.info.height, d.info.fps)
                    != (self.ring.width, self.ring.height, self.src_fps) =>
            {
                log::warn!("seek refused, video changed");
            }
            Ok(d) => {
                self.decoder = d;
                self.play_time = secs as f64;
                self.frames_consumed = (secs * self.src_fps) as u64;
                self.last_frame = Instant::now();
                self.latest = None;
                self.pending_upload = false;
                log::info!("seek to {secs:.1}s");
            }
            Err(e) => log::warn!("seek failed: {e}"),
        }
    }

    /// Left-click: if it landed on the transport track, seek there.
    fn on_click(&mut self) {
        let (cx, cy) = self.cursor;
        let (w, h) = (self.config.width as f32, self.config.height as f32);
        let bar_top = h - bar_height(self.config.height);
        let (left, right) = (64.0, w - 24.0);
        if right <= left || cy < bar_top || cx < left || cx > right {
            return;
        }
        let t = ((cx - left) / (right - left)).clamp(0.0, 1.0);
        self.seek(t * self.duration);
        self.last_activity = Instant::now();
    }

    fn display_mode(&self) -> Option<u32> {
        self.window
            .current_monitor()
            .and_then(|m| m.refresh_rate_millihertz())
    }

    fn toggle_beam(&mut self) {
        let eligible = self.fullscreen
            && self.window.fullscreen().is_some()
            && self.drawable
            && !self.occluded
            && self.window.is_minimized() != Some(true)
            && self.window.has_focus()
            && !self.paused
            && self.latest.is_some();
        if let Err(reason) = self
            .beam
            .toggle(eligible, self.requested_hz, self.display_mode())
        {
            log::warn!("beam off: {reason}");
        }
        if self.beam.active() {
            // Start with three references to the current picture. Older
            // slots may be from before a pause or a seek.
            self.ring.history = 0;
            self.rebind();
        }
    }

    fn rebind(&mut self) {
        self.bind_group = State::build_bind_group(
            &self.device,
            &self.bgl,
            &self.uniform_buf,
            &self.sampler,
            &self.ring,
        );
    }

    fn frame(&mut self, event_loop: &ActiveEventLoop) {
        if self.gpu_failed.load(Ordering::Relaxed) {
            self.beam.reset("GPU failed");
            event_loop.exit();
            return;
        }
        if !self.drawable || self.occluded || self.window.is_minimized() == Some(true) {
            self.beam.reset("window hidden");
            return;
        }
        // Acquire first. A timeout cannot count as a refresh and a long
        // wait must disarm the beam before drawing the next picture.
        use wgpu::CurrentSurfaceTexture as Surface;
        let frame = match self.surface.get_current_texture() {
            Surface::Success(t) => t,
            Surface::Suboptimal(t) => {
                self.beam.reset("surface changed");
                t
            }
            Surface::Timeout | Surface::Occluded => {
                self.beam.reset("surface unavailable");
                return;
            }
            Surface::Outdated => {
                self.beam.reset("surface outdated");
                self.surface.configure(&self.device, &self.config);
                return;
            }
            Surface::Lost | Surface::Validation => {
                self.beam.reset("surface failed");
                log::error!("surface lost or invalid, stopping playback");
                event_loop.exit();
                return;
            }
        };
        let now = Instant::now();
        let dt = (now - self.last_frame).as_secs_f64();
        self.last_frame = now;
        let fullscreen = self.window.fullscreen().is_some();
        if fullscreen != self.fullscreen {
            self.beam.reset("fullscreen change");
            self.fullscreen = fullscreen;
        }
        let (media_dt, crossed) = if self.paused
            || !self.window.has_focus()
            || self.latest.is_none()
        {
            self.beam.reset("playback inactive");
            (dt, 0)
        } else {
            let previous = self.beam.pacing.refresh();
            let step = self.beam.record(now - self.started, dt);
            if previous.is_none() {
                if let Some(hz) = self.beam.pacing.refresh() {
                    match self.beam.plan(self.requested_hz, self.display_mode()) {
                        Ok(plan) => log::info!(
                            "FIFO estimate {hz:.3} Hz, plan {:.3} sweeps/s, {:.5} refreshes/sweep",
                            hz / plan.steps,
                            plan.steps
                        ),
                        Err(e) => log::warn!("FIFO estimate {hz:.3} Hz, beam off: {e}"),
                    }
                }
            }
            step
        };

        if !self.paused {
            self.play_time += media_dt;
            let target = source_target(self.play_time, self.src_fps);
            while self.frames_consumed < target {
                match self.decoder.frames.try_recv() {
                    Ok(buf) => {
                        self.latest = Some(buf);
                        self.frames_consumed += 1;
                        self.pending_upload = true;
                    }
                    Err(e) => {
                        self.beam.reset("decoder unavailable");
                        if e == std::sync::mpsc::TryRecvError::Disconnected {
                            log::info!("video ended or decoder stopped");
                            self.paused = true;
                        }
                        break;
                    }
                }
            }
        }

        // Plain playback follows decoded pictures immediately. With the
        // beam on, history advances at sweep boundaries, including repeats.
        if (self.beam.active() && crossed > 0) || (!self.beam.active() && self.pending_upload) {
            if let Some(buf) = self.latest.as_ref() {
                self.ring.push(&self.queue, buf);
                self.pending_upload = false;
                if crossed > 1 {
                    self.ring.history = 0;
                }
                self.rebind();
            }
        }
        let (frames_per_hz, raster_pos) = self.beam.uniforms();

        let u = Uniforms {
            resolution: [self.config.width as f32, self.config.height as f32],
            frames_per_hz,
            raster_pos,
            gamma: 2.4,
            gain: self.gain,
            scan_dir: 1.0,
            out_mode: self.out_mode,
            hdr_scale: self.hdr_scale,
            spatial_mode: self.spatial_mode as f32,
            scanline_strength: 0.30,
            mask_strength: 0.30,
            scanlines: self.scanlines,
            beam_on: if self.beam.active() { 1.0 } else { 0.0 },
            _pad: [0.0; 2],
        };
        self.queue
            .write_buffer(&self.uniform_buf, 0, bytemuck::bytes_of(&u));

        // Transport bar: always visible when paused; else fade out ~2.5 s after
        // the last cursor activity.
        let bar_alpha = if self.paused {
            1.0
        } else {
            let idle = self.last_activity.elapsed().as_secs_f32();
            if idle < 2.2 {
                1.0
            } else if idle < 2.9 {
                1.0 - (idle - 2.2) / 0.7
            } else {
                0.0
            }
        };
        let progress = if self.duration > 0.0 {
            (self.play_time as f32 / self.duration).clamp(0.0, 1.0)
        } else {
            0.0
        };
        let ov = OverlayU {
            resolution: [self.config.width as f32, self.config.height as f32],
            progress,
            alpha: bar_alpha,
            paused: if self.paused { 1.0 } else { 0.0 },
            out_mode: self.out_mode,
            hdr_scale: self.hdr_scale,
            bar_h: bar_height(self.config.height),
        };
        self.queue
            .write_buffer(&self.overlay_buf, 0, bytemuck::bytes_of(&ov));

        let view = frame.texture.create_view(&Default::default());

        let mut encoder = self.device.create_command_encoder(&Default::default());
        {
            let mut pass = encoder.begin_render_pass(&wgpu::RenderPassDescriptor {
                label: Some("beam pass"),
                color_attachments: &[Some(wgpu::RenderPassColorAttachment {
                    view: &view,
                    resolve_target: None,
                    depth_slice: None,
                    ops: wgpu::Operations {
                        load: wgpu::LoadOp::Clear(wgpu::Color::BLACK),
                        store: wgpu::StoreOp::Store,
                    },
                })],
                depth_stencil_attachment: None,
                ..Default::default()
            });
            pass.set_pipeline(&self.pipeline);
            pass.set_bind_group(0, &self.bind_group, &[]);
            pass.draw(0..3, 0..1);
        }

        // Overlay pass — load the beam output and alpha-blend the bar on top.
        if bar_alpha > 0.0 {
            let mut op = encoder.begin_render_pass(&wgpu::RenderPassDescriptor {
                label: Some("overlay pass"),
                color_attachments: &[Some(wgpu::RenderPassColorAttachment {
                    view: &view,
                    resolve_target: None,
                    depth_slice: None,
                    ops: wgpu::Operations {
                        load: wgpu::LoadOp::Load,
                        store: wgpu::StoreOp::Store,
                    },
                })],
                depth_stencil_attachment: None,
                ..Default::default()
            });
            op.set_pipeline(&self.overlay_pipeline);
            op.set_bind_group(0, &self.overlay_bg, &[]);
            op.draw(0..3, 0..1);
        }

        self.queue.submit(Some(encoder.finish()));
        if self.gpu_failed.load(Ordering::Relaxed) {
            self.beam.reset("GPU failed");
            event_loop.exit();
            return;
        }
        frame.present();

        if self.title_since.elapsed().as_secs_f64() >= 0.5 {
            if self.beam.active() {
                if let Err(reason) = self.beam.plan(self.requested_hz, self.display_mode()) {
                    self.beam.reset(reason);
                }
            }
            let base = self.beam.pacing.summary(if self.paused {
                "PAUSED"
            } else if self.beam.active() {
                "BEAM"
            } else {
                "PLAIN"
            });
            self.window.set_title(&base);
            self.title_since = Instant::now();
            // Also log periodically — the title bar is invisible in fullscreen, so
            // the logfile is the only place to read Hz/jitter during a real run.
            if self.pacing_log_since.elapsed().as_secs_f64() >= 2.0 {
                log::info!("{base}");
                self.pacing_log_since = Instant::now();
            }
        }
    }
}

struct App {
    args: Args,
    state: Option<State>,
}

impl ApplicationHandler for App {
    fn resumed(&mut self, event_loop: &ActiveEventLoop) {
        if self.state.is_none() {
            match State::new(event_loop, &self.args) {
                Ok(s) => self.state = Some(s),
                Err(e) => {
                    log::error!("init failed: {e}");
                    event_loop.exit();
                }
            }
        }
    }

    fn suspended(&mut self, _: &ActiveEventLoop) {
        if let Some(state) = &mut self.state {
            state.beam.reset("suspended");
        }
    }

    fn window_event(&mut self, event_loop: &ActiveEventLoop, _id: WindowId, event: WindowEvent) {
        let Some(state) = self.state.as_mut() else {
            return;
        };
        match event {
            WindowEvent::CloseRequested => event_loop.exit(),
            WindowEvent::Moved(_) => state.beam.reset("window moved"),
            WindowEvent::Focused(false) => state.beam.reset("lost focus"),
            WindowEvent::Occluded(hidden) => {
                state.occluded = hidden;
                state.beam.reset("visibility change");
            }
            WindowEvent::KeyboardInput {
                is_synthetic: false,
                event:
                    KeyEvent {
                        logical_key,
                        repeat: false,
                        state: ElementState::Pressed,
                        ..
                    },
                ..
            } => match logical_key {
                Key::Named(NamedKey::Escape) => event_loop.exit(),
                Key::Named(NamedKey::Space) => {
                    state.beam.reset("pause change");
                    state.paused = !state.paused;
                    log::info!("{}", if state.paused { "paused" } else { "playing" });
                }
                Key::Character(ref c) if c.eq_ignore_ascii_case("b") => state.toggle_beam(),
                Key::Character(ref c) if c.as_str() == "f" => state.toggle_fullscreen(),
                Key::Character(ref c) if c.as_str() == "s" => {
                    state.spatial_mode = (state.spatial_mode + 1) % SPATIAL_MODES.len() as u32;
                    log::info!(
                        "spatial CRT stage: {}",
                        SPATIAL_MODES[state.spatial_mode as usize]
                    );
                }
                _ => {}
            },
            WindowEvent::CursorMoved { position, .. } => {
                state.cursor = (position.x as f32, position.y as f32);
                state.last_activity = Instant::now();
            }
            WindowEvent::MouseInput {
                state: ElementState::Pressed,
                button: winit::event::MouseButton::Left,
                ..
            } => state.on_click(),
            WindowEvent::Resized(size) => state.resize(size.width, size.height),
            WindowEvent::RedrawRequested => state.frame(event_loop),
            _ => {}
        }
    }

    fn about_to_wait(&mut self, event_loop: &ActiveEventLoop) {
        if let Some(state) = &self.state {
            if state.occluded || !state.drawable {
                event_loop.set_control_flow(ControlFlow::Wait);
            } else {
                event_loop.set_control_flow(ControlFlow::Poll);
                state.window.request_redraw();
            }
        }
    }
}

/// Writer that fans log output to both stderr and a file.
struct Tee {
    file: std::fs::File,
}
impl std::io::Write for Tee {
    fn write(&mut self, buf: &[u8]) -> std::io::Result<usize> {
        let _ = std::io::Write::write_all(&mut std::io::stderr(), buf);
        self.file.write(buf)
    }
    fn flush(&mut self) -> std::io::Result<()> {
        let _ = std::io::Write::flush(&mut std::io::stderr());
        self.file.flush()
    }
}

/// Log to stderr and to `~/.cache/crt-beam-player/crt-beam-player.log` (truncated
/// per run). Falls back to stderr-only if the file can't be opened.
fn init_logging() {
    let mut builder =
        env_logger::Builder::from_env(env_logger::Env::default().default_filter_or("info"));
    let dir = std::env::var("HOME")
        .map(|h| format!("{h}/.cache/crt-beam-player"))
        .unwrap_or_else(|_| ".".to_string());
    let _ = std::fs::create_dir_all(&dir);
    let path = format!("{dir}/crt-beam-player.log");
    match std::fs::File::create(&path) {
        Ok(file) => {
            builder.target(env_logger::Target::Pipe(Box::new(Tee { file })));
            builder.init();
            log::info!("logging to crt-beam-player.log");
        }
        Err(e) => {
            builder.init();
            log::warn!("could not open log file: {e} (stderr only)");
        }
    }
}

fn main() -> Result<(), winit::error::EventLoopError> {
    init_logging();

    let argv = std::env::args_os()
        .skip(1)
        .map(|arg| arg.into_string())
        .collect::<Result<Vec<_>, _>>()
        .map_err(|_| "arguments must be UTF-8".to_string());
    let args = match argv.and_then(|v| parse_args(v.into_iter())) {
        Ok(a) => a,
        Err(e) => {
            eprintln!("crt-beam-player: {e}");
            eprintln!(
                "usage: crt-beam-player --file PATH [--hdr] [--fullscreen] [--crt-hz HZ] [--gain N] [--paper-white NITS] [--win W H]"
            );
            std::process::exit(2);
        }
    };

    let event_loop = EventLoop::new()?;
    event_loop.set_control_flow(ControlFlow::Poll);
    event_loop.run_app(&mut App { args, state: None })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn default_sdr_and_invalid_controls() {
        let args = |extra: &str| {
            parse_args(
                ["--file", "test"]
                    .into_iter()
                    .chain(extra.split_whitespace())
                    .map(str::to_owned),
            )
        };
        assert!(!args("").unwrap().hdr);
        assert!(args("--hdr").unwrap().hdr);
        for invalid in [
            "--gain NaN",
            "--gain 1.1",
            "--paper-white inf",
            "--crt-hz 49.49",
            "--win 0 15",
        ] {
            assert!(args(invalid).is_err());
        }
        assert!(!args("private-name").err().unwrap().contains("private-name"));
    }

    #[test]
    fn sdr_never_selects_float_even_if_listed_first() {
        use wgpu::TextureFormat::*;
        let formats = [Rgba16Float, Bgra8UnormSrgb];
        assert_eq!(surface_format(&formats, false), Ok(Bgra8UnormSrgb));
        assert_eq!(surface_format(&formats, true), Ok(Rgba16Float));
        assert_eq!(surface_format(&[Bgra8Unorm], true), Ok(Bgra8Unorm));
        assert!(surface_format(&[], false).is_err());
        assert!(surface_format(&[Rgba16Float], false).is_err());
    }

    #[test]
    fn both_shaders_validate_and_match_host_uniform_sizes() {
        use wgpu::naga::{
            front::wgsl,
            valid::{Capabilities, ValidationFlags, Validator},
        };
        for (source, bytes) in [
            (include_str!("../shaders/beam.wgsl"), size_of::<Uniforms>()),
            (
                include_str!("../shaders/overlay.wgsl"),
                size_of::<OverlayU>(),
            ),
        ] {
            let module =
                wgsl::parse_str(source).unwrap_or_else(|e| panic!("{}", e.emit_to_string(source)));
            Validator::new(ValidationFlags::all(), Capabilities::empty())
                .validate(&module)
                .unwrap();
            let (_, uniform) = module
                .global_variables
                .iter()
                .find(|(_, v)| v.binding.is_some_and(|b| b.binding == 0))
                .unwrap();
            let wgpu::naga::TypeInner::Struct { span, .. } = module.types[uniform.ty].inner else {
                panic!("missing uniform struct")
            };
            assert_eq!(span as usize, bytes);
        }
    }

    #[test]
    fn source_cadence_is_independent_of_counted_beam_steps() {
        use std::time::Duration;
        for hz in [120, 144, 240] {
            for fps in [24000.0 / 1001.0, 25.0, 30.0, 60.0] {
                let mut b = Beam::default();
                let period = 1.0 / f64::from(hz);
                for _ in 0..2 * hz {
                    b.record(Duration::ZERO, period);
                }
                b.toggle(true, None, None).unwrap();
                let steps = if hz == 240 { 4 } else { 2 };
                let mut ticks = 0;
                let mut media = 0.0;
                let mut picture = 0;
                for i in 1..=hz * 60 {
                    let count = if i % 997 == 0 { 3 } else { 1 };
                    let jitter = if i % 2 == 0 { 0.04 } else { -0.04 };
                    ticks += count;
                    let now = Duration::from_secs_f64(f64::from(ticks) * period);
                    let (dt, crossed) = b.record(now, (f64::from(count) + jitter) * period);
                    assert!(b.active());
                    assert_eq!(
                        b.uniforms(),
                        (steps as f32, (ticks % steps) as f32 / steps as f32)
                    );
                    media += dt;
                    if crossed > 0 {
                        let due = source_target(media, fps);
                        let expected = f64::from(ticks) * period * f64::from(fps);
                        assert!(due >= picture && (due as f64 - expected).abs() <= 1.00001);
                        picture = due;
                    }
                }
                assert!((media - f64::from(ticks) * period).abs() < 1e-8);
            }
        }
    }
}
