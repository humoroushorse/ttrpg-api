package tabletop

import (
	"strings"
	"testing"
)

func TestCheckMeasure(t *testing.T) {
	warning := "through Goblin #2"
	size := 2.0
	path := []measurePoint{{0, 0}, {1, 1}, {2, 1}}
	long := strings.Repeat("x", maxMeasureWarning+1)
	tooManyStops := make([]measurePoint, maxMeasureStops+1)
	for _, tc := range []struct {
		name string
		in   MeasureRecord
		dm   bool
		// a part of the error; empty: it's kept
		wantErr string
	}{
		{name: "a ruler with a stop", in: MeasureRecord{Kind: "ruler", From: measurePoint{1, 1}, Stops: []measurePoint{{3, 4}}, To: measurePoint{5, 5}}},
		{name: "a circle reaching past the edge", in: MeasureRecord{Kind: "circle", From: measurePoint{0, 0}, To: measurePoint{-4, 0}}},
		{name: "a path with its squares", in: MeasureRecord{Kind: "path", From: measurePoint{0, 0}, To: measurePoint{2, 1}, Via: &path, Size: &size}},
		{name: "steps with a warning", in: MeasureRecord{Kind: "squares", From: measurePoint{0, 0}, To: measurePoint{4, 0}, Blocked: []measurePoint{{2, 0}}, Warning: &warning}},
		{name: "an unknown kind", in: MeasureRecord{Kind: "hexagon"}, wantErr: "measure.kind"},
		{name: "a start off the scene", in: MeasureRecord{Kind: "ruler", From: measurePoint{-1, 0}}, wantErr: "measure.from.x"},
		{name: "an end far off it", in: MeasureRecord{Kind: "ruler", To: measurePoint{0, 100}}, wantErr: "measure.to.y"},
		{name: "stops on a shape", in: MeasureRecord{Kind: "cone", Stops: []measurePoint{{1, 1}}}, wantErr: "measure.stops"},
		{name: "too many stops", in: MeasureRecord{Kind: "ruler", Stops: tooManyStops}, wantErr: "at most 20"},
		{name: "a path's squares on a ruler", in: MeasureRecord{Kind: "ruler", Via: &path}, wantErr: "only a path"},
		{name: "a path square between cells", in: MeasureRecord{Kind: "path", Via: &[]measurePoint{{0.5, 0}}}, wantErr: "whole cells"},
		{name: "a warning on a shape", in: MeasureRecord{Kind: "circle", Warning: &warning}, wantErr: "only steps"},
		{name: "a long warning", in: MeasureRecord{Kind: "squares", Warning: &long}, wantErr: "at most 200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := checkMeasure(tc.in, 10, 10, tc.dm)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error %v, want one about %q", err, tc.wantErr)
			}
		})
	}
}

func TestCheckMeasureDropsADMsWarnings(t *testing.T) {
	warning := "through the hidden ogre"
	in := MeasureRecord{Kind: "squares", From: measurePoint{0, 0}, To: measurePoint{4, 0},
		Blocked: []measurePoint{{2, 0}}, Warning: &warning}
	out, err := checkMeasure(in, 10, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Blocked != nil || out.Warning != nil {
		t.Fatalf("a DM's measure kept its warnings: %+v", out)
	}
	if kept, _ := checkMeasure(in, 10, 10, false); kept.Warning == nil || len(kept.Blocked) != 1 {
		t.Fatalf("a player's measure lost its warnings: %+v", kept)
	}
}
