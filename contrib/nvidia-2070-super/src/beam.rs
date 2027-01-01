//! One clock for a single press of B. Only whole missed refreshes can move
//! the count ahead. The panel rate and sweep length stay fixed until disarm.

use std::collections::VecDeque;
use std::time::Duration;

#[derive(Clone, Copy, Debug)]
pub struct Plan {
    pub refresh: f64,
    pub steps: f64,
}

impl Plan {
    pub fn new(refresh: f64, requested: Option<f64>) -> Result<Self, &'static str> {
        const TOO_SLOW: &str = "beam refused below 49.5 sweeps/s";
        if !refresh.is_finite() || refresh <= 0.0 {
            return Err("no valid refresh estimate");
        }
        // Prefer a whole number of refreshes near 60 sweeps/s. Preserve
        // intentional fractions (e.g. 144 / 60), but discard measurement
        // noise near an integer so the handover doesn't slowly roll.
        let steps = if let Some(hz) = requested {
            if !hz.is_finite() || hz < 49.5 {
                return Err(TOO_SLOW);
            }
            let ratio = refresh / hz;
            if (ratio - ratio.round()).abs() <= 0.05 {
                ratio.round()
            } else {
                ratio
            }
        } else {
            (refresh / 60.0).round().max(2.0)
        };
        if steps < 2.0 {
            return Err("beam needs at least two refreshes per sweep");
        }
        if refresh / steps < 49.5 {
            return Err(TOO_SLOW);
        }
        Ok(Self { refresh, steps })
    }
}

#[derive(Default)]
struct Misses {
    // Keep the last miss across the cutoff to group stalls spanning it.
    last: Option<Duration>,
    recent: VecDeque<(Duration, u32, bool)>,
}

impl Misses {
    fn burst(&mut self, now: Duration, n: u32) -> bool {
        if n == 0 {
            return false;
        }
        let start = self
            .last
            .is_none_or(|t| now - t > Duration::from_millis(100));
        self.last = Some(now);
        while self
            .recent
            .front()
            .is_some_and(|r| now - r.0 > Duration::from_secs(1))
        {
            self.recent.pop_front();
        }
        self.recent.push_back((now, n, start));
        self.recent.iter().filter(|r| r.2).count() >= 4
            || self.recent.iter().map(|r| u64::from(r.1)).sum::<u64>() > 24
    }
}

struct Clock {
    plan: Plan,
    ticks: u64,
}

impl Clock {
    fn new(plan: Plan) -> Self {
        Self { plan, ticks: 0 }
    }

    // How many sweep boundaries did we cross? Never widen the shader's
    // emission window to compensate for a skipped step.
    fn advance(&mut self, missed: u32) -> u64 {
        let before = self.position().0;
        self.ticks += 1 + u64::from(missed);
        self.position().0 - before
    }

    fn position(&self) -> (u64, f32) {
        let sweeps = self.ticks as f64 / self.plan.steps;
        (sweeps.floor() as u64, sweeps.fract() as f32)
    }
}

/// A rejected key press is never queued. Only another press can start a
/// new clock, even if the monitor has since learned a steady period.
#[derive(Default)]
pub struct Beam {
    pub pacing: crate::pacing::PacingMonitor,
    clock: Option<Clock>,
    misses: Misses,
}

impl Beam {
    pub fn active(&self) -> bool {
        self.clock.is_some()
    }

    pub fn reset(&mut self, reason: &str) {
        if self.clock.take().is_some() {
            log::warn!("beam off: {reason}");
        }
        *self = Self::default();
    }

