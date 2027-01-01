package media_test

import (
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Interpose only the FFmpeg subtitle decode boundary. Probing and opening
// complete normally; the child arms a single EIO immediately before Read.
// This exercises the real Go and C reader/cache paths without changing them.
const faultsSubtitleDecodeShim = `
#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <libavcodec/avcodec.h>
int avcodec_decode_subtitle2(AVCodecContext *c, AVSubtitle *s, int *got, const AVPacket *p) {
    static int calls;
    const char *armed = getenv("BEAMPLAY_TEST_SUB_ARM");
    if (armed && armed[0] == '1' && ++calls == 1) {
        fprintf(stderr, "fault: injected subtitle decode EIO at call 1\n");
        *got = 0;
        return AVERROR(EIO);
    }
    int (*real)(AVCodecContext *, AVSubtitle *, int *, const AVPacket *) = dlsym(RTLD_NEXT, "avcodec_decode_subtitle2");
    return real(c, s, got, p);
}
`

func TestSubtitleDecodeErrorIsReported(t *testing.T) {
	if mode := os.Getenv("BEAMPLAY_TEST_SUB_CHILD"); mode != "" {
		faultsSubtitleDecodeChild(t, mode)
		return
	}
	path := subtest.TracksFixture(t)
	dir := t.TempDir()
	src, lib := filepath.Join(dir, "decode.c"), filepath.Join(dir, "decode.so")
	if err := os.WriteFile(src, []byte(faultsSubtitleDecodeShim), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("sh", "-c", `exec ${CC:-cc} $(pkg-config --cflags libavcodec) -shared -fPIC -o "$1" "$2" -ldl`, "sh", lib, src).CombinedOutput(); err != nil {
		t.Fatalf("compile fault shim: %v\n%s", err, out)
	}
	preload := lib
	if os.Getenv("BEAMPLAY_SANITIZE") == "1" {
		// ASan must be first even when the child interposes an FFmpeg function.
		out, err := exec.Command("cc", "-print-file-name=libasan.so").Output()
		if err != nil {
			t.Fatalf("locate address sanitizer runtime: %v", err)
		}
		runtime := strings.TrimSpace(string(out))
		if !filepath.IsAbs(runtime) {
			t.Fatalf("address sanitizer runtime not found: %q", runtime)
		}
		preload = runtime + ":" + lib
	}
	for _, mode := range []string{"reader", "cache"} {
		for _, inject := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fail=%t", mode, inject), func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestSubtitleDecodeErrorIsReported$", "-test.v")
				cmd.Env = append(os.Environ(), "LD_PRELOAD="+preload, "BEAMPLAY_TEST_SUB_CHILD="+mode, "BEAMPLAY_TEST_SUB_PATH="+path, fmt.Sprintf("BEAMPLAY_TEST_SUB_INJECT=%t", inject))
				out, err := cmd.CombinedOutput()
				if inject && !strings.Contains(string(out), "fault: injected subtitle decode EIO at call 1") {
					t.Fatalf("fault was not injected: %v\n%s", err, out)
				}
				if err != nil {
					t.Fatalf("child %v\n%s", err, out)
				}
			})
		}
	}
}

func faultsSubtitleDecodeChild(t *testing.T, mode string) {
	path := os.Getenv("BEAMPLAY_TEST_SUB_PATH")
	d, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	streams, err := d.SubtitleStreams()
	d.Close()
	if err != nil || len(streams) < 2 {
		t.Fatalf("streams: %v %v", streams, err)
	}
	s := streams[1] // one normal, valid SRT event
	var read func() (bool, error)
	var renderer *subs.Renderer
	var cache *media.SubtitleCache
	if mode == "reader" {
		rd, err := media.OpenSubtitleReader(path, s.Stream)
		if err != nil {
			t.Fatal(err)
		}
		defer rd.Close()
		s.Header = rd.Header()
		renderer, err = subs.Open(subs.Choice{Source: "embedded", Stream: s}, nil, subs.Config{FrameWidth: 320, FrameHeight: 240, StorageWidth: 320, StorageHeight: 240})
		if err != nil {
			t.Fatal(err)
		}
		defer renderer.Close()
		fn, ctx := renderer.Sink()
		read = func() (bool, error) { return rd.Read(64, fn, ctx) }
	} else {
		var err error
		cache, err = media.OpenSubtitleCache(path)
		if err != nil {
			t.Fatal(err)
		}
		defer cache.Close()
		read = func() (bool, error) { return cache.Read(64) }
	}
	injected := os.Getenv("BEAMPLAY_TEST_SUB_INJECT") == "true"
	if injected {
		t.Setenv("BEAMPLAY_TEST_SUB_ARM", "1")
	}
	for {
		done, err := read()
		if err != nil {
			if injected {
				return
			}
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	if cache != nil {
		s.Header = cache.Header(s.Stream)
		renderer, err = subs.Open(subs.Choice{Source: "embedded", Stream: s}, nil, subs.Config{FrameWidth: 320, FrameHeight: 240, StorageWidth: 320, StorageHeight: 240})
		if err != nil {
			t.Fatal(err)
		}
		defer renderer.Close()
		fn, ctx := renderer.Sink()
		cache.Replay(s.Stream, fn, ctx)
	}
	if injected {
		t.Fatal("subtitle decode error was not reported")
	}
	if renderer.Events() != 1 {
		t.Fatalf("baseline SRT event count=%d, want 1", renderer.Events())
	}
}
