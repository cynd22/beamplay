package audio

import (
	"beamplay/internal/testenv"
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"unsafe"
)

func TestDummyStreamQueueSpeedLatencyAndClose(t *testing.T) {
	stream, err := Open(48000, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if stream.Driver() != "dummy" {
		t.Fatal("test must not produce sound", stream.Driver())
	}
	pcm := make([]float32, 4800*2)
	for i := 0; i < 4800; i++ {
		x := float32(.01 * math.Sin(2*math.Pi*440*float64(i)/48000))
		pcm[2*i], pcm[2*i+1] = x, x
	}
	if err := stream.Queue(pcm); err != nil {
		t.Fatal(err)
	}
	if err := stream.SetSpeed(1.000992); err != nil {
		t.Fatal(err)
	}
	speed, err := stream.Speed()
	if err != nil || math.Abs(speed-1.001) > 1e-6 {
		t.Fatal(speed, err)
	}
	latency, err := stream.Latency()
	if err != nil || math.Abs(latency.QueueSeconds-.1/1.001) > 1e-7 || latency.BackendBufferSeconds <= 0 || !latency.Estimated {
		t.Fatal(latency, err)
	}
	if err := stream.Resume(); err != nil {
		t.Fatal(err)
	}
	// Real dummy callbacks must consume queued PCM, rather than merely opening
	// successfully. Poll briefly to tolerate backend chunk size and CI jitter.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		l, err := stream.Latency()
		if err != nil {
			t.Fatal(err)
		}
		if l.QueueSeconds < latency.QueueSeconds {
			break
		}
		time.Sleep(time.Millisecond * 5)
	}
	after, err := stream.Latency()
	if err != nil || after.QueueSeconds >= latency.QueueSeconds {
		t.Fatal("dummy did not consume PCM", after, err)
	}
	if err := stream.Pause(); err != nil {
		t.Fatal(err)
	}
	if err := stream.Clear(); err != nil {
		t.Fatal(err)
	}
	stream.Close()
	stream.Close()
	if err := stream.SetSpeed(1); err == nil {
		t.Fatal("closed stream accepted speed")
	}
}

func TestDummyConcurrentControls(t *testing.T) {
	s, err := Open(48000, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if err := s.SetSpeed(1.001); err != nil {
					t.Error(err)
				}
				if _, err := s.Latency(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestDecodeAudioIntoDummySDL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.wav")
	// Fixture generation never opens an audio device. A deterministic 0.2-s
	// PCM source gives an independent sample-count and seek target.
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=0.2", "-c:a", "pcm_s16le", path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate fixture: %v %s", err, output)
	}
	decoder, err := OpenDecoder(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	s, err := Open(48000, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	frames := 0
	energy := 0.0
	lastPTS := -1.0
	for {
		block, err := decoder.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if block.PTS < lastPTS || block.Rate != 48000 || block.Channels != 1 || block.Frames <= 0 {
			t.Fatal("invalid decoded PCM", block)
		}
		lastPTS = block.PTS
		frames += block.Frames
		samples := unsafe.Slice((*float32)(unsafe.Pointer(block.pcm.data)), block.Frames*block.Channels)
		for _, sample := range samples {
			energy += float64(sample) * float64(sample)
		}
		if err := s.QueueBlock(block); err != nil {
			t.Fatal(err)
		}
		block.Close()
	}
	if frames != 9600 {
		t.Fatal("audio sample loss", frames)
	}
	if rms := math.Sqrt(energy / float64(frames)); math.Abs(rms-.125/math.Sqrt2) > .0001 {
		t.Fatal("decoded sine energy is wrong", rms)
	}
	if err := decoder.Seek(.1); err != nil {
		t.Fatal(err)
	}
	block, err := decoder.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer block.Close()
	if block.PTS > .1 || block.PTS < 0 {
		t.Fatal("bad seek PTS", block.PTS)
	}
	decoder.Close()
	decoder.Close()
	if _, err := decoder.Next(); err == nil {
		t.Fatal("closed decoder accepted read")
	}
}

func TestControllerThirtyMinuteDriftAndLatency(t *testing.T) {
	for _, drift := range []float64{-.0008, -.0004, 0, .0004, .0008} {
		for _, latency := range []float64{0, .04, .2, .25} {
			controller := Controller{DeviceOffset: .015}
			const speed = 1.001
			const dt = .01
			audioPTS := latency*speed - controller.DeviceOffset
			maxFinalOffset := 0.0
			for i := 0; i < 180000; i++ {
				videoPTS := float64(i) * dt * speed
				ratio := controller.Ratio(speed, videoPTS, audioPTS, latency, dt)
				if math.Abs(ratio/speed-1) > .00100000001 {
					t.Fatal("correction exceeds ±0.1%", ratio)
				}
				if i >= 174000 {
					maxFinalOffset = math.Max(maxFinalOffset, math.Abs(controller.Offset(videoPTS, audioPTS, latency, speed)))
				}
				audioPTS += dt * ratio * (1 + drift)
			}
			if maxFinalOffset >= .005 {
				t.Fatalf("drift %g latency %g final-minute max offset %.6f", drift, latency, maxFinalOffset)
			}
		}
	}
}

func TestControllerResetKeepsOffsetAndNoAllocation(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	p := Controller{DeviceOffset: .025}
	p.integral = .02
	p.Reset()
	if p.integral != 0 || p.DeviceOffset != .025 {
		t.Fatal("reset changed saved device offset")
	}
	if n := testing.AllocsPerRun(1000, func() { _ = p.Ratio(1.001, 100, 100.2, .2, .01) }); n != 0 {
		t.Fatal("audio controller allocates", n)
	}
}

// Float conversion must not push a selected whole-Hz rate into the previous
// bin. Include film, unity, negative corrections, and half-Hz boundaries at
// representative source rates; no device or audio subsystem is needed.
func TestNearestStreamRatio(t *testing.T) {
	for _, rate := range []int{8000, 8001, 44100, 44101, 48000, 96000, 192000, 384000} {
		for _, ratio := range []float64{.01, .9998, .999999, 1, 1.000992, 1.001, 1.000992 * (1 - 200e-6), 1.000992 * (1 + 200e-6), 100} {
			got := nearestStreamRatio(rate, ratio)
			hz := float64(int(float32(rate) * got))
			want := math.Round(float64(rate) * ratio)
			// At extreme speed/rate combinations float32 also quantizes Hz.
			tolerance := math.Max(0, float64(math.Nextafter32(float32(want), float32(math.Inf(1)))-float32(want)))
			if hz < want || hz-want > tolerance || got < .01 || got > 100 {
				t.Fatalf("rate=%d ratio=%.12f: applied %.9f Hz, want %.0f", rate, ratio, hz, want)
			}
		}
		for _, fraction := range []float64{.499, .501} {
			ratio := (float64(rate) + fraction) / float64(rate)
			got := int(float32(rate) * nearestStreamRatio(rate, ratio))
			if got != int(math.Round(float64(rate)*ratio)) {
				t.Fatalf("rate=%d half-Hz %.3f chose %d", rate, fraction, got)
			}
		}
	}
}
