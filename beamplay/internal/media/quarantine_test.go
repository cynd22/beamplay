package media

import (
	"errors"
	"testing"
)

func TestQuarantinedFrameRejectsFurtherUse(t *testing.T) {
	frame := &Frame{}
	frame.Quarantine()
	frame.Quarantine()
	frame.Close()
	if frame.AVFrame() != nil {
		t.Fatal("quarantined frame may still be submitted")
	}
	if _, _, _, err := frame.Luma(); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("quarantined frame may still be read: %v", err)
	}
}

func TestQuarantinedDecoderRejectsFurtherWork(t *testing.T) {
	decoder := &Decoder{}
	decoder.Quarantine()
	decoder.Quarantine()
	decoder.Close()
	if _, err := decoder.Next(); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("quarantined decoder accepted decode: %v", err)
	}
	if err := decoder.Seek(0); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("quarantined decoder accepted pool flush: %v", err)
	}
}
