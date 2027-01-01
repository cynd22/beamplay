package crt_test

import (
	"beamplay/internal/beamref"
	"fmt"
	"math"
	"strings"
	"testing"
)

// At the bottom of the screen at phase zero, only history[2] can emit.
// Changing the not-yet-displayed history[1] must not change its grille.
func TestUnlitHistoryCannotChangeDisplayedGrille(t *testing.T) {
	for _, balance := range []float64{0, .5, 1} {
		for _, decay := range []float64{0, .25} {
			t.Run(fmt.Sprintf("decay=%g/balance=%g", decay, balance), func(t *testing.T) {
				history := beamref.History{{}, {}, {.5, .5, .5}}
				other := history
				other[1] = beamref.RGB{1, 1, 1}
				emit := func(h beamref.History) beamref.RGB {
					return beamref.EmitPhosphor(h, 0, .875, 2, 1, decay)
				}
				a, b := emit(history), emit(other)
				if a != b || a[0] <= 0 {
					t.Fatalf("bad oracle: history[1] must emit nothing here; %v vs %v", a, b)
				}
				// Compile the real beam and wrapper with exact uniform texture taps.
				// Scalar pulse/decay helpers are extracted too; no GPU is required.
				program := historyShaderCPP(t, decay, balance) + `
int main() {
    U_MASK_TYPE=1; U_MASK_CUT=.9f; U_MASK_STRENGTH=.5f;
    fields[1]=vec3(0); vec3 a=beamplay(ivec2(0,3)).rgb;
    fields[1]=vec3(1); vec3 b=beamplay(ivec2(0,3)).rgb;
    std::printf("%.9g %.9g\n",a.g,b.g);
}`
				var dark, bright float64
				if _, err := fmt.Sscan(runShaderCPP(t, program), &dark, &bright); err != nil {
					t.Fatal(err)
				}
				if math.Abs(dark-a[0]*.3) > 1e-6 || math.Abs(dark-bright) > 1e-6 {
					t.Fatalf("decay=%g: identical emitting history[2], CPU emission=%v; changing non-emitting history[1] changes displayed green from %g to %g", decay, a, dark, bright)
				}
			})
		}
	}
}

func historyShaderCPP(t *testing.T, decay, balance float64) string {
	t.Helper()
	return maskShaderCPP(t) + fmt.Sprintf(`

struct vec4 { vec3 rgb; float a; vec4(vec3 c,float alpha):rgb(c),a(alpha){} };
int tex0=0,tex1=1,tex2=2;
vec3 fields[3]={vec3(0),vec3(0),vec3(.5f)};
float U_BEAM_ENABLED=1,U_MASK_ENABLED=1,U_DAMPER_STRENGTH=0,U_HALO_MASK=0,U_ENCODE_ENABLED=0;
float U_FLASH_BALANCE=%.9g;
float U_BEAM_GAIN=1,U_BEAM_FPH=2,U_BEAM_PHASE=0,U_SEAM_SOFTEN=0,U_DECAY_TAU=%.9g;
ivec2 textureSize(int,int) { return ivec2(1,4); }
vec4 texelFetch(int tex,ivec2,int) { return vec4(fields[tex],1); }
float damper(ivec2) { return 1; }
vec3 halo_mask_weight(vec3) { return vec3(1); }
vec3 output_code(vec3 v,ivec2,vec3) { return v; }
%s
%s
%s
float minflash_light(float t,float e,float s) { return overlap(t,t+e,s,s+1); }
%s
%s
%s
%s
`, balance, decay, shaderFunctionForCPP(t, "pulse_overlap.glsl", "overlap"),
		shaderFunctionForCPP(t, "decay.glsl", "tail_light"),
		shaderFunctionForCPP(t, "decay.glsl", "decay_light"),
		shaderFunctionForCPP(t, "flash.glsl", "flash_light"),
		shaderFunctionForCPP(t, "flash_balance.glsl", "balanced_flash"),
		shaderFunctionForCPP(t, "beam.glsl", "beam_emission"),
		shaderFunctionForCPP(t, "beam_output.glsl", "beamplay"))
}

// Independent field emission references cover overlaps, the one-slot cap,
// saturated colours and equal-strength/mask-off paths across a tube cycle.
func TestHistoryGrilleMatchesFieldContributions(t *testing.T) {
	history := beamref.History{{.8, .2, .5}, {.1, .9, .3}, {.6, .4, .7}}
	for _, decay := range []float64{0, .25} {
		for _, balance := range []float64{0, .5, 1} {
			program := historyShaderCPP(t, decay, balance) + `
int main() {
 U_MASK_TYPE=1;
 fields[0]=vec3(.8f,.2f,.5f); fields[1]=vec3(.1f,.9f,.3f); fields[2]=vec3(.6f,.4f,.7f);
 for(int mode=0;mode<3;mode++) {
  U_MASK_ENABLED=mode==2?0:1; U_MASK_CUT=mode==1?.5f:.9f; U_MASK_STRENGTH=.5f;
  for(int phase=0;phase<4;phase++) {
   U_BEAM_PHASE=phase*.25f;
   for(int y=0;y<4;y++) {
    vec3 v=beamplay(ivec2(0,y)).rgb;
    std::printf("%d %d %d %.9g %.9g %.9g\n",mode,phase,y,v.r,v.g,v.b);
   }
  }
 }
}`
			for _, line := range strings.Split(strings.TrimSpace(runShaderCPP(t, program)), "\n") {
				var mode, phase, y int
				var got beamref.RGB
				if _, err := fmt.Sscan(line, &mode, &phase, &y, &got[0], &got[1], &got[2]); err != nil {
					t.Fatal(err)
				}
				var total, masked beamref.RGB
				for field, picture := range history {
					var alone beamref.History
					alone[field] = picture
					emission := beamref.EmitBalanced(alone, float64(phase)/4, (float64(y)+.5)/4, 2, 1, 0, 0, decay, balance)
					brightness := max(picture[0], picture[1], picture[2])
					cut := .9
					if mode == 1 {
						cut = .5
					}
					strength := cut + (.5-cut)*brightness
					for ch := range 3 {
						grille := 1.0
						if mode != 2 && ch != 0 {
							grille = 1 - strength
						}
						total[ch] += emission[ch]
						masked[ch] += emission[ch] * grille
					}
				}
				for ch := range 3 {
					want := masked[ch]
					if decay > 0 {
						want /= max(total[ch], 1)
					}
					if math.IsNaN(got[ch]) || math.Abs(got[ch]-want) > 2e-6 {
						t.Fatalf("decay=%g balance=%g mode=%d phase=%d row=%d ch=%d got %g want %g", decay, balance, mode, phase, y, ch, got[ch], want)
					}
				}
			}
		}
	}
}
