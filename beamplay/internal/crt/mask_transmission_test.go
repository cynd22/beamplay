package crt_test

import (
	"beamplay/internal/config"
	"beamplay/internal/look"
	"fmt"
	"math"
	"strings"
	"testing"
)

// A full repeating pattern on an infinitely wide flat white picture must
// agree with mask_pattern_mean and the transmission used by the light budget.
// These widths contain whole periods, so this is not a cropped-edge effect.
func TestFractionalMaskKeepsWhiteNeutralAndBudgetCorrect(t *testing.T) {
	for _, size := range []float64{1, 2, 1.5, 2.5} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			cfg, err := config.Read(strings.NewReader(fmt.Sprintf("mask_size = %g\nmask_strength = 1\n", size)))
			if err != nil {
				t.Fatal(err)
			}
			program := maskShaderCPP(t) + fmt.Sprintf(`
int main() {
    U_MASK_SIZE=%.9g;
    vec3 sum(0);
    for(int x=0;x<300;x++) sum=sum+mask_pattern(ivec2(x,0));
    std::printf("%%.9g %%.9g %%.9g %%.9g\n",sum.r/300,sum.g/300,sum.b/300,mask_pattern_mean());
}`, float32(size))
			var mean [3]float64
			var advertised float64
			if _, err := fmt.Sscan(runShaderCPP(t, program), &mean[0], &mean[1], &mean[2], &advertised); err != nil {
				t.Fatal(err)
			}
			actualLuma := look.Luma2020[0]*mean[0] + look.Luma2020[1]*mean[1] + look.Luma2020[2]*mean[2]
			budget := look.MaskTransmission(look.MaskMG, size, cfg.MaskStrength, 0, 0, nil)
			if math.Abs(mean[0]-advertised) > 1e-6 || math.Abs(mean[1]-advertised) > 1e-6 || math.Abs(mean[2]-advertised) > 1e-6 || math.Abs(actualLuma-budget) > 1e-6 {
				t.Fatalf("accepted mask_size=%g: full-period white RGB means=%v; shader claims per-channel %g; actual luma=%g vs light-budget transmission=%g", size, mean, advertised, actualLuma, budget)
			}
		})
	}
}
