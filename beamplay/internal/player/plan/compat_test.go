package plan

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Recorded from the code before planning moved into this package. The digest
// includes every result field (including picture/look values); logs and
// errors stay readable.
// There is deliberately no recording mode in the committed test.
func TestPlanningCompatibility(t *testing.T) {
	type record struct{ Name, Digest, Log, Error string }
	file, err := os.Open("testdata/planning-before-extraction.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scan := bufio.NewScanner(file)
	cases := 0
	rates := []Rate{{24000, 1001}, {24, 1}, {25, 1}, {30000, 1001}, {60000, 1001}, {500, 21}, {47, 2}, {123, 5}, {120, 1}, {144, 1}, {0, 1}}
	for _, panel := range []float64{240, 239.998, 239.98, 144, 165} {
		for ri, rate := range rates {
			for mode := 0; mode < 8; mode++ {
				c := config.Default()
				c.NominalHz, c.PeakNits, c.ReferenceNits = panel, 400, 270
				meta := Metadata{Width: 720, Height: 480, SAR: Rate{Num: 8, Den: 9}, FrameRate: rate, Color: Color{Primaries: "smpte170m"}, DecodePath: "software"}
				decay := false
				switch mode {
				case 1:
					c.CRTHz, c.FPHSlew = 120, 0
				case 2:
					c.CRTHz, c.Pulldown = 96, true
				case 3:
					meta.Cadence, meta.RateSet = Variable, []Rate{rate}
				case 4:
					meta.Cadence, meta.RateSet = Variable, []Rate{rate, {Num: 30000, Den: 1001}}
					c.CRTHz = 120
				case 5:
					c.TubeLines, c.TubeSamples, c.MaskType, c.TubePrimaries, c.VideoLink = 576, 360, "rgb", "trinitron", "svideo"
					c.Diffusion, c.Halation, c.SVM, c.Deband, c.Deflicker, c.DamperWires = .07, .1, .3, true, .5, 2
					c.ScanlineFit, c.HalationKernel, c.HalationStrobe, c.HalationSpill = "overscan", "ring", true, true
				case 6:
					meta.Width, meta.Height, meta.SAR = 1920, 800, Rate{Num: 1, Den: 1}
					c.TubeLines, c.Scanlines, c.BeamHSigma = 480, false, 2
				case 7:
					decay = true
					c.CRTHz = 96
				}
				v, e := BuildVariantWithDecay(c, meta, 3840, 2160, decay)
				rec := record{Name: fmt.Sprintf("panel=%g/rate=%d/mode=%d", panel, ri, mode)}
				if e != nil {
					rec.Error = e.Error()
				} else {
					if v.Setup.FineDiffusionSigma != 0 || v.Setup.SpotSkirt != 0 {
						t.Fatal("historical plan enabled new light spreading")
					}
					if v.Setup.Glass.HalationGlass != nil {
						t.Fatalf("%s: recorded look enabled the glass halo", rec.Name)
					}
					data, err := json.Marshal(planningValue(reflect.ValueOf(v)))
					if err != nil {
						t.Fatal(err)
					}
					rec.Digest = fmt.Sprintf("%x", sha256.Sum256(data))
					rec.Log = LogLine(0, 1, c, meta, v) + LogLine(1, 2, c, meta, v)
				}
				if !scan.Scan() {
					t.Fatalf("missing baseline case %s: %v", rec.Name, scan.Err())
				}
				var want record
				if err := json.Unmarshal(scan.Bytes(), &want); err != nil {
					t.Fatal(err)
				}
				// These historical rows pin defects corrected by the timing QA.
				// Keep the recorded baseline intact; assert the corrected contracts
				// rather than accepting their former refusal or half-target fallback.
				halfPanelFix := rate == (Rate{120, 1}) && panel > 239 && panel < 240 &&
					(mode == 0 || mode == 1 || mode == 3 || mode == 5 || mode == 6)
				vfrTargetFix := mode == 4 && ri < 8 && (panel == 144 || panel == 165)
				if halfPanelFix {
					if e != nil || !v.Plan.Beam || v.Plan.Flashes != 1 ||
						math.Abs(v.Plan.Speed-1) > clock.SpeedTolerance {
						t.Errorf("%s: invalid half-panel cadence: %+v, %v", rec.Name, v.Plan, e)
					}
				} else if vfrTargetFix {
					if e != nil || v.Plan.Beam || v.Plan.Speed != 1 ||
						!strings.Contains(v.Plan.Reason, "no tube grid") {
						t.Errorf("%s: invalid VFR target refusal: %+v, %v", rec.Name, v.Plan, e)
					}
				} else if rec != want {
					t.Errorf("%s: got %+v; want %+v", rec.Name, rec, want)
				}
				cases++
			}
		}
	}
	if scan.Scan() || scan.Err() != nil {
		t.Fatal("unexpected baseline remainder", scan.Err())
	}
	if clock.SpeedTolerance != 0.005+1e-12 {
		t.Fatal("speed tolerance changed")
	}
	t.Logf("%d original planning outputs and exact single/multiple-variant logs", cases)
}

// Ignore only Go type/package names and field capitalization introduced by
// exporting the result, and the three new fields checked above.
func planningValue(v reflect.Value) any {
	switch v.Kind() {
	case reflect.Struct:
		out := map[string]any{}
		for i := 0; i < v.NumField(); i++ {
			name := v.Type().Field(i).Name
			if v.Type() == reflect.TypeFor[PictureSetup]() && (name == "FineDiffusionSigma" || name == "SpotSkirt") ||
				v.Type() == reflect.TypeFor[Glass]() && name == "HalationGlass" {
				continue
			}
			if v.Type() == reflect.TypeFor[PictureSetup]() && v.Type().Field(i).Name == "Emitters" && v.Field(i).IsZero() {
				continue // this recording predates the default-off offsets
			}
			out[strings.ToLower(name)] = planningValue(v.Field(i))
		}
		return out
	case reflect.Array, reflect.Slice:
		out := make([]any, v.Len())
		for i := range out {
			out[i] = planningValue(v.Index(i))
		}
		return out
	case reflect.Bool:
		return v.Bool()
	case reflect.String:
		return v.String()
	case reflect.Int, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint32, reflect.Uint64:
		return v.Uint()
	case reflect.Float32, reflect.Float64:
		return v.Float()
	default:
		panic(v.Kind().String())
	}
}
