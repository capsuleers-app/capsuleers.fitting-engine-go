package main

import (
	"math"
	"strings"
	"testing"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine"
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

// scenarioRadii: type `radius` of the graph scenarios' hulls and drones (SDE 3820848, types.jsonl), for
// TestParityGraphsRadius while the bundle does not carry the field yet.
var scenarioRadii = map[int]float64{587: 31, 597: 34, 621: 202, 2185: 20, 17843: 110, 47269: 42} // solo lookup

// TestParityGraphsRadius: the pending-data requests asserted today, with the radius the next bundle
// carries injected into the scenario types: every request must then pass (44/0, as in eve-fit-engine).
func TestParityGraphsRadius(t *testing.T) {
	ds, err := bundle.LoadDataset(bundle.FS())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{587, 597, 621, 2185, 17843, 47269} {
		ty, ok := ds.GetType(id)
		if !ok {
			t.Fatalf("type %d absent", id)
		}
		if ty.Radius == nil {
			r := scenarioRadii[id]
			ty.Radius = &r
		}
	}
	res, err := runGraphs("../..", ds, bundle.BuildAllVSkillProfile(ds))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.failures {
		t.Errorf("%s", f)
	}
	for _, p := range res.pendingIDs {
		t.Errorf("still pending with radius: %s", p)
	}
	if res.failed != 0 || res.pending != 0 || res.passed == 0 {
		t.Fatalf("graphs with radius: %d passed / %d failed / %d pending", res.passed, res.failed, res.pending)
	}
}

// TestGraphEncodeJSON: GraphResult through fitengine.EncodeJSON (the encoder the site route must use):
// JSON.stringify names, chargeTypeID null, non-finite ys as null (encoding/json would refuse NaN).
func TestGraphEncodeJSON(t *testing.T) {
	ds, err := bundle.LoadDataset(bundle.FS())
	if err != nil {
		t.Fatal(err)
	}
	fit := &fitengine.Fit{ShipTypeID: 587}
	opts := &fitengine.ComputeFitOptions{SkillProfile: bundle.BuildAllVSkillProfile(ds)}
	req := &fitengine.GraphRequest{Graph: "lockTime", X: "tgtSigRad", Y: "time", Range: [2]float64{1, 100}}
	out, err := fitengine.ComputeGraph(fit, ds, opts, req)
	if err != nil {
		t.Fatal(err)
	}
	out.Series[0].Ys[0] = math.NaN()
	b, err := fitengine.EncodeJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`{"graph":"lockTime","x":"tgtSigRad","y":"time","series":[{"key":"total","kind":"TOTAL","typeID":0,"chargeTypeID":null,"count":0,"sourceIDs":[],"xs":[1,`,
		`"ys":[null,`, `"markers":[],"unsupported":[],"dataGaps":[]}`} {
		if !strings.Contains(s, want) {
			t.Errorf("EncodeJSON(GraphResult) lacks %s: %.300s", want, s)
		}
	}
}
