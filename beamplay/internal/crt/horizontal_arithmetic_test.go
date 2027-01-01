package crt_test

import (
	"beamplay/internal/config"
	"beamplay/internal/signal"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var shaderFloatLiteral = regexp.MustCompile(`(?i)\b\d+\.\d+(?:e[+-]?\d+)?\b`)

// Execute the actual scalar GLSL body as C++ float arithmetic. This is not a
// GPU emulator: texture taps are a uniform grey, so vec3 reduces exactly to a
// scalar. It needs no Vulkan device, and does not copy the shader expression
// under test. A GPU replay is still desirable for driver-specific behaviour.
func shaderFunctionForCPP(t *testing.T, file, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../shaders", file))
	if err != nil {
		t.Fatal(err)
	}
	code := shaderComments.ReplaceAllString(string(data), "")
	for _, loc := range functionStart.FindAllStringSubmatchIndex(code, -1) {
		if code[loc[2]:loc[3]] != name {
			continue
		}
		depth, end := 1, loc[1]
		for depth > 0 && end < len(code) {
			switch code[end] {
			case '{':
				depth++
			case '}':
				depth--
			}
			end++
		}
		// GLSL's unsuffixed decimal literals are float, whereas C++ defaults
		// to double. Preserve the shader's arithmetic type in this harness.
		return shaderFloatLiteral.ReplaceAllString(code[loc[0]:end], "${0}f")
	}
	t.Fatalf("function %s absent from %s", name, file)
	return ""
}

func runShaderCPP(t *testing.T, program string) string {
	t.Helper()
	compiler, err := exec.LookPath("c++")
	if err != nil {
		t.Skip("shader arithmetic test requires a C++17 compiler")
	}
	path := filepath.Join(t.TempDir(), "shader-arithmetic")
	cmd := exec.Command(compiler, "-std=c++17", "-O0", "-fno-fast-math", "-x", "c++", "-", "-o", path)
	cmd.Stdin = strings.NewReader(program)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile shader arithmetic: %v\n%s", err, out)
	}
	out, err := exec.Command(path).CombinedOutput()
	if err != nil {
		t.Fatalf("execute shader arithmetic: %v\n%s", err, out)
	}
	return string(out)
}

func TestNarrowHorizontalBeamPreservesFlatGrey(t *testing.T) {
	for _, sigma := range []string{"0.01", "1e-30", "1e-16", "0.1", "0.124999", "0.125", "0.2", "2"} {
		t.Run(sigma, func(t *testing.T) {
			cfg, err := config.Read(strings.NewReader("beam_h_sigma = " + sigma + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			// Fixed-beam line_colour is the production path for an explicit positive
			// beam_h_sigma. A 720-sample DVD tube resamples to a 3840-pixel field.
			const srcWidth, dstWidth = 720, 3840
			row := make([]float64, srcWidth)
			for i := range row {
				row[i] = .5
			}
			for x, v := range signal.HSpotRow(row, dstWidth, cfg.BeamHSigma, .32, .32) {
				if math.IsNaN(v) || math.Abs(v-.5) > 1e-12 {
					t.Fatalf("CPU mirror control x=%d: %g", x, v)
				}
			}
			program := fmt.Sprintf(`
#include <cmath>
#include <cstdio>
#include <algorithm>
using std::clamp;
using std::min;
using std::abs;
using std::ceil;
using std::exp;
using std::floor;
using vec3 = float; // All three source channels are identically 0.5.
struct ivec2 { int x,y; ivec2(int a,int b):x(a),y(b){} };
struct Sample { float rgb; };
int tex0=0;
ivec2 textureSize(int,int) { return ivec2(%d,1); }
Sample texelFetch(int,ivec2,int) { return {.5f}; }
float tap_texel(int,int,int) { return .5f; }
float U_SL_HORIZONTAL_SIGMA = %.9g;
%s
int main() {
    int bad=0, first=-1;
    float firstValue=0;
    for (int x=0;x<%d;x++) {
        float px=(float(x)+.5f)*%d.f/%d.f;
        float v=line_colour(0,px);
        if (!std::isfinite(v) || std::abs(v-.5f)>1e-5f) {
            bad++; if (first<0) { first=x; firstValue=v; }
        }
    }
    std::printf("%%d %%d %%g\n",bad,first,firstValue);
}
`, srcWidth, float32(cfg.BeamHSigma), shaderFunctionForCPP(t, "horizontal_spot.glsl", "line_colour"), dstWidth, srcWidth, dstWidth)
			out := runShaderCPP(t, program)
			var bad, first int
			var value string
			if _, err := fmt.Sscan(out, &bad, &first, &value); err != nil {
				t.Fatal(err)
			}
			if bad != 0 {
				t.Fatalf("accepted beam_h_sigma=%g: actual line_colour body breaks %d/%d flat-grey pixels; first x=%d value=%s; CPU mirror returns 0.5 everywhere", cfg.BeamHSigma, bad, dstWidth, first, value)
			}
		})
	}
}
