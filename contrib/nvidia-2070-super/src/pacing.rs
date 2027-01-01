//! CPU intervals between successful FIFO acquisitions. This can reject
//! visibly irregular scheduling, but cannot certify fixed-rate scanout.

use std::collections::VecDeque;

#[derive(Default)]
pub struct PacingMonitor {
    elapsed: f64,
    period: Option<f64>,
    window: VecDeque<f64>,
    window_time: f64,
}

// Conservative heuristics, in fractions of one refresh. Check both scatter
// and drift: a new, perfectly regular refresh rate also invalidates a plan.
fn steady(samples: impl Iterator<Item = f64>, period: f64) -> bool {
    let (mut sum, mut squares, mut count) = (0.0, 0.0, 0);
    for dt in samples {
        let error = dt / period - 1.0;
        if error.abs() > 0.20 {
            return false;
        }
        sum += error;
        squares += error * error;
        count += 1;
        if count == 16 {
            if sum.abs() > 0.015 * 16.0 || squares > 0.06 * 0.06 * 16.0 {
                return false;
            }
            (sum, squares, count) = (0.0, 0.0, 0);
        }
    }
    true
}

pub fn missed(dt: f64, period: f64) -> u32 {
    ((dt / period).round() as u32).saturating_sub(1)
}

impl PacingMonitor {
    pub fn refresh(&self) -> Option<f64> {
        self.period.map(f64::recip)
    }

    // Only feed intervals with an unbroken run of drawable pictures.
    // Return raw misses, including long stalls, for the sliding safety limit.
    pub fn record(&mut self, dt: f64) -> u32 {
        if !dt.is_finite() || dt <= 0.0 {
            *self = Self::default();
            return 0;
        }
        self.elapsed += dt;
        if self.elapsed < 0.5 {
            return 0;
        }
        self.window.push_back(dt);
        self.window_time += dt;
        // Keep a full second, bounded even if FIFO isn't throttling us.
        while self.window.len() > 1
            && (self.window_time - self.window[0] >= 1.0 || self.window.len() > 1024)
        {
            self.window_time -= self.window.pop_front().unwrap();
        }
        if let Some(p) = self.period {
            let n = missed(dt, p);
            // Allow isolated integer gaps. Consecutive doubles could be
            // a mode change to half rate. Never keep counting through it.
            let recent = self.window.iter().rev().take(16);
            if recent.clone().take(3).all(|&d| missed(d, p) > 0)
                || !steady(recent.map(|&d| d - f64::from(missed(d, p)) * p), p)
            {
                *self = Self::default();
            }
            return n;
        }
        if self.window_time >= 1.0 && self.window.len() >= 30 {
            let period = self.window_time / self.window.len() as f64;
            if steady(self.window.iter().rev().copied(), period) {
                self.period = Some(period);
            }
        }
        0
    }

    pub fn summary(&self, mode: &str) -> String {
        let Some(p) = self.period else {
            return format!("crt-beam-player · {mode} · waiting for steady timing");
        };
        let mean = self.window_time / self.window.len() as f64;
        let variance =
            self.window.iter().map(|d| (d - mean).powi(2)).sum::<f64>() / self.window.len() as f64;
        let mut sorted: Vec<_> = self.window.iter().copied().collect();
        sorted.sort_by(f64::total_cmp);
        let p99 = sorted[sorted.len() * 99 / 100] * 1000.0;
        let max = sorted[sorted.len() - 1] * 1000.0;
        let drops: u64 = self.window.iter().map(|&d| u64::from(missed(d, p))).sum();
        format!(
            "crt-beam-player · {mode} · FIFO estimate {:.2} Hz · {:.2} ms ±{:.2} · p99 {p99:.2} · max {max:.2} · missed ~{drops}/s · {:.0} fps",
            p.recip(),
            mean * 1000.0,
            variance.sqrt() * 1000.0,
            mean.recip()
        )
    }
}
