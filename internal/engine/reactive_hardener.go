package engine

// Hardener reattivi regolati a mano (SITE-230 PR-5, gemello di src/reactiveHardener.ts).
// pyfa non ha una distribuzione a mano: Module.reactiveHardenerPatternOverride e' None (profilo del fit),
// 'disable' ("Do Not Adapt") o un profilo di danno del modulo (eos/utils/reactiveHardener.py). Il ramo
// 'disable' applica alla nave le risonanze del modulo come PreMul penalizzato (penaltyGroup preMul), lo
// stesso passo finale della media adattata: la distribuzione a mano segue quel passo con le risonanze
// 1 - valore. Coincide con pyfa dove pyfa ci arriva (15x4 = 'disable', 60 su un tipo, 30/30 su due:
// scenari rah-* della suite ext); le altre distribuzioni hanno solo i test unitari.

import (
	"math"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// reactiveManualTolerance: scarto ammesso tra la somma chiesta e quella del modulo (0,01 punti %).
const reactiveManualTolerance = 1e-4

// applyManualReactive applica la distribuzione a mano del modulo, se c'e' ed e' valida; false = il
// modulo si adatta come sempre (o resta com'e' senza profilo).
func applyManualReactive(ctx *FitContext, mod *ItemState, res [4]int) bool {
	r := mod.ReactiveResists
	if r == nil {
		return false
	}
	want := [4]float64{r.Em, r.Thermal, r.Kinetic, r.Explosive}
	pool := 0.0
	sum := 0.0
	for i := 0; i < 4; i++ {
		if math.IsNaN(want[i]) || want[i] < 0 || want[i] > 1 {
			return false
		}
		pool += 1 - mod.GetFinal(res[i], 1)
		sum += want[i]
	}
	if math.Abs(sum-pool) > reactiveManualTolerance {
		return false
	}
	for i := 0; i < 4; i++ {
		ctx.Ship.AddAffliction(res[i], aff("module", mod.ID, types.OpPreMul, 1-want[i], defGroup(res[i])), 0)
	}
	mod.Reactive = &types.ReactiveHardenerState{Em: want[0], Thermal: want[1], Kinetic: want[2], Explosive: want[3], Manual: true}
	return true
}

// ReactiveHardenerResult: resistenze con cui resta un hardener reattivo (nil se il modulo non lo e'):
// quelle applicate da ApplyLegacyRAH o, se non ha adattato, le sue (come il modulo di pyfa).
func ReactiveHardenerResult(mod *ItemState) *types.ReactiveHardenerState {
	for i := range reactiveHardenerLayers {
		if !mod.EffectIDs.Has(reactiveHardenerLayers[i].effectID) {
			continue
		}
		if mod.Reactive != nil {
			r := *mod.Reactive
			return &r
		}
		res := reactiveHardenerLayers[i].resonances
		return &types.ReactiveHardenerState{
			Em: 1 - mod.GetFinal(res[0], 1), Thermal: 1 - mod.GetFinal(res[1], 1),
			Kinetic: 1 - mod.GetFinal(res[2], 1), Explosive: 1 - mod.GetFinal(res[3], 1),
		}
	}
	return nil
}
