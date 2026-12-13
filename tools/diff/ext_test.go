package main

import (
	"testing"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine/bundle"
)

// TestParityExt is the parity-ext suite (scenarios.go): the engine vs the pyfa values committed in
// test/parity-ext/fixtures-ext.json, no oracle needed. Gate line (scripts/gate.sh, -v):
// `Summary ext: N passed, 0 failed.`. eve-fit-engine runs the same scenarios and fixtures from
// `npm run test:pyfa`.
func TestParityExt(t *testing.T) {
	ds, err := bundle.LoadDataset(bundle.FS())
	if err != nil {
		t.Fatal(err)
	}
	res, err := runExt("../..", ds, bundle.BuildAllVSkillProfile(ds))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.failures {
		t.Errorf("%s", f)
	}
	for _, p := range res.pendingIDs {
		t.Logf("pending: %s", p)
	}
	t.Logf("Summary ext: %d passed, %d failed.", res.passed, res.failed)
	if res.failed != 0 || res.passed == 0 {
		t.Fatalf("parity-ext: %d passed / %d failed (expected >0 / 0)", res.passed, res.failed)
	}
}
