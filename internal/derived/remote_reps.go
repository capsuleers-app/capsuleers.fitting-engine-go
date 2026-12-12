// Porting letterale di src/derived/remoteReps.ts: riparazioni remote IN USCITA (scudo/armatura/scafo
// e capacitore trasferito, HP/s e GJ/s) dei moduli e dei droni del fit, come pyfa
// Module.getRepAmountParameters/getRemoteReps, Drone.getRepAmountParameters/getRemoteReps e
// Fit.getRemoteReps (vista "Remote Reps" di gui/builtinStatsViews/outgoingViewFull.py). Ciclo con
// factorReload spento (default di pyfa): attivazione + moduleReactivationDelay.
package derived

import (
	"math"
	"strconv"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/engine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

const (
	attrShieldBonus                   = 68
	attrStructureDamageAmount         = 83
	attrArmorDamageAmount             = 84
	attrPowerTransferAmount           = 90
	attrChargedArmorDamageMultiplier  = 1886
	attrRepairMultiplierBonusPerCycle = 2796
	attrRepairMultiplierBonusMax      = 2797
)

// remoteRepGroupLayer: i gruppi che pyfa riconosce come riparatori remoti (remoteModuleGroups, per nome
// di gruppo) e lo strato che riparano.
func remoteRepGroupLayer(groupID int) string {
	switch groupID {
	case 325, 1698, 2018: // Remote / Ancillary Remote / Mutadaptive Remote Armor Repairer
		return "ARMOR"
	case 585: // Remote Hull Repairer
		return "HULL"
	case 41, 1697: // Remote / Ancillary Remote Shield Booster
		return "SHIELD"
	case 67: // Remote Capacitor Transmitter
		return "CAPACITOR"
	}
	return ""
}

const ancillaryRemoteArmorRepairerGroup = 1698

// rawCycleAttrs: Module.rawCycleTime di pyfa = il massimo di questi attributi.
var rawCycleAttrs = [7]int{51, 73, 3115, 2399, 2400, 2398, 2397}

// attrOr: getModifiedItemAttr di pyfa, che per un attributo assente ripiega sul default dell'SDE.
func attrOr(it *engine.ItemState, ds *types.FittingDataset, id int) float64 {
	def := 0.0
	if ds != nil {
		if a, ok := ds.Attributes.Get(id); ok {
			def = a.DefaultValue
		}
	}
	return it.GetFinal(id, def)
}

// moduleRawCycleMs e' Module.rawCycleTime.
func moduleRawCycleMs(m *engine.ItemState, ds *types.FittingDataset) float64 {
	speed := 0.0
	for _, a := range rawCycleAttrs {
		speed = math.Max(speed, attrOr(m, ds, a))
	}
	return speed
}

// moduleAverageCycleMs e' Module.getCycleParameters(factorReload=False).averageTime: attivazione +
// moduleReactivationDelay; 0 se il modulo non cicla (pyfa: None).
func moduleAverageCycleMs(m *engine.ItemState, ds *types.FittingDataset) float64 {
	active := moduleRawCycleMs(m, ds)
	if active == 0 {
		return 0
	}
	return active + attrOr(m, ds, attrReactivationMs)
}

// floatUnerr e' eos.utils.float.floatUnerr: arrotonda l'errore di rappresentazione tenendo 7 cifre
// significative (round di Python: strconv 'f' arrotonda il valore binario esatto allo stesso modo).
func floatUnerr(v float64) float64 {
	if v == 0 || math.IsInf(v, 1) {
		return v
	}
	digits := 7 - int(math.Ceil(math.Log10(math.Abs(v))))
	if digits < 0 {
		p := math.Pow(10, float64(-digits))
		return math.Round(v/p) * p
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', digits, 64), 64)
	return r
}

// SpoolupScale e' calculateSpoolup(max, step, _, SPOOL_SCALE, spool)[0] di eos/utils/spoolSupport.py: il
// bonus si accumula a gradini interi di ciclo, quindi a meta' scala vale ceil(max*x/step)*step.
func SpoolupScale(maxValue, stepValue, spool float64) float64 {
	if maxValue == 0 || stepValue == 0 {
		return 0
	}
	cycles := math.Ceil(floatUnerr(float64(maxValue*spool) / stepValue))
	return math.Min(maxValue, cycles*stepValue)
}

// clampSpool porta lo spool in [0, 1], come gli altri gestori di spool dell'engine.
func clampSpool(spool float64) float64 { return math.Max(0, math.Min(1, spool)) }

// ModuleRemoteReps: riparazione remota al secondo del modulo allo spool dato (0..1); nil se il modulo non
// e' un riparatore remoto, zero se non e' attivo.
func ModuleRemoteReps(m *engine.ItemState, ds *types.FittingDataset, spool float64) *types.RemoteRepRates {
	layer := remoteRepGroupLayer(m.GroupID)
	if layer == "" {
		return nil
	}
	out := &types.RemoteRepRates{}
	if m.State != types.StateActive && m.State != types.StateOverload {
		return out
	}
	avgMs := moduleAverageCycleMs(m, ds)
	if avgMs == 0 {
		return out
	}
	amount := 0.0
	switch layer {
	case "HULL":
		amount = attrOr(m, ds, attrStructureDamageAmount)
	case "ARMOR":
		mult := 1.0
		if m.GroupID == ancillaryRemoteArmorRepairerGroup && m.Charge != nil {
			mult = attrOr(m, ds, attrChargedArmorDamageMultiplier)
		}
		amount = attrOr(m, ds, attrArmorDamageAmount) * mult
	case "SHIELD":
		amount = attrOr(m, ds, attrShieldBonus)
	case "CAPACITOR":
		amount = attrOr(m, ds, attrPowerTransferAmount)
	}
	boost := SpoolupScale(attrOr(m, ds, attrRepairMultiplierBonusMax), attrOr(m, ds, attrRepairMultiplierBonusPerCycle), clampSpool(spool))
	perSecond := amount * (1 + boost) / (avgMs / 1000)
	switch layer {
	case "HULL":
		out.Hull = perSecond
	case "ARMOR":
		out.Armor = perSecond
	case "SHIELD":
		out.Shield = perSecond
	case "CAPACITOR":
		out.Capacitor = perSecond
	}
	return out
}

// droneCycleMs e' Drone.cycleTime senza munizioni: il primo non nullo fra speed, duration e
// durationHighisGood.
func droneCycleMs(d *engine.ItemState, ds *types.FittingDataset) float64 {
	for _, a := range [3]int{51, 73, 3115} {
		if v := attrOr(d, ds, a); v != 0 {
			return math.Max(v, 0)
		}
	}
	return 0
}

// DroneRemoteReps: riparazione remota al secondo dello stack (pyfa: per drone attivo); nil se il drone
// non ripara.
func DroneRemoteReps(d *engine.ItemState, ds *types.FittingDataset, countActive float64) *types.RemoteRepRates {
	shield := attrOr(d, ds, attrShieldBonus)
	armor := attrOr(d, ds, attrArmorDamageAmount)
	hull := attrOr(d, ds, attrStructureDamageAmount)
	if shield == 0 && armor == 0 && hull == 0 {
		return nil
	}
	out := &types.RemoteRepRates{}
	cycleMs := droneCycleMs(d, ds)
	if countActive <= 0 || cycleMs == 0 {
		return out
	}
	cycleSeconds := cycleMs / 1000
	out.Shield = shield * countActive / cycleSeconds
	out.Armor = armor * countActive / cycleSeconds
	out.Hull = hull * countActive / cycleSeconds
	return out
}

// RemoteRepsTotals e' Fit.getRemoteReps sommato sui moduli e sui droni, allo spool corrente, a 0 e a 1
// (la vista pyfa mostra lo spool corrente e, nel tooltip, il pre/full spool).
func RemoteRepsTotals(ctx *engine.FitContext, fit *types.Fit, spool float64) types.OutgoingRemoteReps {
	var out types.OutgoingRemoteReps
	for _, m := range ctx.Modules {
		if r := ModuleRemoteReps(m, ctx.Dataset, spool); r != nil {
			out.Shield += r.Shield
			out.Armor += r.Armor
			out.Hull += r.Hull
			out.Capacitor += r.Capacitor
		}
		if r := ModuleRemoteReps(m, ctx.Dataset, 0); r != nil {
			out.ArmorPreSpool += r.Armor
		}
		if r := ModuleRemoteReps(m, ctx.Dataset, 1); r != nil {
			out.ArmorFullSpool += r.Armor
		}
	}
	for _, d := range ctx.Drones {
		if r := DroneRemoteReps(d, ctx.Dataset, droneCountActive(fit, d.ID)); r != nil {
			out.Shield += r.Shield
			out.Armor += r.Armor
			out.Hull += r.Hull
			out.ArmorPreSpool += r.Armor
			out.ArmorFullSpool += r.Armor
		}
	}
	return out
}

// droneCountActive: droni attivi dello stack del fit (0 se lo stack non c'e').
func droneCountActive(fit *types.Fit, id string) float64 {
	for i := range fit.Drones {
		if fit.Drones[i].ID == id {
			return fit.Drones[i].CountActive
		}
	}
	return 0
}

// pyfaGlobalDefaultSpool: eos.config.settings['globalDefaultSpoolupPercentage'] di pyfa, lo spool con cui
// l'handler 7166 (Mutadaptive proiettata) riempie fit._armorRr.
const pyfaGlobalDefaultSpool = 1.0

// appliedRr e' Fit.__getAppliedRr di pyfa: rendimenti decrescenti delle riparazioni remote ricevute (il peso
// usa il ciclo troncato al secondo intero, il valore il ciclo vero).
func appliedRr(list [][2]float64) float64 {
	totalRaw := 0.0
	for _, e := range list {
		totalRaw += e[0] / math.Trunc(e[1])
	}
	const rrAddition, rrMultiplier = 7000.0, 20.0
	applied := 0.0
	for _, e := range list {
		amount, cycle := e[0], e[1]
		rrps := amount / math.Trunc(cycle)
		modifiedRrps := rrAddition + float64(rrps*rrMultiplier)
		x := (rrps+modifiedRrps)/(totalRaw+modifiedRrps) - 1
		rrpsMult := 1 - float64(x*x)
		applied += float64(rrpsMult*amount) / cycle
	}
	return applied
}

// IncomingRemoteRepsTotals: derived.incomingReps dalle voci raccolte al passo di proiezione (pyfa
// _getAppliedShieldRr/_getAppliedArmorRr/_getAppliedHullRr e le due armature a spool 0 e 1).
func IncomingRemoteRepsTotals(entries []engine.IncomingRep) types.IncomingRemoteReps {
	var shield, armor, armorPre, armorFull, hull [][2]float64
	for _, e := range entries {
		switch e.Layer {
		case "SHIELD":
			shield = append(shield, [2]float64{e.Amount, e.CycleSec})
		case "HULL":
			hull = append(hull, [2]float64{e.Amount, e.CycleSec})
		case "ARMOR":
			if !e.Mutadapt {
				armor = append(armor, [2]float64{e.Amount, e.CycleSec})
				armorPre = append(armorPre, [2]float64{e.Amount, e.CycleSec})
				armorFull = append(armorFull, [2]float64{e.Amount, e.CycleSec})
				continue
			}
			at := func(spool float64) [2]float64 {
				return [2]float64{e.Amount * (1 + SpoolupScale(e.SpoolMax, e.SpoolStep, spool)), e.CycleSec}
			}
			armor = append(armor, at(pyfaGlobalDefaultSpool))
			armorPre = append(armorPre, at(0))
			armorFull = append(armorFull, at(1))
		}
	}
	return types.IncomingRemoteReps{Shield: appliedRr(shield), Armor: appliedRr(armor), Hull: appliedRr(hull),
		ArmorPreSpool: appliedRr(armorPre), ArmorFullSpool: appliedRr(armorFull)}
}
