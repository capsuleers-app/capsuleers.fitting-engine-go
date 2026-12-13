// Porting letterale di src/derived/heat.ts: tempo stimato al burnout dei moduli surriscaldati, la colonna
// "Heat" di pyfa (classe Thermodynamics di gui/builtinViewColumns/heat.py, codice GUI che l'oracolo esegue
// dal file di pyfa: parita' vera). Probabilita' di danno per ciclo dal calore del rack (somma degli
// heatAbsorbtionRateModifier surriscaldati x heatGenerationMultiplier della nave), attenuata con la distanza
// in slot dagli altri moduli surriscaldati dello stesso rack (heatAttenuationLow/Med/Hi) e scalata dagli
// slot occupati; tolleranza = ceil(hp / heatDamage) colpi; cicli attesi = floor(E). Secondi = cicli x
// (duration o speed), come la cella della GUI. Dove heat.py solleva un'eccezione (heatDamage 0, probabilita'
// finale 0, nessun ciclo nei 600 s) o non termina (ciclo 0) il risultato e' nil.
package derived

import (
	"math"
	"sort"
	"strconv"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/engine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

const (
	attrHp                         = 9
	attrSpeed                      = 51
	attrDuration                   = 73
	attrLowSlots                   = 12
	attrMedSlots                   = 13
	attrHiSlots                    = 14
	attrRigSlots                   = 1137
	attrHeatAbsorbtionRateModifier = 1180
	attrHeatDamage                 = 1211
	attrHeatGenerationMultiplier   = 1224
	attrHeatAttenuationHi          = 1259
	attrHeatAttenuationMed         = 1261
	attrHeatAttenuationLow         = 1262
	heatSimTime                    = 600
	overloadEffectCategory         = 5
)

// HeatBurnout: stima per un modulo surriscaldato.
type HeatBurnout struct {
	Cycles  float64
	Seconds float64
}

type heatModule struct {
	item       *engine.ItemState
	rack       int // FittingSlot di pyfa: 1 LO, 2 MED, 3 HI
	position   float64
	overheated bool
}

// heatAttrOr: getModifiedItemAttr di pyfa per un attributo assente = default dell'SDE (1 per
// heatGenerationMultiplier e heatAttenuation*, che il bundle non descrive).
func heatAttrOr(it *engine.ItemState, ds *types.FittingDataset, id int, sdeDefault float64) float64 {
	def := sdeDefault
	if ds != nil {
		if a, ok := ds.Attributes.Get(id); ok {
			def = a.DefaultValue
		}
	}
	return it.GetFinal(id, def)
}

func rackOf(slot types.SlotType) int {
	switch slot {
	case types.SlotLO:
		return 1
	case types.SlotMED:
		return 2
	case types.SlotHI:
		return 3
	}
	return 0
}

// canOverheat: pyfa porta a OVERHEATED solo i moduli con un effetto di surriscaldamento (categoria 5).
func canOverheat(m *engine.ItemState, ds *types.FittingDataset) bool {
	for i := 0; i < m.EffectIDs.Len(); i++ {
		if eff, ok := ds.Effects.Get(m.EffectIDs.At(i)); ok && eff.EffectCategoryID == overloadEffectCategory {
			return true
		}
	}
	return false
}

// pyFormat5: f"{p:.5f}" di Python.
func pyFormat5(p float64) string { return strconv.FormatFloat(p, 'f', 5, 64) }

// ComputeHeat restituisce la stima per ogni modulo surriscaldato (chiave = id del modulo); i moduli senza
// stima non ci sono.
func ComputeHeat(ctx *engine.FitContext, fit *types.Fit, ds *types.FittingDataset) map[string]HeatBurnout {
	out := map[string]HeatBurnout{}
	positions := map[string]float64{}
	for i := range fit.Modules {
		positions[fit.Modules[i].ID] = fit.Modules[i].Position
	}
	// fit.modules di pyfa: i rack in ordine di posizione (gli slot vuoti sono posizioni anche li').
	var mods []heatModule
	anyOverheated := false
	for _, m := range ctx.Modules {
		slot, _ := m.SlotType()
		hm := heatModule{item: m, rack: rackOf(slot), position: positions[m.ID]}
		hm.overheated = hm.rack != 0 && m.State == types.StateOverload && canOverheat(m, ds)
		anyOverheated = anyOverheated || hm.overheated
		mods = append(mods, hm)
	}
	if !anyOverheated {
		return out
	}
	sort.SliceStable(mods, func(i, j int) bool { return mods[i].position < mods[j].position })

	ship := ctx.Ship
	hgm := heatAttrOr(ship, ds, attrHeatGenerationMultiplier, 1)
	var harm [4]float64
	for _, hm := range mods {
		if hm.overheated {
			harm[hm.rack] += heatAttrOr(hm.item, ds, attrHeatAbsorbtionRateModifier, 0)
		}
	}
	// calcSlotFactor: slot occupati (non offline) su slot totali piu' i rig.
	slots := ship.GetFinal(attrHiSlots, 0) + ship.GetFinal(attrMedSlots, 0) + ship.GetFinal(attrLowSlots, 0)
	var used [4]float64
	offline := 0.0
	for _, hm := range mods {
		if hm.rack == 0 {
			continue
		}
		used[hm.rack]++
		if hm.item.State == types.StateOffline {
			offline++
		}
	}
	empty := math.Trunc(ship.GetFinal(attrHiSlots, 0)-used[3]) + math.Trunc(ship.GetFinal(attrMedSlots, 0)-used[2]) +
		math.Trunc(ship.GetFinal(attrLowSlots, 0)-used[1])
	rigSlots := ship.GetFinal(attrRigSlots, 0)
	slotFactor := (slots - empty - offline) / (slots + rigSlots)
	attKeys := [4]int{0, attrHeatAttenuationLow, attrHeatAttenuationMed, attrHeatAttenuationHi}

	damageProbability := func(mod heatModule, t float64) float64 {
		att := heatAttrOr(ship, ds, attKeys[mod.rack], 1)
		rackHeat := 1 - math.Pow(math.E, -t*hgm*harm[mod.rack])
		p := 1.0
		for _, m := range mods {
			if m.item == mod.item || m.rack != mod.rack || !m.overheated {
				continue
			}
			pos := math.Abs(m.position - mod.position)
			p *= 1 - float64(float64(math.Pow(att, pos)*slotFactor)*rackHeat)
		}
		selfProb := slotFactor * rackHeat
		if p == 1 {
			return selfProb
		}
		return 1 - float64(p*(1-selfProb))
	}

	burnCycles := func(mod heatModule) (float64, bool) {
		speed := mod.item.GetFinal(attrSpeed, 0)
		duration := mod.item.GetFinal(attrDuration, 0)
		inc := duration / 1000
		if speed != 0 {
			inc = speed / 1000
		}
		if !(inc > 0) {
			return 0, false // heat.py non termina
		}
		t := inc
		var fp []float64
		lastp := 0.0
		for t < heatSimTime {
			p := damageProbability(mod, t)
			fp = append(fp, p)
			if pyFormat5(p) == pyFormat5(lastp) {
				break
			}
			t += inc
			lastp = p
		}
		heatDamage := mod.item.GetFinal(attrHeatDamage, 0)
		if heatDamage == 0 {
			return 0, false
		}
		n := int(math.Ceil(mod.item.GetFinal(attrHp, 0) / heatDamage))
		if len(fp) == 0 {
			if n > 0 {
				return 0, false // fp[t] con t ancora il tempo: TypeError in heat.py
			}
			return 0, true
		}
		a := make([]float64, n+1)
		a[0] = 1
		last := n - 1 // a[n - 1] di Python: con n = 0 e' a[-1], l'ultimo
		if last < 0 {
			last += len(a)
		}
		e := 0.0
		for i, f := range fp {
			e += float64(float64(float64(i+1)*f) * a[last])
			for k := n - 1; k > 0; k-- {
				a[k] = float64((1-f)*a[k]) + float64(f*a[k-1])
			}
			a[0] = (1 - f) * a[0]
		}
		tl := len(fp) - 1
		if n > 0 && fp[tl] == 0 {
			return 0, false
		}
		for k := 0; k < n; k++ {
			e += float64((float64(tl+1) + float64(float64(n-k)*(1/fp[tl]))) * a[k])
		}
		if math.IsNaN(e) || math.IsInf(e, 0) {
			return 0, false
		}
		return math.Floor(e), true
	}

	for _, hm := range mods {
		if !hm.overheated {
			continue
		}
		cycles, ok := burnCycles(hm)
		if !ok {
			continue
		}
		cycle := hm.item.GetFinal(attrDuration, 0) / 1000
		if cycle == 0 {
			cycle = hm.item.GetFinal(attrSpeed, 0) / 1000
		}
		out[hm.item.ID] = HeatBurnout{Cycles: cycles, Seconds: cycles * cycle}
	}
	return out
}
