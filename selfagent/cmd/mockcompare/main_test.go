package main

import (
	"os"
	"reflect"
	"slices"
	"testing"

	"selfagent/internal/billing"
	"selfagent/internal/extract"
	"selfagent/internal/provider"
)

func TestCaptureReplayAndBudget(t *testing.T) {
	image, err := os.ReadFile("../../testdata/normal.png")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := provider.Load(func(k string) string {
		if k == "VLM_MODE" {
			return provider.Mock
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	a := (extract.FixtureVLM{}).Read(ctx, image)
	in := []ticket{{ID: "normal", Image: image, A: a}}
	live, err := compare(ctx, cfg, in, false)
	if err != nil {
		t.Fatal(err)
	}
	s := live[0].Snapshot
	if s.Status != billing.Settled || s.Calls != 1 || s.Charged != 4 || len(live[0].C)+len(live[0].D) != 0 {
		t.Fatal(live[0], s)
	}

	cached := []ticket{{ID: "normal", Snapshot: s, A: a, Image: image}}
	// A changed budget cannot trigger a new dispatch on replay.
	cfg.Plan.Budget = 0
	replayed, err := compare(ctx, cfg, cached, true)
	if err != nil || !reflect.DeepEqual(live, replayed) {
		t.Fatal(err, replayed)
	}
	n := a.Fields["number"]
	n.Raw = "O00123"
	a.Fields["number"] = n
	diff, err := compare(ctx, cfg, cached, true)
	if err != nil || len(diff[0].C) != 0 || !slices.Contains(diff[0].D, "number.o0_conflict") ||
		diff[0].Snapshot.B.Fields["number"].Raw != "000123" {
		t.Fatal(err, diff)
	}
	blocked, err := compare(ctx, cfg, in, false)
	if err != nil {
		t.Fatal(err)
	}
	b := blocked[0]
	if b.Snapshot.Calls != 0 || b.Snapshot.Status != billing.Denied || len(b.C) == 0 || len(b.D) == 0 {
		t.Fatal(b)
	}
}

func TestReplayNeverFallsBackToCapture(t *testing.T) {
	for _, batch := range [][]ticket{
		{{ID: "missing"}},
		{{ID: "image", Image: []byte{1}, Snapshot: &snapshot{}}},
		{{ID: "dup", Snapshot: &snapshot{}}, {ID: "dup", Snapshot: &snapshot{}}},
	} {
		if _, err := compare(t.Context(), provider.Config{}, batch, true); err == nil {
			t.Fatal("accepted invalid replay")
		}
	}
}

func TestFaultsOnlyAcceptNamedSyntheticCases(t *testing.T) {
	img, err := os.ReadFile("../../testdata/normal.png")
	if err != nil {
		t.Fatal(err)
	}
	cfg := provider.Config{Mode: provider.Mock}
	for _, input := range []ticket{
		{ID: "invalid-json", Image: []byte("unregistered image")},
		{ID: "invalid-json", Image: img, Snapshot: &snapshot{}},
		{ID: "unregistered", Image: img},
	} {
		if _, err := faultCases(t.Context(), cfg, []ticket{input}); err == nil {
			t.Fatal("unexpected fault input accepted")
		}
	}
}
