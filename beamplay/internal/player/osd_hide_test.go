package player

import (
	"beamplay/internal/config"
	"beamplay/internal/present"
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type osdWindow struct {
	reviewWindow
	polls           atomic.Int64
	seenVisible     atomic.Bool
	seenHidden      atomic.Bool
	visibleAfterKey atomic.Bool
}

func (w *osdWindow) PollEvents() (present.Events, error) {
	n := w.polls.Add(1)
	e := present.Events{}
	switch {
	case n == 400: // a key after the OSD has hidden
		e.Keys = keyEvents(' ')
	case n > 460:
		e.Keys = keyEvents(present.KeyEscape)
	}
	return e, nil
}
func (w *osdWindow) StateChanged(s Snapshot) {
	n := w.polls.Load()
	switch {
	case n < 20 && s.OSDVisible:
		w.seenVisible.Store(true)
	case n > 300 && n < 400 && !s.OSDVisible:
		w.seenHidden.Store(true)
	case n > 410 && n < 450 && s.OSDVisible:
		w.visibleAfterKey.Store(true)
	}
}

type idleRenderer struct{}

func (idleRenderer) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], _ chan<- Status) {
	<-ctx.Done()
}

// The OSD shows at start, hides after the linger with nothing changing, and
// comes back on a key press.
func TestOSDHidesWhenIdleAndReturnsOnKey(t *testing.T) {
	old := osdLinger
	osdLinger = 150 * time.Millisecond
	defer func() { osdLinger = old }()
	w := &osdWindow{}
	done, err := Run(context.Background(), w, idleRenderer{}, Capabilities{StateObserver: w}, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	if !w.seenVisible.Load() || !w.seenHidden.Load() || !w.visibleAfterKey.Load() {
		t.Fatalf("visible at start %v, hidden when idle %v, visible after key %v", w.seenVisible.Load(), w.seenHidden.Load(), w.visibleAfterKey.Load())
	}
}
