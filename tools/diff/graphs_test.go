package main

import (
	"testing"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine/bundle"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// TestParityGraphs: the engine's graph series (fitengine.ComputeGraph) vs the pyfa getters' series
// committed in test/parity-ext/fixtures-graphs.json (graphs.go). Gate line (scripts/gate.sh, -v):
// `Summary ext-graphs: N passed, 0 failed, M pending-data.` (pending-data: see graphs.go).
func TestParityGraphs(t *testing.T) {
	ds, err := bundle.LoadDataset(bundle.FS())
	if err != nil {
		t.Fatal(err)
	}
	res, err := runGraphs("../..", ds, bundle.BuildAllVSkillProfile(ds))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.failures {
		t.Errorf("%s", f)
	}
	for _, p := range res.pendingIDs {
		t.Logf("pending-data: %s", p)
	}
	if res.pending > 0 && datasetHasRadius(ds) {
		t.Errorf("%d graph requests pending on data the dataset now carries", res.pending)
	}
	t.Logf("Summary ext-graphs: %d passed, %d failed, %d pending-data.", res.passed, res.failed, res.pending)
	if res.failed != 0 || res.passed == 0 {
		t.Fatalf("parity-ext graphs: %d passed / %d failed (expected >0 / 0)", res.passed, res.failed)
	}
}

// datasetHasRadius: the bundle carries the type `radius` field (added for the graphs); probed on a hull.
func datasetHasRadius(ds *types.FittingDataset) bool {
	t, ok := ds.GetType(587) // Rifter
	return ok && t.Radius != nil
}
