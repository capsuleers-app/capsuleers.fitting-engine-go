// Porting letterale di src/capWarfare.ts: guerra del capacitore proiettata nella simulazione del cap del
// bersaglio, come Fit.addDrain di pyfa (eos/saveddata/fit.py) chiamato dagli handler 'projected' di
// eos/effects.py: 101 (bombe Void), 6184 (cap transmitter), 6187/6216/6477 (neut, neut di struttura,
// burst projector), 6197 (nos), 6434 (abilita' neut dei fighter), 6691 (droni neut EV).
package engine

import (
	"math"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/jsmath"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// IncomingCapDrain e' una voce di Fit.__extraDrains di pyfa: ciclo in ms e GJ per ciclo (negativo =
// iniezione). Entra nel capSim come modulo non-injector, sfalsato, senza ricarica.
type IncomingCapDrain struct {
	CycleMs float64
	CapNeed float64
}

const (
	attrEnergyWarfareResistance    = 2045
	attrRemoteCapacitorImpedance   = 6463
	attrNeutSignatureResolution    = 2451
	attrNeutRangeOptimal           = 98
	attrNeutDuration               = 942
	attrFighterNeutOptimal         = 2209
	attrFighterNeutFalloff         = 2210
	attrFighterSquadronMaxSize     = 2215
	attrModuleReactivationDelay    = 669
	attrSpeedMs                    = 51
	groupMissileLauncherBomb       = 862
	effectUseMissiles              = 101
	effectRemoteCapTransmitter     = 6184
	effectEnergyNeutralizerFalloff = 6187
	effectEnergyNosferatuFalloff   = 6197
	effectStructureNeutralizer     = 6216
	effectFighterEnergyNeutralizer = 6434
	effectDoomsdayAOENeut          = 6477
	effectEntityEnergyNeutralizer  = 6691
	effectMicrowarpdriveSigBloom   = 6730
	effectAfterburnerSpeedBoost    = 6731
)

// capWarfareResistance e' ModifiedAttributeDict.getResistance: l'attributo di resistenza del bersaglio
// (resistanceAttributeID dell'effetto, per 6477 il remoteResistanceID del modulo = 2045), `resist or 1`.
func capWarfareResistance(ctx *FitContext, attrID int) float64 {
	resist := ctx.Ship.GetFinal(attrID, 1)
	if resist == 0 {
		return 1
	}
	return resist
}

// FighterSquadronAmount e' Fighter.amount di pyfa: int(count), e da fighterSquadronMaxSize in su la
// dimensione massima (modificata) dello squadrone (come derived.FighterSquadronSize).
func FighterSquadronAmount(fighter *ItemState, count float64) float64 {
	amount := math.Trunc(count)
	maxSize := fighter.GetFinal(attrFighterSquadronMaxSize, 0)
	if maxSize > 0 && amount >= maxSize {
		amount = math.Trunc(maxSize)
	}
	return amount
}

// signatureBeforeLateEffects: la signature del bersaglio come la legge un handler di runTime 'normal' di un
// modulo proiettato singolo. pyfa esegue i projectedModules nello stesso ciclo dei runTime del fit, dopo i
// moduli locali: a 'normal' l'MWD (6730, runTime 'late') non ha ancora gonfiato la signature. Gli altri
// effetti 'late' sulla signature di pyfa sono dei fighter (6439, 6441), non della nave.
func signatureBeforeLateEffects(ctx *FitContext) float64 {
	var propMods []string
	for _, m := range ctx.Modules {
		if m.EffectIDs.Has(effectMicrowarpdriveSigBloom) || m.EffectIDs.Has(effectAfterburnerSpeedBoost) {
			propMods = append(propMods, m.ID)
		}
	}
	return ctx.Ship.GetFinalExcluding(attrSignatureRadius, func(a types.ModifierAffliction) bool {
		if a.SourceKind != "module" {
			return false
		}
		for _, id := range propMods {
			if id == a.SourceID {
				return true
			}
		}
		return false
	}, 0)
}

// CollectIncomingCapDrains: le voci di Fit.addDrain che la sorgente proiettata attiva aggiunge al fit.
// single = modulo della lista Projected (gli handler di runTime 'normal' leggono la signature prima
// dell'MWD); squadron = Fighter.amount per i fighter (0 per gli altri).
func CollectIncomingCapDrains(src *ItemState, distance *float64, ctx *FitContext, single bool, squadron float64) []IncomingCapDrain {
	var out []IncomingCapDrain
	// Fit.addDrain: riduzione per signature (formula delle bombe, CCP Larrikin) e voce solo se capNeed != 0.
	addDrain := func(cycleMs, capNeed float64, lateRunTime bool) {
		res := src.GetFinal(attrNeutSignatureResolution, 0)
		if res != 0 {
			sig := ctx.Ship.GetFinal(attrSignatureRadius, 0)
			if single && !lateRunTime {
				sig = signatureBeforeLateEffects(ctx)
			}
			capNeed = capNeed * jsmath.Min(1, sig/res)
		}
		if capNeed != 0 {
			out = append(out, IncomingCapDrain{CycleMs: cycleMs, CapNeed: capNeed})
		}
	}
	rangeFactor := func(optimalAttr, falloffAttr int) float64 {
		return CalculateProjectionRangeFactor(src.GetFinal(optimalAttr, 0), src.GetFinal(falloffAttr, 0), distance)
	}
	projDistance := 0.0
	if distance != nil {
		projDistance = *distance
	}

	// Effect101 (useMissiles): bombe Void dal Bomb Launcher (le Lockbreaker sono ECM, non cap).
	if src.EffectIDs.Has(effectUseMissiles) && src.Type != nil && src.Type.GroupID == groupMissileLauncherBomb && src.Charge != nil {
		reactivation := src.GetFinal(attrModuleReactivationDelay, 0)
		speed := src.GetFinal(attrSpeedMs, 0)
		neut := src.Charge.GetFinal(attrNeutAmount, 0)
		if reactivation != 0 && neut != 0 && speed != 0 {
			addDrain(speed+reactivation, neut, false)
		}
	}
	// Effect6184 (runTime late): niente caduta, taglio netto a maxRange; bersaglio con disallowAssistance escluso.
	if src.EffectIDs.Has(effectRemoteCapTransmitter) && ctx.Ship.GetFinal(attrDisallowAssistance, 0) == 0 &&
		!(src.GetFinal(attrRangeOptimal, 0) < projDistance) {
		amount := src.GetFinal(attrPowerTransferAmount, 0) * capWarfareResistance(ctx, attrRemoteCapacitorImpedance)
		addDrain(src.GetFinal(attrDurationMs, 0), -amount, true)
	}
	// Effect6187 / Effect6216: neut con caduta di portata.
	for _, eid := range []int{effectEnergyNeutralizerFalloff, effectStructureNeutralizer} {
		if src.EffectIDs.Has(eid) {
			amount := src.GetFinal(attrNeutAmount, 0) * rangeFactor(attrRangeOptimal, attrRangeFalloff)
			amount *= capWarfareResistance(ctx, attrEnergyWarfareResistance)
			addDrain(src.GetFinal(attrDurationMs, 0), amount, false)
		}
	}
	// Effect6197 (runTime late): nos, resistenza prima della caduta come pyfa.
	if src.EffectIDs.Has(effectEnergyNosferatuFalloff) {
		amount := src.GetFinal(attrPowerTransferAmount, 0) * capWarfareResistance(ctx, attrEnergyWarfareResistance)
		amount *= rangeFactor(attrRangeOptimal, attrRangeFalloff)
		addDrain(src.GetFinal(attrDurationMs, 0), amount, true)
	}
	// Effect6434: abilita' neut dello squadrone (grouped: una volta, x Fighter.amount).
	if src.EffectIDs.Has(effectFighterEnergyNeutralizer) {
		amount := src.GetFinal(attrFighterNeutAmount, 0) * squadron
		amount *= rangeFactor(attrFighterNeutOptimal, attrFighterNeutFalloff)
		amount *= capWarfareResistance(ctx, attrEnergyWarfareResistance)
		addDrain(src.GetFinal(attrFighterNeutDuration, 0), amount, false)
	}
	// Effect6477: Energy Neutralization Burst Projector, senza portata.
	if src.EffectIDs.Has(effectDoomsdayAOENeut) {
		amount := src.GetFinal(attrNeutAmount, 0) * capWarfareResistance(ctx, attrEnergyWarfareResistance)
		addDrain(src.GetFinal(attrDurationMs, 0), amount, false)
	}
	// Effect6691: droni neut EV, niente se l'optimal e' sotto la distanza (per i droni sempre 0).
	if src.EffectIDs.Has(effectEntityEnergyNeutralizer) && !(src.GetFinal(attrNeutRangeOptimal, 0) < projDistance) {
		amount := src.GetFinal(attrNeutAmount, 0) * capWarfareResistance(ctx, attrEnergyWarfareResistance)
		addDrain(src.GetFinal(attrNeutDuration, 0), amount, false)
	}
	return out
}

// CapWarfareFromDrains: il rapporto di guerra del capacitore (GJ/s, iniezione negativa) dalle voci gia'
// raccolte, cosi' derived.projected e la simulazione usano lo stesso numero.
func CapWarfareFromDrains(drains []IncomingCapDrain) float64 {
	per := 0.0
	for _, d := range drains {
		if d.CycleMs > 0 {
			per += d.CapNeed / (d.CycleMs / 1000)
		}
	}
	return per
}
