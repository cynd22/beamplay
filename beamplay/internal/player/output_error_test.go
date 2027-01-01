package player

import (
	"beamplay/internal/config"
	"beamplay/internal/present"
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type failingOutputWindow struct {
	hidden  atomic.Bool
	changed bool
	failure error
}

func (*failingOutputWindow) Show() error { return nil }
func (w *failingOutputWindow) Hide()     { w.hidden.Store(true) }
func (w *failingOutputWindow) PollEvents() (present.Events, error) {
	return present.Events{PropertiesChanged: w.changed}, w.failure
}
func TestOutputFailureHidesWithoutJoiningRenderer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changed bool
		failure error
	}{
		{name: "poll failed", failure: errors.New("probe unavailable")},
		{name: "physical properties changed", changed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &failingOutputWindow{changed: tc.changed, failure: tc.failure}
			release := make(chan struct{})
			defer close(release)
			result := make(chan error, 1)
			go func() {
				_, err := Run(context.Background(), w, reviewBlockedRenderer{release}, Capabilities{}, config.Default(), nil)
				result <- err
			}()
			select {
			case err := <-result:
				if err == nil || !strings.Contains(err.Error(), "output") || !w.hidden.Load() {
					t.Fatalf("hidden=%t err=%v", w.hidden.Load(), err)
				}
			case <-time.After(time.Second):
				t.Fatal("output failure waited for renderer")
			}
		})
	}
}
