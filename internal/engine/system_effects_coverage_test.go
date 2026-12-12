package engine_test

import (
	"testing"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine/bundle"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/engine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// TestSystemEffectCoverage: ogni effetto di un beacon del bundle ha le sue righe in systemEffectRows
// (porto degli handler pyfa) o sta in SystemEffectNoPyfaHandler. I beacon non passano dal dispatcher
// modifierInfo, quindi l'audit di copertura non basta: un effetto nuovo di CCP sui beacon finirebbe muto.
func TestSystemEffectCoverage(t *testing.T) {
	ds, err := bundle.LoadDataset(bundle.FS())
	if err != nil {
		t.Fatal(err)
	}
	exempt := map[int]bool{}
	for _, id := range engine.SystemEffectNoPyfaHandler {
		exempt[id] = true
	}
	tbl := ds.TypesByBucket[types.BucketSystemEffects]
	if tbl.Len() == 0 {
		t.Fatal("no system-effect types in the bundle")
	}
	for i := 0; i < tbl.Len(); i++ {
		_, ty := tbl.At(i)
		for _, e := range ty.Effects {
			if !engine.SystemEffectHasRow(e.ID) && !exempt[e.ID] {
				t.Errorf("beacon %d (%s): effect %d has no systemEffectRows entry", ty.ID, ty.Name, e.ID)
			}
		}
	}
}
