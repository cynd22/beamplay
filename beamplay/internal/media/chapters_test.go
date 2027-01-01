package media_test

import (
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"math"
	"reflect"
	"testing"
)

func TestChaptersFromContainer(t *testing.T) {
	d, err := media.Open(mediatest.Chapters(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got, err := d.Chapters()
	if err != nil {
		t.Fatal(err)
	}
	want := []media.Chapter{{0, 2, "Intro"}, {2, 4.5, "Part A"}, {4.5, 6, ""}}
	if len(got) != len(want) {
		t.Fatalf("chapters %+v", got)
	}
	for i := range want {
		if math.Abs(got[i].Start-want[i].Start) > 1e-6 || math.Abs(got[i].End-want[i].End) > 1e-6 || got[i].Title != want[i].Title {
			t.Fatalf("chapter %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestChaptersNoneIsEmptyList(t *testing.T) {
	d, err := media.Open(mediatest.TwoAudio(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got, err := d.Chapters()
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("chapters %#v err %v, want an empty non-nil list", got, err)
	}
}

func TestNormalizeChapters(t *testing.T) {
	in := []media.Chapter{{5, -1, "c"}, {-0.5, 1, "a"}, {1, 0.5, "b"}}
	got := media.NormalizeChapters(in, 9)
	want := []media.Chapter{{0, 1, "a"}, {1, 5, "b"}, {5, 9, "c"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}
