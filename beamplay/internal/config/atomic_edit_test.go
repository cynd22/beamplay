package config_test

import (
	"beamplay/internal/config"
	"strings"
	"testing"
)

func TestAtomicCoupledSettings(t *testing.T) {
	// README documents config set key=value... as an atomic edit. The
	// settings reference requires bloom < sigma - .05. Both endpoints below
	// satisfy it; a valid batch must be checked as a complete new state.
	for _, tc := range []struct {
		name, before, after string
		pairs               []config.Assignment
	}{
		{"narrower", "beam_sigma = 0.45\nbeam_bloom = 0.3\n",
			"beam_sigma = 0.2\nbeam_bloom = 0.1\n",
			[]config.Assignment{{Key: "beam_sigma", Value: "0.2"}, {Key: "beam_bloom", Value: "0.1"}}},
		{"wider", "beam_sigma = 0.2\nbeam_bloom = 0.1\n",
			"beam_sigma = 0.45\nbeam_bloom = 0.3\n",
			[]config.Assignment{{Key: "beam_sigma", Value: "0.45"}, {Key: "beam_bloom", Value: "0.3"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := config.Read(strings.NewReader(tc.before)); err != nil {
				t.Fatal("invalid starting fixture:", err)
			}
			want, err := config.Read(strings.NewReader(tc.after))
			if err != nil {
				t.Fatal("invalid final fixture:", err)
			}
			_, got, errs := config.Edit(tc.before, tc.pairs)
			if len(errs) != 0 {
				t.Fatalf("atomic edit rejects a valid final configuration: %v", errs)
			}
			if got.BeamSigma != want.BeamSigma || got.BeamBloom != want.BeamBloom {
				t.Fatalf("wrong final beam: sigma=%g bloom=%g", got.BeamSigma, got.BeamBloom)
			}
		})
	}
}
