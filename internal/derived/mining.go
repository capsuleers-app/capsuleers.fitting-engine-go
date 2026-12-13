// Porting letterale di src/derived/mining.ts: resa mineraria (m³/s) di moduli e droni, come pyfa
// Module.__calculateMining / Drone.__calculateMining e Fit.calculatemining (vista "Mining Yield",
// gui/builtinStatsViews/miningyieldViewFull.py). Minerale, gas e ghiaccio passano tutti da miningAmount:
// pyfa non li separa. Ciclo dei moduli con factorReload spento (default di pyfa).
package derived

import (
	"math"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/engine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

const (
	attrMiningAmount                 = 77
	attrMiningWastedVolumeMultiplier = 3153
	attrMiningWasteProbability       = 3154
	attrMiningCritChance             = 5967
	attrMiningCritBonusYield         = 5969
)

// miningDrain: yield + scarto atteso, yps · (1 + clamp(probabilita'/100, 0, 1) · moltiplicatore).
func miningDrain(it *engine.ItemState, ds *types.FittingDataset, yps float64) float64 {
	wasteChance := attrOr(it, ds, attrMiningWasteProbability)
	wasteMult := attrOr(it, ds, attrMiningWastedVolumeMultiplier)
	return yps * (1 + float64(math.Max(0, math.Min(1, wasteChance/100))*wasteMult))
}

// ModuleMining: resa (yield) e consumo dell'asteroide (drain) al secondo del modulo; 0 se non e' attivo o
// non estrae. Il critico si aggiunge alla resa dopo il calcolo del drain, come in pyfa.
func ModuleMining(m *engine.ItemState, ds *types.FittingDataset) (yield, drain float64) {
	if m.State != types.StateActive && m.State != types.StateOverload {
		return 0, 0
	}
	yps := 0.0
	if amount := attrOr(m, ds, attrMiningAmount); amount != 0 {
		if avgMs := moduleAverageCycleMs(m, ds); avgMs != 0 {
			yps = amount / (avgMs / 1000)
		}
	}
	drain = miningDrain(m, ds, yps)
	critChance := attrOr(m, ds, attrMiningCritChance)
	critBonus := attrOr(m, ds, attrMiningCritBonusYield)
	yps = yps + float64(yps*critChance*critBonus)
	return yps, drain
}

// DroneMining: resa e drain al secondo dello stack. pyfa vuole almeno un drone attivo ma moltiplica per
// TUTTI i droni dello stack (Drone.amount), senza critico.
func DroneMining(d *engine.ItemState, ds *types.FittingDataset, countTotal, countActive float64) (yield, drain float64) {
	if countActive <= 0 || !d.HasAttr(attrMiningAmount) {
		return 0, 0
	}
	yps := 0.0
	if cycleMs := droneCycleMs(d, ds); cycleMs != 0 {
		yps = attrOr(d, ds, attrMiningAmount) * countTotal / (cycleMs / 1000)
	}
	return yps, miningDrain(d, ds, yps)
}

// MiningTotals e' Fit.calculatemining: moduli e droni, e i totali.
func MiningTotals(ctx *engine.FitContext, fit *types.Fit) types.MiningStats {
	var out types.MiningStats
	for _, m := range ctx.Modules {
		y, d := ModuleMining(m, ctx.Dataset)
		out.MinerYield += y
		out.MinerDrain += d
	}
	for _, dr := range ctx.Drones {
		total, active := droneCounts(fit, dr.ID)
		y, d := DroneMining(dr, ctx.Dataset, total, active)
		out.DroneYield += y
		out.DroneDrain += d
	}
	out.TotalYield = out.DroneYield + out.MinerYield
	out.TotalDrain = out.DroneDrain + out.MinerDrain
	return out
}

// droneCounts: droni totali e attivi dello stack del fit (0 se lo stack non c'e').
func droneCounts(fit *types.Fit, id string) (total, active float64) {
	for i := range fit.Drones {
		if fit.Drones[i].ID == id {
			return fit.Drones[i].CountTotal, fit.Drones[i].CountActive
		}
	}
	return 0, 0
}