    pub fn plan(&self, requested: Option<f64>, mode: Option<u32>) -> Result<Plan, &'static str> {
        let refresh = self.pacing.refresh().ok_or("waiting for steady timing")?;
        if mode.is_some_and(|mhz| mhz > 0 && (refresh * 1000.0 / f64::from(mhz) - 1.0).abs() > 0.02)
        {
            return Err("FIFO timing disagrees with the reported display mode");
        }
        Plan::new(refresh, requested)
    }

    pub fn toggle(
        &mut self,
        eligible: bool,
        requested: Option<f64>,
        mode: Option<u32>,
    ) -> Result<(), &'static str> {
        if self.clock.take().is_some() {
            log::info!("beam off");
        } else {
            if !eligible {
                return Err("beam needs focused fullscreen playback");
            }
            let plan = self.plan(requested, mode)?;
            self.misses = Misses::default();
            self.clock = Some(Clock::new(plan));
            log::info!("beam on at {:.3} sweeps/s", plan.refresh / plan.steps);
        }
        Ok(())
    }

    /// Return elapsed media seconds and the number of sweep boundaries.
    pub fn record(&mut self, now: Duration, dt: f64) -> (f64, u64) {
        let missed = self.pacing.record(dt);
        if self.misses.burst(now, missed) {
            self.reset("missed refresh burst");
        } else if let Some(clock) = &mut self.clock {
            if self.pacing.refresh().is_none() {
                self.reset("unsteady FIFO timing");
            } else {
                return (
                    (1.0 + f64::from(missed)) / clock.plan.refresh,
                    clock.advance(missed),
                );
            }
        }
        (dt, 0)
    }

    pub fn uniforms(&self) -> (f32, f32) {
        self.clock
            .as_ref()
            .map(|c| (c.plan.steps as f32, c.position().1))
            .unwrap_or((2.0, 0.0))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::pacing::missed;

    #[test]
    fn jitter_leaves_each_slot_in_place() {
        let mut clock = Clock::new(Plan::new(240.0, None).unwrap());
        let mut play_time = 0.0_f64;
        let mut old_failures = 0;
        let mut last_live = 0.0;
        let mut backwards = 0;
        for tick in 1..=864_000 {
            let dt = if tick % 2 == 0 { 0.96 } else { 1.04 } / 240.0;
            play_time += dt;
            let expected = (tick % 4) as f32 / 4.0;
            // July's play_time * crt_hz already fails on the first tick.
            let old = (play_time * 60.0).fract() as f32;
            let gap = (old - expected).abs();
            if gap.min(1.0 - gap) > 0.001 {
                old_failures += 1;
            }
            // In the later variant even tiny rate changes could undo
            // entire sweeps by multiplying all elapsed time again.
            let live = play_time * if tick % 2 == 0 { 59.99 } else { 60.0 };
            if live < last_live {
                backwards += 1;
            }
            last_live = live;
            clock.advance(missed(dt, 1.0 / 240.0));
            assert_eq!(clock.position().1, expected, "tick {tick}");
        }
        assert!(old_failures >= 432_000);
        assert!(backwards > 0);
        println!(
            "old phase errors > 0.001 sweep: {old_failures}, live-rate reversals: {backwards}"
        );
    }

    #[test]
    fn plan_locks_only_near_integers_and_checks_actual_rate() {
        for (hz, steps) in [(120.0, 2.0), (144.0, 2.0), (240.2, 4.0)] {
            assert_eq!(Plan::new(hz, None).unwrap().steps, steps);
        }
        assert_eq!(Plan::new(240.2, Some(60.0)).unwrap().steps, 4.0);
        assert_eq!(Plan::new(144.0, Some(60.0)).unwrap().steps, 2.4);
        assert!(Plan::new(99.0, None).is_ok());
        assert!(Plan::new(98.99, Some(49.5)).is_err());
        assert!(Plan::new(98.99, None).is_err());
        for hz in [0.0, 48.0, 49.49, 80.0, f64::NAN, f64::INFINITY] {
            assert!(Plan::new(120.0, Some(hz)).is_err());
        }
    }

    #[test]
    fn fractional_sweeps_skip_only_whole_refreshes() {
        let mut clock = Clock::new(Plan::new(144.0, Some(60.0)).unwrap());
        let mut ticks = 0;
        for i in 1..=518_400 {
            let n = if i % 997 == 0 { 3 } else { 0 };
            let crossed = clock.advance(n);
            let before = ticks * 5 / 12;
            ticks += u64::from(n) + 1;
            let (cycle, phase) = clock.position();
            assert_eq!(cycle, ticks * 5 / 12);
            assert_eq!(cycle - before, crossed);
            assert!((phase - (ticks * 5 % 12) as f32 / 12.0).abs() < 1e-6);
        }
    }

    #[test]
    fn sliding_limits_group_misses_and_expire_at_the_right_edge() {
        let ms = Duration::from_millis;
        let mut m = Misses::default();
        for t in [500, 600, 701, 802] {
            assert!(!m.burst(ms(t), 1));
        }
        assert!(m.burst(ms(1500), 1));
        let mut m = Misses::default();
        assert!(!m.burst(ms(0), 24));
        assert!(!m.burst(ms(1001), 1));
        assert!(!m.burst(ms(1100), 23));
        assert!(m.burst(ms(1101), 1));
        assert!(Misses::default().burst(ms(0), u32::MAX));
    }

    fn warm(beam: &mut Beam, hz: f64) {
        for _ in 0..(hz * 2.0) as u32 {
            beam.record(Duration::ZERO, 1.0 / hz);
        }
        assert!(beam.pacing.refresh().is_some());
    }

    #[test]
    fn only_a_fresh_eligible_press_arms_after_a_reset() {
        let mut b = Beam::default();
        assert!(b.toggle(true, None, None).is_err());
        warm(&mut b, 240.0);
        assert!(!b.active());
        assert!(b.toggle(false, None, None).is_err());
        assert!(b.toggle(true, None, Some(120_000)).is_err());
        b.toggle(true, None, None).unwrap();
        assert!(b.active());
        b.reset("pause");
        assert!(!b.active());
        warm(&mut b, 240.0);
        assert!(!b.active());
        b.toggle(true, None, Some(240_000)).unwrap();
        b.toggle(false, None, None).unwrap();
        assert!(!b.active());
    }

    #[test]
    fn varying_intervals_never_qualify_and_drift_disarms() {
        let mut b = Beam::default();
        for i in 0..1200 {
            let dt = if i % 2 == 0 { 0.9 } else { 1.1 } / 240.0;
            b.record(Duration::ZERO, dt);
            assert!(b.pacing.refresh().is_none());
        }
        for scale in [0.95, 1.1, 2.0, 0.0, f64::NAN] {
            warm(&mut b, 240.0);
            b.toggle(true, None, None).unwrap();
            for i in 1..=16 {
                b.record(Duration::from_millis(i * 10), scale / 240.0);
            }
            assert!(!b.active());
            b.reset("new run");
        }
    }

    #[test]
    fn a_burst_disarms_until_requalified_and_pressed_again() {
        let mut b = Beam::default();
        warm(&mut b, 240.0);
        b.toggle(true, None, None).unwrap();
        for i in 1..=4 {
            let now = Duration::from_millis(i * 200);
            b.record(now, 2.0 / 240.0);
            assert_eq!(b.active(), i < 4);
            b.record(now, 1.0 / 240.0);
        }
        assert!(b.toggle(true, None, None).is_err());
        warm(&mut b, 240.0);
        assert!(!b.active());
        b.toggle(true, None, None).unwrap();
        b.record(Duration::from_secs(4), 26.0 / 240.0);
        assert!(!b.active());
    }
}
