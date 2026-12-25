// Porting letterale di src/modifierEngine.ts: dispatcher generico `modifierInfo`, scaling delle
// skill, gruppi di stacking, applySkills, gestori legacy (applyLegacy*), proiezioni, command buff.
// Le tabelle numeriche di primo livello stanno in modifier_engine_tables.go (generato una volta
// dal TS; da allora ogni modifica va fatta in entrambi i repo).
package engine

import (
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/gen"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/jsmath"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/omap"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

var (
	_ = fmt.Sprintf
	_ = math.Abs
	_ = sort.Ints
	_ = jsmath.Round
	_ = omap.New[int, int]
)

// noPenaltyKind: tipi di sorgente i cui modificatori NON subiscono penalita' di stacking, qualunque
// cosa dica l'effetto (NO_PENALTY_KINDS: la regola di contesto di pyfa e nient'altro).
func noPenaltyKind(k ItemKind) bool {
	return k == "skill" || k == KindCharacter || k == KindImplant || k == KindBooster
}

// percentUnitIDs: unita' dogma che marcano l'attributo come "percentuale" (PERCENT_UNIT_IDS).
var percentUnitIDs = newIntSet([]int{105, 109, 111, 121, 124, 127})

// scaleForPipeline: PostPercent e' sempre un numero percentuale grezzo (5 -> +5%), il resto passa invariato.
func scaleForPipeline(rawValue float64, _unitID *int, op types.ModifierOperation) float64 {
	if op == types.OpPostPercent {
		return rawValue / 100
	}
	return rawValue
}

// ApplyPass: quale meta' di un'applicazione a due passaggi sta facendo la chiamata.
type ApplyPass string

const (
	PassAll      ApplyPass = "all"
	PassPeer     ApplyPass = "peer"
	PassOutgoing ApplyPass = "outgoing"
	PassEarliest ApplyPass = "earliest"
	// PassProjected: item di un fit proiettato gia' calcolato: SOLO i modificatori verso il bersaglio
	// (domain targetID), come pyfa che sotto forceProjected esegue solo gli effetti 'projected' (niente
	// effetti propri, di overheat ne' della carica, gia' entrati nel calcolo del fit sorgente).
	PassProjected ApplyPass = "projected"
)

// isPeerModifier: i target del modificatore includono un impianto o un booster?
func isPeerModifier(source *ItemState, mi *types.SdeModifierInfo, ctx *FitContext, effectID int) bool {
	eid := effectID
	for _, t := range ctx.TargetsForModifier(mi, source, &eid) {
		if t.Kind == KindImplant || t.Kind == KindBooster {
			return true
		}
	}
	return false
}

type effectMod struct {
	effect *types.SdeEffect
	mi     *types.SdeModifierInfo
}

// ApplySourceItem applica ogni modificatore di ogni effetto di un item sorgente, filtrando per lo
// stato corrente. Prima i modificatori SELF (domain itemID), poi gli OUTGOING.
func ApplySourceItem(source *ItemState, ctx *FitContext, dataset *types.FittingDataset, pass ApplyPass) {
	isLocalModule := source.Kind == KindModule
	var selfMods, outMods []effectMod
	for _, eid := range source.EffectIDs.Values() {
		// Effetti rivendicati da gestori hardcoded: non vanno riapplicati qui.
		if LegacyHandledEffectIds.Has(eid) {
			continue
		}
		// `earliest` applica SOLO gli effetti a runTime earliest; gli altri passaggi li lasciano a lui.
		if (pass == PassEarliest) != RuntimeEarliestEffectIds.Has(eid) {
			continue
		}
		// Bonus scalati sul security status del pilota: il pilota di default ha sec status 0 -> no-op.
		if SecStatusScaledEffectIds.Has(eid) {
			continue
		}
		// Parita' pyfa: uno scram/disruptor proiettato ferma gli effetti 6441 e 6442 sul bersaglio.
		if isLocalModule && pass != PassProjected && ctx.StoppedLocalEffectIDs.Has(eid) {
			continue
		}
		// I drawback di un booster sono opt-in (default spenti).
		if source.Kind == KindBooster && IsBoosterSideEffectID(eid) && !source.ActiveSideEffects.Has(eid) {
			continue
		}
		effect, ok := dataset.Effects.Get(eid)
		if !ok {
			continue
		}
		if !source.AppliesAtState(effect) {
			continue
		}
		for i := range effect.ModifierInfo {
			mi := &effect.ModifierInfo[i]
			if pass == PassProjected && mi.Domain != "targetID" && mi.Domain != "target" {
				continue
			}
			if pass == PassPeer || pass == PassOutgoing {
				peer := isPeerModifier(source, mi, ctx, effect.ID)
				if pass == PassPeer {
					if !peer {
						continue
					}
				} else if peer {
					continue
				}
			}
			if mi.Domain == "itemID" {
				selfMods = append(selfMods, effectMod{effect, mi})
			} else {
				outMods = append(outMods, effectMod{effect, mi})
			}
		}
	}
	for _, e := range selfMods {
		ApplyOneModifier(source, e.effect, e.mi, ctx, dataset)
	}
	for _, e := range outMods {
		ApplyOneModifier(source, e.effect, e.mi, ctx, dataset)
	}
}

// CollectEffectStoppers: unione degli effectID soppressi da un EffectStopper (domain 'target')
// di una sorgente proiettata ACTIVE/OVERLOAD, piu' le abilita' dei fighter 6436/6464.
func CollectEffectStoppers(projectedSources []*ItemState, dataset *types.FittingDataset) *omap.Set[int] {
	out := omap.NewSet[int]()
	for _, src := range projectedSources {
		if src.State != types.StateActive && src.State != types.StateOverload {
			continue
		}
		for _, eid := range src.EffectIDs.Values() {
			effect, ok := dataset.Effects.Get(eid)
			if !ok {
				continue
			}
			for i := range effect.ModifierInfo {
				mi := &effect.ModifierInfo[i]
				if mi.Func != "EffectStopper" {
					continue
				}
				if mi.Domain != "target" {
					continue
				}
				if mi.EffectID == nil {
					continue
				}
				out.Add(*mi.EffectID)
			}
			if eid == 6436 || eid == 6464 {
				out.Add(6441)
				out.Add(6442)
			}
		}
	}
	return out
}

// FighterProjectionReport: rapporto di un'abilita' di drain dei fighter.
type FighterProjectionReport struct {
	TypeID    int
	Kind      string // "NEUT"
	PerSecond float64
	Summary   string
}

// ApplyLegacyFighterProjection applica le abilita' di proiezione di un fighter ostile (web, neut).
func ApplyLegacyFighterProjection(fighter *ItemState, ctx *FitContext) []FighterProjectionReport {
	var reports []FighterProjectionReport
	if fighter.State != types.StateActive && fighter.State != types.StateOverload {
		return reports
	}

	if fighter.EffectIDs.Has(6435) {
		pen := fighter.GetFinal(attrFighterWebSpeedPen, 0)
		if pen != 0 {
			g := fmt.Sprintf("default:%d", attrMaxVel)
			srcKind, srcID := fighter.AfflictionSource("fighter")
			ctx.Ship.AddAffliction(attrMaxVel, types.ModifierAffliction{
				SourceKind: srcKind, SourceID: srcID, Operation: types.OpPostPercent,
				Value: pen / 100, StackingGroup: &g,
			}, 0)
		}
	}

	if fighter.EffectIDs.Has(6434) {
		amount := fighter.GetFinal(attrFighterNeutAmount, 0)
		durMs := fighter.GetFinal(attrFighterNeutDuration, 0)
		if amount > 0 && durMs > 0 {
			perSecond := amount / (durMs / 1000)
			reports = append(reports, FighterProjectionReport{
				TypeID: fighter.TypeID, Kind: "NEUT", PerSecond: perSecond,
				Summary: "Fighter cap drain: " + jsmath.ToFixed(perSecond, 1) + " GJ/s",
			})
		}
	}
	return reports
}

// modifierValue e' il risultato di computeModifierValue; scaled=true se il valore e' passato dallo
// scaling per livello di skill.
type modifierValue struct {
	value  float64
	scaled bool
}

// ApplyOneModifier applica un singolo descrittore di modificatore.
func ApplyOneModifier(source *ItemState, effect *types.SdeEffect, mi *types.SdeModifierInfo, ctx *FitContext, dataset *types.FittingDataset) {
	if mi.Func == "EffectStopper" {
		return // gestito altrove
	}

	op := types.OpPostMul
	if mi.Operation != nil {
		o, ok := OperationBySdeCode(*mi.Operation)
		if !ok {
			return // opcode sconosciuto: salta
		}
		op = o
	}

	if mi.ModifiedAttributeID == nil {
		return
	}

	computed := computeModifierValue(source, mi, ctx, dataset, op)
	if computed == nil {
		return
	}

	eid := effect.ID
	targets := ctx.TargetsForModifier(mi, source, &eid)
	if len(targets) == 0 {
		return
	}

	// Le op moltiplicative portano un moltiplicatore letterale; solo i modificatori scalati per skill
	// sono bonus frazionari da leggere come 1 + bonus.
	isMul := op == types.OpPreMul || op == types.OpPostMul || op == types.OpPreDiv || op == types.OpPostDiv
	value := computed.value
	if isMul && computed.scaled {
		value = 1 + computed.value
	}

	// Per le op moltiplicative la base dell'attributo bersaglio parte dal defaultValue SDE.
	sdeDefault := 0.0
	if isMul {
		if a, ok := dataset.Attributes.Get(*mi.ModifiedAttributeID); ok {
			sdeDefault = a.DefaultValue
		}
	}

	// Il gruppo di stacking si decide PER BERSAGLIO.
	for _, target := range targets {
		srcKind, srcID := source.AfflictionSource(mapSourceKind(source.Kind))
		affliction := types.ModifierAffliction{
			SourceKind:            srcKind,
			SourceID:              srcID,
			Operation:             op,
			Value:                 value,
			StackingGroup:         computeStackingGroup(source, mi, dataset, effect, target, ctx),
			ResistanceAttributeID: effect.ResistanceAttributeID,
		}
		target.AddAffliction(*mi.ModifiedAttributeID, affliction, sdeDefault)
	}
}

// computeModifierValue: il valore numerico che il modificatore contribuisce (nil = non applicabile).
func computeModifierValue(source *ItemState, mi *types.SdeModifierInfo, ctx *FitContext, dataset *types.FittingDataset, op types.ModifierOperation) *modifierValue {
	if mi.ModifyingAttributeID == nil {
		return nil
	}
	mattr := *mi.ModifyingAttributeID
	if !source.HasAttr(mattr) {
		return nil
	}
	rawBase := source.GetFinal(mattr, 0)
	var unitID *int
	if sourceAttr, ok := dataset.Attributes.Get(mattr); ok {
		unitID = sourceAttr.UnitID
	}
	baseValue := scaleForPipeline(rawBase, unitID, op)

	// Subsystem T3C: scalano per la sotto-skill razziale corrispondente.
	if source.Kind == KindSubsystem {
		if scalingSkill, ok := subsystemBonusScalingSkill.get(mattr); ok {
			level := ctx.SkillLevel(scalingSkill)
			if level == 0 {
				return nil
			}
			return &modifierValue{value: baseValue * level, scaled: true}
		}
		if mi.Func == "LocationRequiredSkillModifier" || mi.Func == "OwnerRequiredSkillModifier" {
			// La skill e' solo il filtro sul bersaglio: vale anche se il pilota non l'ha addestrata.
			if mi.SkillTypeID == nil {
				return nil
			}
		}
		return &modifierValue{value: baseValue, scaled: false}
	}

	// Moduli/cariche/droni/fighter/mode: la skill SCEGLIE i bersagli (pyfa: item.requiresSkill), non scala e non
	// chiede di essere addestrata. Il Siege Module perdeva il +200% danno missili a chi non ha XL Cruise Missiles.
	if (source.Kind == KindModule || source.Kind == KindCharge || source.Kind == KindDrone ||
		source.Kind == KindFighter || source.Kind == KindMode) &&
		(mi.Func == "LocationRequiredSkillModifier" || mi.Func == "OwnerRequiredSkillModifier") {
		if mi.SkillTypeID == nil {
			return nil
		}
		return &modifierValue{value: baseValue, scaled: false}
	}

	// Bonus di scafo "moltiplicato per il livello della skill".
	if source.Kind == KindShip {
		if scalingSkill, ok := shipBonusScalingSkill.get(mattr); ok {
			level := ctx.SkillLevel(scalingSkill)
			if level == 0 {
				return nil
			}
			return &modifierValue{value: baseValue * level, scaled: true}
		}
	}

	if mi.Func == "LocationRequiredSkillModifier" || mi.Func == "OwnerRequiredSkillModifier" {
		if mi.SkillTypeID == nil {
			return nil
		}
		skillID := *mi.SkillTypeID
		// Valori fissi: come sopra, la skill e' solo un filtro e il suo livello non conta.
		if source.Kind == KindShip {
			return &modifierValue{value: baseValue, scaled: false}
		}
		if source.Kind == KindImplant || source.Kind == KindBooster {
			return &modifierValue{value: baseValue, scaled: false}
		}
		if ItemRequiresSkill(source, skillID) {
			return &modifierValue{value: baseValue, scaled: false}
		}
		level := ctx.SkillLevel(skillID)
		if level == 0 {
			return nil // scalato per livello: a 0 non da' nulla
		}
		return &modifierValue{value: baseValue * level, scaled: true}
	}

	return &modifierValue{value: baseValue, scaled: false}
}

// penaltyReceiver: la classe di ricevitore di un bersaglio, per le chiavi qualificate del registro.
func penaltyReceiver(target, source *ItemState, ctx *FitContext) gen.PenaltyReceiver {
	if target == ctx.Ship {
		return gen.ReceiverShip
	}
	if target == source {
		return gen.ReceiverSelf
	}
	switch target.Kind {
	case KindCharge:
		return gen.ReceiverCharge
	case KindDrone:
		return gen.ReceiverDrone
	case KindFighter:
		return gen.ReceiverFighter
	case KindCharacter:
		return gen.ReceiverCharacter
	case KindModule, KindSubsystem:
		return gen.ReceiverModule
	}
	return gen.ReceiverSelf
}

// honouredPenaltyGroup: HONOURED_PENALTY_GROUPS.
func honouredPenaltyGroup(g string) bool {
	switch g {
	case "postMul", "postDiv", "postPerc", "postPercent", "cloakingScanResolutionMultiplier":
		return true
	}
	return false
}

// computeStackingGroup: chiave di penalita' di stacking (nil = nessuna) per (sorgente, effetto, bersaglio).
func computeStackingGroup(source *ItemState, mi *types.SdeModifierInfo, dataset *types.FittingDataset, effect *types.SdeEffect, target *ItemState, ctx *FitContext) *string {
	if noPenaltyKind(source.Kind) {
		return nil
	}
	group, ok := gen.StackPenaltyGroup(effect.ID, mi.ModifiedAttributeID, penaltyReceiver(target, source, ctx), string(source.Kind))
	if !ok {
		return nil
	}
	var s string
	if !honouredPenaltyGroup(group) {
		s = fmt.Sprintf("default:%s", jsAttrID(mi.ModifiedAttributeID))
	} else {
		s = fmt.Sprintf("%s:%s", group, jsAttrID(mi.ModifiedAttributeID))
	}
	return &s
}

// jsAttrID formatta `${mi.modifiedAttributeID}` di JS: "undefined" se assente.
func jsAttrID(p *int) string {
	if p == nil {
		return "undefined"
	}
	return fmt.Sprintf("%d", *p)
}

// mapSourceKind: tipo di sorgente dell'affliction per il breakdown dell'UI.
func mapSourceKind(kind ItemKind) string {
	switch kind {
	case KindShip:
		return "ship"
	case KindModule:
		return "module"
	case KindCharge:
		return "module" // gli effetti di una carica sono attribuiti al modulo padre
	case KindDrone:
		return "drone"
	case KindFighter:
		return "drone" // fighter ~ drone per l'UI
	case KindImplant:
		return "implant"
	case KindBooster:
		return "booster"
	case KindSubsystem:
		return "subsystem"
	case KindMode:
		return "mode"
	case KindCharacter:
		return "skill"
	}
	return ""
}

// ApplySkills applica gli effetti di ogni skill addestrata (livello > 0) ai bersagli del personaggio.
func ApplySkills(ctx *FitContext, dataset *types.FittingDataset) {
	skills := &dataset.TypesByBucket[types.BucketSkills]
	for i := 0; i < ctx.SkillLevels.Len(); i++ {
		skillID, level := ctx.SkillLevels.At(i)
		if level <= 0 {
			continue
		}
		skillType, ok := skills.Get(skillID)
		if !ok {
			continue
		}
		for _, eRef := range skillType.Effects {
			if legacyDroneDmgEffectIds.Has(eRef.ID) {
				applyLegacyDroneDmgBonus(skillType, skillID, level, ctx)
				continue
			}
			if missileChargeDmgAttr, ok := legacyMissileChargeDmgEffects.get(eRef.ID); ok {
				applyLegacyMissileChargeDmg(skillType, skillID, level, ctx, missileChargeDmgAttr)
				continue
			}
			if eRef.ID == 1851 {
				applyLegacyMissileSpecRof(skillType, skillID, level, ctx)
				continue
			}
			effect, ok := dataset.Effects.Get(eRef.ID)
			if !ok {
				continue
			}
			for mi_i := range effect.ModifierInfo {
				mi := &effect.ModifierInfo[mi_i]
				if mi.Func == "EffectStopper" {
					continue
				}
				if mi.ModifiedAttributeID == nil {
					continue
				}
				if mi.ModifyingAttributeID == nil {
					continue
				}
				op := types.OpPostMul
				if mi.Operation != nil {
					o, ok := OperationBySdeCode(*mi.Operation)
					if !ok {
						continue
					}
					op = o
				}
				isMul := op == types.OpPreMul || op == types.OpPostMul || op == types.OpPreDiv || op == types.OpPostDiv
				var rawBase float64
				found := false
				for _, a := range skillType.Attributes {
					if a.ID == *mi.ModifyingAttributeID {
						rawBase, found = a.V, true
						break
					}
				}
				if !found {
					continue
				}
				var unitID *int
				if m, ok := dataset.Attributes.Get(*mi.ModifyingAttributeID); ok {
					unitID = m.UnitID
				}
				baseVal := scaleForPipeline(rawBase, unitID, op)
				var value float64
				if isMul {
					value = 1 + float64(baseVal*level)
				} else {
					value = baseVal * level
				}
				var stackingGroup *string
				if !noPenaltyKind(KindCharacter) {
					s := fmt.Sprintf("default:%d", *mi.ModifiedAttributeID)
					stackingGroup = &s
				}
				targets := resolveSkillTargets(mi, ctx)
				if len(targets) == 0 {
					continue
				}
				affliction := types.ModifierAffliction{
					SourceKind: "skill", SourceID: fmt.Sprintf("skill:%d", skillID),
					Operation: op, Value: value, StackingGroup: stackingGroup,
				}
				for _, t := range targets {
					t.AddAffliction(*mi.ModifiedAttributeID, affliction, 0)
				}
			}
		}
	}
}

// orElse e' `x || d` di JS su numeri: d se x e' 0, -0 o NaN.
func orElse(x, d float64) float64 {
	if x == 0 || math.IsNaN(x) {
		return d
	}
	return x
}

// skillAttr e' `skillType.attributes.find(a => a.id === id)?.v`.
func skillAttr(t *types.SdeType, id int) (float64, bool) {
	for _, a := range t.Attributes {
		if a.ID == id {
			return a.V, true
		}
	}
	return 0, false
}

func skillAfflictionNoPenalty(skillID int, value float64) types.ModifierAffliction {
	return types.ModifierAffliction{
		SourceKind: "skill", SourceID: fmt.Sprintf("skill:%d", skillID),
		Operation: types.OpPostPercent, Value: value, StackingGroup: nil,
	}
}

// applyLegacyDroneDmgBonus: bonus di danno dei droni dalle skill (effetto 1730).
func applyLegacyDroneDmgBonus(skillType *types.SdeType, skillID int, level float64, ctx *FitContext) {
	bonusRaw, ok := skillAttr(skillType, attrDamageMultiplierBonus)
	if !ok || bonusRaw == 0 {
		return
	}
	value := (bonusRaw / 100) * level // frazione PostPercent
	apply := func(target *ItemState) {
		target.AddAffliction(attrDamageMultiplier, skillAfflictionNoPenalty(skillID, value), 0)
	}
	for _, d := range ctx.Drones {
		if ItemRequiresSkill(d, skillID) {
			apply(d)
		}
	}
	for _, f := range ctx.Fighters {
		if ItemRequiresSkill(f, skillID) {
			apply(f)
		}
	}
}

// applyLegacyMissileChargeDmg: bonus di danno per tipo sulle cariche missile.
func applyLegacyMissileChargeDmg(skillType *types.SdeType, skillID int, level float64, ctx *FitContext, targetAttr int) {
	bonusRaw, ok := skillAttr(skillType, attrDamageMultiplierBonus)
	if !ok || bonusRaw == 0 {
		return
	}
	value := (bonusRaw / 100) * level
	for _, m := range ctx.Modules {
		if m.Charge == nil {
			continue
		}
		if !ItemRequiresSkill(m.Charge, skillID) {
			continue
		}
		m.Charge.AddAffliction(targetAttr, skillAfflictionNoPenalty(skillID, value), 0)
	}
}

// applyLegacyMissileSpecRof: bonus ROF della Specialization missili T2 (effetto 1851).
func applyLegacyMissileSpecRof(skillType *types.SdeType, skillID int, level float64, ctx *FitContext) {
	bonusRaw, ok := skillAttr(skillType, attrRofBonus)
	if !ok || bonusRaw == 0 {
		return
	}
	value := (bonusRaw / 100) * level
	for _, m := range ctx.Modules {
		if !ItemRequiresSkill(m, skillID) {
			continue
		}
		m.AddAffliction(51 /* ATTR_SPEED */, skillAfflictionNoPenalty(skillID, value), 0)
	}
}

// ApplyLegacyPropMods: AB/MWD (effetti 6730/6731) come boost di velocita' + massa + signature bloom.
func ApplyLegacyPropMods(ctx *FitContext) {
	for _, mod := range ctx.Modules {
		if mod.State != types.StateActive && mod.State != types.StateOverload {
			continue
		}
		isPropMod := false
		for _, eid := range legacyPropmodEffectIds.Values() {
			if mod.EffectIDs.Has(eid) {
				isPropMod = true
				break
			}
		}
		if !isPropMod {
			continue
		}
		speedFactor := mod.GetFinal(attrSpeedFactor, 0)
		thrust := mod.GetFinal(attrSpeedBoostFactor, 0)
		massAdd := mod.GetFinal(attrMassAddition, 0)
		if speedFactor <= 0 || thrust <= 0 {
			continue
		}
		ctx.Ship.AddAffliction(attrMass, types.ModifierAffliction{
			SourceKind: "module", SourceID: mod.ID, Operation: types.OpModAdd, Value: massAdd, StackingGroup: nil,
		}, 0)
		effectiveMass := orElse(ctx.Ship.GetFinal(attrMass, 1), 1)
		boost := (speedFactor / 100) * thrust / effectiveMass
		// pyfa 6730/6731: stackingPenalties=True, penaltyGroup='postMul' ("It is actually a postMul, see black
		// hole speed interactions"): penalizzato con il maxVelocityMultiplier del Black Hole (4003).
		vg := fmt.Sprintf("postMul:%d", attrMaxVelocity)
		ctx.Ship.AddAffliction(attrMaxVelocity, types.ModifierAffliction{
			SourceKind: "module", SourceID: mod.ID, Operation: types.OpPostPercent, Value: boost, StackingGroup: &vg,
		}, 0)
		sigBonus := mod.GetFinal(attrSignatureRadiusBonus, 0)
		if sigBonus > 0 {
			g := fmt.Sprintf("default:%d", attrSignatureRadius)
			ctx.Ship.AddAffliction(attrSignatureRadius, types.ModifierAffliction{
				SourceKind: "module", SourceID: mod.ID, Operation: types.OpPostPercent, Value: sigBonus / 100, StackingGroup: &g,
			}, 0)
		}
	}
}

// aff costruisce una ModifierAffliction.
func aff(kind, id string, op types.ModifierOperation, value float64, group *string) types.ModifierAffliction {
	return types.ModifierAffliction{SourceKind: kind, SourceID: id, Operation: op, Value: value, StackingGroup: group}
}

// defGroup e' la chiave `default:${attr}`.
func defGroup(attr int) *string {
	s := fmt.Sprintf("default:%d", attr)
	return &s
}

// getBaseOr e' `item.getBase(id) ?? d`.
func getBaseOr(item *ItemState, id int, d float64) float64 {
	if v, ok := item.GetBase(id); ok {
		return v
	}
	return d
}

func activeOrOverload(m *ItemState) bool {
	return m.State == types.StateActive || m.State == types.StateOverload
}

// ApplyLegacyEntosisLink: Entosis Link (effetto 6063) boosta i sensori della nave.
func ApplyLegacyEntosisLink(ctx *FitContext) {
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		if !mod.EffectIDs.Has(entosisLinkEffectId) {
			continue
		}
		sensorPairs := [4][2]int{
			{1027, attrScanGravimetric},
			{1028, attrScanLadar},
			{1029, attrScanMagnetometric},
			{1030, attrScanRadar},
		}
		for _, p := range sensorPairs {
			srcAttr, tgtAttr := p[0], p[1]
			bonusPct := getBaseOr(mod, srcAttr, 0)
			if bonusPct == 0 {
				continue
			}
			ctx.Ship.AddAffliction(tgtAttr, aff("module", mod.ID, types.OpPostPercent, bonusPct/100, nil), 0)
		}
	}
}

// ApplyLegacyCapitalEhe: Capital Emergency Hull Energizer (effetto 6484).
func ApplyLegacyCapitalEhe(ctx *FitContext) {
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		if !mod.EffectIDs.Has(capitalEheEffectId) {
			continue
		}
		pairs := [4][2]int{
			{attrHullEheEmRes, attrHullEmRes},
			{attrHullEheThermRes, attrHullThermRes},
			{attrHullEheKinRes, attrHullKinRes},
			{attrHullEheExpRes, attrHullExpRes},
		}
		for _, p := range pairs {
			srcAttr, tgtAttr := p[0], p[1]
			factor := getBaseOr(mod, srcAttr, 1)
			if factor == 1 {
				continue
			}
			ctx.Ship.AddAffliction(tgtAttr, aff("module", mod.ID, types.OpPostMul, factor, defGroup(tgtAttr)), 0)
		}
	}
}

// ApplyLegacyHicBubble: sfera di interdizione dei Heavy Interdiction Cruiser (effetto 3380).
func ApplyLegacyHicBubble(ctx *FitContext) {
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		if !mod.EffectIDs.Has(hicBubbleEffectId) {
			continue
		}
		if mod.Charge != nil {
			continue // la variante con carica e' la bolla di warp-disruption focalizzata
		}
		ctx.Ship.AddAffliction(attrDisallowAssistance, aff("module", mod.ID, types.OpPostAssign, 1, nil), 0)

		massBonus := getBaseOr(mod, attrMassBonusPercentage, 0)
		sigBonus := getBaseOr(mod, attrSignatureRadiusBonusLegacy, 0)
		if massBonus != 0 {
			ctx.Ship.AddAffliction(attrMass, aff("module", mod.ID, types.OpPostPercent, massBonus/100, nil), 0)
		}
		if sigBonus != 0 {
			ctx.Ship.AddAffliction(attrSignatureRadius, aff("module", mod.ID, types.OpPostPercent, sigBonus/100, nil), 0)
		}
		speedFactorNerf := getBaseOr(mod, attrSpeedFactorBonus, 0)
		thrustNerf := getBaseOr(mod, attrSpeedBoostFactorBonus, 0)
		if speedFactorNerf == 0 && thrustNerf == 0 {
			continue
		}
		for _, target := range ctx.Modules {
			if target == mod {
				continue
			}
			if target.GroupID != propulsionModuleGroupId {
				continue
			}
			if speedFactorNerf != 0 {
				target.AddAffliction(attrSpeedFactor, aff("module", mod.ID, types.OpPostPercent, speedFactorNerf/100, nil), 0)
			}
			if thrustNerf != 0 {
				target.AddAffliction(attrSpeedBoostFactor, aff("module", mod.ID, types.OpPostPercent, thrustNerf/100, nil), 0)
			}
		}
	}
}

// ApplyLegacyMjdSigBloom: signature bloom del Micro Jump Drive.
func ApplyLegacyMjdSigBloom(ctx *FitContext) {
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		isMjd := false
		for _, eid := range legacyMjdEffectIds.Values() {
			if mod.EffectIDs.Has(eid) {
				isMjd = true
				break
			}
		}
		if !isMjd {
			continue
		}
		bonusPct := mod.GetFinal(attrSignatureRadiusBonusPercent, 0)
		if bonusPct == 0 {
			continue
		}
		penalised := false
		sig := attrSignatureRadius
		for _, eid := range legacyMjdEffectIds.Values() {
			if mod.EffectIDs.Has(eid) {
				if _, ok := gen.StackPenaltyGroup(eid, &sig, gen.ReceiverShip, "module"); ok {
					penalised = true
					break
				}
			}
		}
		var group *string
		if penalised {
			group = defGroup(attrSignatureRadius)
		}
		ctx.Ship.AddAffliction(attrSignatureRadius, aff("module", mod.ID, types.OpPostPercent, bonusPct/100, group), 0)
	}
}

// ApplyLegacyCapBoosterInjection: nessuna operazione (la logica vive in derived/capacitor).
func ApplyLegacyCapBoosterInjection(_ *FitContext) {}

// CalculateProjectionRangeFactor: fattore di range per gli effetti proiettati con falloff.
// distance nil = non impostata (effetto pieno).
func CalculateProjectionRangeFactor(optimalRange, falloffRange float64, distance *float64) float64 {
	if distance == nil {
		return 1
	}
	if optimalRange == 0 && falloffRange == 0 {
		return 1
	}
	if falloffRange > 0 {
		if *distance > optimalRange+float64(3*falloffRange) {
			return 0
		}
		x := jsmath.Max(0, *distance-optimalRange) / falloffRange
		return math.Pow(0.5, x*x)
	}
	if *distance <= optimalRange {
		return 1
	}
	return 0
}

type projectionTargetKind int

const (
	targetShip projectionTargetKind = iota
	targetModulesRequiringSkill
	targetChargesRequiringSkill
)

type projectionDef struct {
	effectID int
	target   projectionTargetKind
	skillID  int
	pairs    [][2]int // (srcAttr, tgtAttr)
	friendly bool
	// entity: effetti dei droni (6690-6694): niente caduta di portata, effetto pieno se maxRange >= distanza
	// (pyfa: `if maxRange < (projectionRange or 0): return`).
	entity bool
}

var (
	pairsSensorDamp = [][2]int{{attrMaxTargetRangeBonus, attrMaxTargetRange}, {attrScanResolutionBonus, attrScanResolution}}
	pairsTrackDisr  = [][2]int{{attrTrackingSpeedBonus, attrTrackingSpeed}, {attrMaxRangeBonus, attrMaxRange}, {attrFalloffBonus, attrFalloff}}
	pairsGuidance   = [][2]int{{attrAoeCloudSizeBonus, attrAoeCloudSize}, {attrAoeVelocityBonus, attrAoeVelocity}, {attrMissileVelocityBonus, attrMaxVelocity}, {attrExplosionDelayBonus, attrExplosionDelay}}
	pairsPaint      = [][2]int{{attrSignatureRadiusBonusLegacy, attrSignatureRadius}}
	pairsWeb        = [][2]int{{attrSpeedFactor, attrMaxVelocity}}
)

// projectionEwarDefs: PROJECTION_EWAR_DEFS, nello stesso ordine.
var projectionEwarDefs = []projectionDef{
	{effectID: 6422, target: targetShip, pairs: pairsSensorDamp},
	{effectID: 6424, target: targetModulesRequiringSkill, skillID: skillGunnery, pairs: pairsTrackDisr},
	{effectID: 6423, target: targetChargesRequiringSkill, skillID: skillMissileLauncherOp, pairs: pairsGuidance},
	{effectID: 6425, target: targetShip, pairs: pairsPaint},
	{effectID: 6426, target: targetShip, pairs: pairsWeb},
	{effectID: 6476, target: targetShip, pairs: pairsWeb},   // AoE Web
	{effectID: 6478, target: targetShip, pairs: pairsPaint}, // AoE Paint
	{effectID: 6479, target: targetModulesRequiringSkill, skillID: skillGunnery, pairs: pairsTrackDisr},
	{effectID: 6479, target: targetChargesRequiringSkill, skillID: skillMissileLauncherOp, pairs: pairsGuidance},
	{effectID: 6481, target: targetShip, pairs: pairsSensorDamp}, // AoE Damp
	{effectID: 6682, target: targetShip, pairs: pairsWeb},        // Standup Web
	{effectID: 6683, target: targetShip, pairs: pairsPaint},      // Standup Paint
	{effectID: 6684, target: targetShip, pairs: pairsSensorDamp}, // Standup Sensor Damp
	{effectID: 6686, target: targetModulesRequiringSkill, skillID: skillGunnery, pairs: pairsTrackDisr},
	{effectID: 6686, target: targetChargesRequiringSkill, skillID: skillMissileLauncherOp, pairs: pairsGuidance},
	{effectID: 6427, target: targetShip, friendly: true, pairs: [][2]int{
		{attrMaxTargetRangeBonus, attrMaxTargetRange},
		{attrScanResolutionBonus, attrScanResolution},
		{1027 /* scanGravimetricStrengthPercent */, attrScanGravimetric},
		{1029 /* scanMagnetometricStrengthPercent */, attrScanMagnetometric},
		{1030 /* scanRadarStrengthPercent */, attrScanRadar},
		{1028 /* scanLadarStrengthPercent */, attrScanLadar},
	}},
	{effectID: 6428, target: targetModulesRequiringSkill, skillID: skillGunnery, friendly: true, pairs: pairsTrackDisr},
	{effectID: 6690, target: targetShip, pairs: pairsWeb, entity: true},                                               // drone web
	{effectID: 6692, target: targetShip, pairs: pairsPaint, entity: true},                                             // drone paint
	{effectID: 6693, target: targetShip, pairs: pairsSensorDamp, entity: true},                                        // drone damp
	{effectID: 6694, target: targetModulesRequiringSkill, skillID: skillGunnery, pairs: pairsTrackDisr, entity: true}, // drone track
}

func applyProjectionEwarEffect(srcMod *ItemState, def *projectionDef, distance *float64, ctx *FitContext) {
	optimal := srcMod.GetFinal(attrRangeOptimal, 0)
	falloff := srcMod.GetFinal(attrRangeFalloff, 0)
	factor := CalculateProjectionRangeFactor(optimal, falloff, distance)
	if def.entity {
		factor = 1
		if distance != nil && optimal < *distance {
			factor = 0
		}
	}
	if factor == 0 {
		return
	}

	// Il bersaglio puo' rifiutare l'effetto (disallowOffensiveModifiers / disallowAssistance).
	gateAttr := 872
	if def.friendly {
		gateAttr = attrDisallowAssistance
	}
	if ctx.Ship.GetFinal(gateAttr, 0) > 0 {
		return
	}

	pushAffliction := func(target *ItemState, srcAttr, tgtAttr int) {
		raw := srcMod.GetFinal(srcAttr, 0)
		if raw == 0 {
			return
		}
		// Gruppo di penalita' "default" dell'attributo, come gli handler pyfa (stackingPenalties=True senza
		// penaltyGroup): la proiezione si penalizza insieme ai moduli e ai buff locali sullo stesso attributo
		// (es. pittore + bloom del MWD, Remote Sensor Booster + Sensor Optimization).
		srcKind, srcID := srcMod.AfflictionSource("module")
		target.AddAffliction(tgtAttr, aff(srcKind, srcID, types.OpPostPercent, (raw/100)*factor, defGroup(tgtAttr)), 0)
	}

	switch def.target {
	case targetShip:
		for _, pair := range def.pairs {
			pushAffliction(ctx.Ship, pair[0], pair[1])
		}
		return
	case targetModulesRequiringSkill:
		sid := def.skillID
		for _, m := range ctx.Modules {
			if !ItemRequiresSkill(m, sid) {
				continue
			}
			for _, pair := range def.pairs {
				pushAffliction(m, pair[0], pair[1])
			}
		}
		return
	}
	sid := def.skillID
	for _, m := range ctx.Modules {
		if m.Charge == nil {
			continue
		}
		if !ItemRequiresSkill(m.Charge, sid) {
			continue
		}
		for _, pair := range def.pairs {
			pushAffliction(m.Charge, pair[0], pair[1])
		}
	}
}

// ApplyLegacyProjectionEwar applica ogni effetto EWAR proiettato che la sorgente porta.
func ApplyLegacyProjectionEwar(srcMod *ItemState, distance *float64, ctx *FitContext) {
	for i := range projectionEwarDefs {
		def := &projectionEwarDefs[i]
		if !srcMod.EffectIDs.Has(def.effectID) {
			continue
		}
		applyProjectionEwarEffect(srcMod, def, distance, ctx)
	}
}

type remoteRepDef struct {
	effectID   int
	amountAttr int
	layer      string // SHIELD | ARMOR | HULL
}

var projectionRemoteRepDefs = []remoteRepDef{
	{6186, attrShieldRepAmount, "SHIELD"},
	{6188, attrArmorRepAmount, "ARMOR"},
	{6185, attrHullRepAmount, "HULL"},
	{6651, attrArmorRepAmount, "ARMOR"},
	{6652, attrShieldRepAmount, "SHIELD"},
}

// RemoteRepReport e' il rapporto di buildRemoteRepReport.
type RemoteRepReport struct {
	Layer     string
	PerSecond float64
	EffectID  int
}

// BuildRemoteRepReport: rapporto di una riparazione remota ricevuta (nil = nessuno).
func BuildRemoteRepReport(srcMod *ItemState, distance *float64, ctx *FitContext) *RemoteRepReport {
	if ctx.Ship.GetFinal(attrDisallowAssistance, 0) > 0 {
		return nil
	}
	for _, def := range projectionRemoteRepDefs {
		if !srcMod.EffectIDs.Has(def.effectID) {
			continue
		}
		optimal := srcMod.GetFinal(attrRangeOptimal, 0)
		falloff := srcMod.GetFinal(attrRangeFalloff, 0)
		factor := CalculateProjectionRangeFactor(optimal, falloff, distance)
		if factor == 0 {
			return nil
		}
		amount := srcMod.GetFinal(def.amountAttr, 0) * factor
		cycleSec := srcMod.GetFinal(attrDurationMs, 0) / 1000
		if cycleSec <= 0 {
			return nil
		}
		return &RemoteRepReport{Layer: def.layer, PerSecond: amount / cycleSec, EffectID: def.effectID}
	}
	return nil
}

// IncomingRep: una riparazione remota ricevuta (una voce di fit._shieldRr/_armorRr/_hullRr di pyfa): HP per
// ciclo gia' scalati dalla portata, ciclo in secondi; SpoolMax/SpoolStep solo per la Mutadaptive (7166).
type IncomingRep struct {
	Layer     string // SHIELD | ARMOR | HULL
	Amount    float64
	CycleSec  float64
	Mutadapt  bool
	SpoolMax  float64
	SpoolStep float64
}

const naniteRepairPasteTypeID = 28668

// CollectIncomingReps: le voci di riparazione remota che la sorgente proiettata aggiunge al fit, porto degli
// handler pyfa 6185 (scafo), 6186 (scudo), 6188 (armatura), 6651 (armatura ancillare: x3 con Nanite Repair
// Paste), 6652 (scudo ancillare), 7166 (armatura Mutadaptive, spool). Bersaglio con disallowAssistance: nessuna.
func CollectIncomingReps(src *ItemState, distance *float64, ctx *FitContext) []IncomingRep {
	if ctx.Ship.GetFinal(attrDisallowAssistance, 0) > 0 {
		return nil
	}
	factor := CalculateProjectionRangeFactor(src.GetFinal(attrRangeOptimal, 0), src.GetFinal(attrRangeFalloff, 0), distance)
	cycle := src.GetFinal(attrDurationMs, 0) / 1000.0
	var out []IncomingRep
	if src.EffectIDs.Has(6185) {
		out = append(out, IncomingRep{Layer: "HULL", Amount: src.GetFinal(attrHullRepAmount, 0) * factor, CycleSec: cycle})
	}
	if src.EffectIDs.Has(6186) {
		out = append(out, IncomingRep{Layer: "SHIELD", Amount: src.GetFinal(attrShieldRepAmount, 0) * factor, CycleSec: cycle})
	}
	if src.EffectIDs.Has(6188) {
		out = append(out, IncomingRep{Layer: "ARMOR", Amount: src.GetFinal(attrArmorRepAmount, 0) * factor, CycleSec: cycle})
	}
	if src.EffectIDs.Has(6651) {
		multiplier := 1.0
		if src.Charge != nil && src.Charge.TypeID == naniteRepairPasteTypeID {
			multiplier = 3
		}
		out = append(out, IncomingRep{Layer: "ARMOR", Amount: src.GetFinal(attrArmorRepAmount, 0) * multiplier * factor, CycleSec: cycle})
	}
	if src.EffectIDs.Has(6652) {
		out = append(out, IncomingRep{Layer: "SHIELD", Amount: src.GetFinal(attrShieldRepAmount, 0) * factor, CycleSec: cycle})
	}
	// Droni da riparazione (6687 armatura, 6688 scudo, 6689 scafo): nessuna caduta di portata, niente se
	// maxRange < distanza.
	if src.EffectIDs.Has(6687) || src.EffectIDs.Has(6688) || src.EffectIDs.Has(6689) {
		inRange := !(distance != nil && src.GetFinal(attrRangeOptimal, 0) < *distance)
		if inRange && src.EffectIDs.Has(6687) {
			out = append(out, IncomingRep{Layer: "ARMOR", Amount: src.GetFinal(attrArmorRepAmount, 0), CycleSec: cycle})
		}
		if inRange && src.EffectIDs.Has(6688) {
			out = append(out, IncomingRep{Layer: "SHIELD", Amount: src.GetFinal(attrShieldRepAmount, 0), CycleSec: cycle})
		}
		if inRange && src.EffectIDs.Has(6689) {
			out = append(out, IncomingRep{Layer: "HULL", Amount: src.GetFinal(attrHullRepAmount, 0), CycleSec: cycle})
		}
	}
	if src.EffectIDs.Has(7166) {
		out = append(out, IncomingRep{Layer: "ARMOR", Amount: src.GetFinal(attrArmorRepAmount, 0) * factor, CycleSec: cycle,
			Mutadapt: true, SpoolMax: src.GetFinal(2797, 0), SpoolStep: src.GetFinal(2796, 0)})
	}
	return out
}

type capWarfareDef struct {
	effectID   int
	amountAttr int
	sign       float64
	gateAttr   int
	kind       string // NEUT | NOS | REMOTE_CAP
}

var projectionCapWarfareDefs = []capWarfareDef{
	{6184, attrPowerTransferAmount, -1, attrDisallowAssistance, "REMOTE_CAP"},
	{6187, attrNeutAmount, 1, attrDisallowOffensive, "NEUT"},
	{6197, attrPowerTransferAmount, 1, attrDisallowOffensive, "NOS"},
	{6216, attrNeutAmount, 1, attrDisallowOffensive, "NEUT"}, // Structure Energy Neutralizer
	{6477, attrNeutAmount, 1, attrDisallowOffensive, "NEUT"},
}

// CapWarfareReport e' il rapporto di buildCapWarfareReport.
type CapWarfareReport struct {
	Kind      string
	PerSecond float64
	EffectID  int
}

// BuildCapWarfareReport: neut/nos/remote cap ricevuto (nil = nessuno).
func BuildCapWarfareReport(srcMod *ItemState, distance *float64, ctx *FitContext) *CapWarfareReport {
	for _, def := range projectionCapWarfareDefs {
		if !srcMod.EffectIDs.Has(def.effectID) {
			continue
		}
		if ctx.Ship.GetFinal(def.gateAttr, 0) > 0 {
			return nil
		}
		optimal := srcMod.GetFinal(attrRangeOptimal, 0)
		falloff := srcMod.GetFinal(attrRangeFalloff, 0)
		factor := CalculateProjectionRangeFactor(optimal, falloff, distance)
		if factor == 0 {
			return nil
		}
		amount := srcMod.GetFinal(def.amountAttr, 0) * factor
		cycleSec := srcMod.GetFinal(attrDurationMs, 0) / 1000
		if cycleSec <= 0 {
			return nil
		}
		return &CapWarfareReport{Kind: def.kind, PerSecond: (def.sign * amount) / cycleSec, EffectID: def.effectID}
	}
	return nil
}

type sensorCandidate struct {
	kind      string
	strength  float64
	bonusAttr int
}

// pickPrimarySensor: il sensore piu' forte della nave (a parita' vince il primo).
func pickPrimarySensor(ship *ItemState) sensorCandidate {
	candidates := []sensorCandidate{
		{"radar", ship.GetFinal(attrScanRadarStr, 0), attrScanRadarBonus},
		{"ladar", ship.GetFinal(attrScanLadarStr, 0), attrScanLadarBonus},
		{"magnetometric", ship.GetFinal(attrScanMagnetometricStr, 0), attrScanMagnetometricBonus},
		{"gravimetric", ship.GetFinal(attrScanGravimetricStr, 0), attrScanGravimetricBonus},
	}
	best := candidates[0]
	for _, c := range candidates {
		if c.strength > best.strength {
			best = c
		}
	}
	return best
}

// BuildEcmProjectionReport: probabilita' di jam di un ECM proiettato (ok=false = nessun rapporto).
func BuildEcmProjectionReport(srcMod *ItemState, distance *float64, ctx *FitContext) (jamChance float64, ok bool) {
	isEcm := false
	for _, eid := range projectionEcmEffectIds.Values() {
		if srcMod.EffectIDs.Has(eid) {
			isEcm = true
			break
		}
	}
	if !isEcm {
		return 0, false
	}
	if ctx.Ship.GetFinal(attrDisallowOffensive, 0) > 0 {
		return 0, false
	}
	primary := pickPrimarySensor(ctx.Ship)
	if primary.strength <= 0 {
		return 0, false
	}
	sourceStrength := srcMod.GetFinal(primary.bonusAttr, 0)
	if sourceStrength <= 0 {
		return 0, false
	}
	optimal := srcMod.GetFinal(attrRangeOptimal, 0)
	falloff := srcMod.GetFinal(attrRangeFalloff, 0)
	factor := CalculateProjectionRangeFactor(optimal, falloff, distance)
	if factor == 0 {
		return 0, false
	}
	effectiveStrength := sourceStrength * factor
	return jsmath.Max(0, jsmath.Min(1, effectiveStrength/primary.strength)), true
}

// ApplyLegacyBastion: Bastion Module (effetto 6658).
func ApplyLegacyBastion(ctx *FitContext) {
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		if !mod.EffectIDs.Has(bastionEffectId) {
			continue
		}
		ship := ctx.Ship
		sourceID := mod.ID

		// Resistenze: il Bastion le moltiplica leggendo l'attributo del proprio item.
		resPairs := [12][2]int{
			{attrShieldEmRes, attrShieldEmRes},
			{attrShieldThermRes, attrShieldThermRes},
			{attrShieldKinRes, attrShieldKinRes},
			{attrShieldExpRes, attrShieldExpRes},
			{attrArmorEmRes, attrArmorEmRes},
			{attrArmorThermRes, attrArmorThermRes},
			{attrArmorKinRes, attrArmorKinRes},
			{attrArmorExpRes, attrArmorExpRes},
			{attrHullEmRes, 974},
			{attrHullThermRes, 977},
			{attrHullKinRes, 976},
			{attrHullExpRes, 975},
		}
		isHullRes := func(a int) bool {
			return a == attrHullEmRes || a == attrHullThermRes || a == attrHullKinRes || a == attrHullExpRes
		}
		for _, p := range resPairs {
			tgt, src := p[0], p[1]
			factor := getBaseOr(mod, src, 1)
			if factor == 1 {
				continue
			}
			var g *string
			if !isHullRes(tgt) {
				g = defGroup(tgt)
			}
			ship.AddAffliction(tgt, aff("module", sourceID, types.OpPreMul, factor, g), 0)
		}

		// Torrette grandi: range, falloff e ROF.
		maxRangeBonus := mod.GetFinal(attrMaxRangeBonus, 0)
		falloffBonusV := mod.GetFinal(attrFalloffBonus, 0)
		turretRofBonus := mod.GetFinal(3109 /* bastionTurretROFBonus */, 0)
		matchTurret := func(m *ItemState) bool {
			return ItemRequiresSkill(m, skillLargeEnergyTurret) ||
				ItemRequiresSkill(m, skillLargeHybridTurret) ||
				ItemRequiresSkill(m, skillLargeProjectileTurret) ||
				ItemRequiresSkill(m, skillLargePrecursorWeapon)
		}
		matchTurretFalloff := func(m *ItemState) bool {
			return ItemRequiresSkill(m, skillLargeEnergyTurret) ||
				ItemRequiresSkill(m, skillLargeHybridTurret) ||
				ItemRequiresSkill(m, skillLargeProjectileTurret)
		}
		pp := func(target *ItemState, attr int, v float64, g *string) {
			target.AddAffliction(attr, aff("module", sourceID, types.OpPostPercent, v/100, g), 0)
		}
		for _, target := range ctx.Modules {
			if matchTurret(target) {
				if maxRangeBonus != 0 {
					pp(target, attrMaxRange, maxRangeBonus, defGroup(attrMaxRange))
				}
				if turretRofBonus != 0 {
					pp(target, attrSpeed, turretRofBonus, defGroup(attrSpeed))
				}
			}
			if matchTurretFalloff(target) && falloffBonusV != 0 {
				pp(target, attrFalloff, falloffBonusV, defGroup(attrFalloff))
			}
		}

		// Missili: velocita' delle cariche pesanti/torpedini/cruise e ROF dei lanciatori.
		missileVelocityBonus := mod.GetFinal(attrMissileVelocityBonus, 0)
		missileRofBonus := mod.GetFinal(3108 /* bastionMissileROFBonus */, 0)
		matchMissileCharge := func(c *ItemState) bool {
			return ItemRequiresSkill(c, skillTorpedoes) || ItemRequiresSkill(c, skillCruiseMissiles) || ItemRequiresSkill(c, skillHeavyMissiles)
		}
		matchMissileLauncherROF := func(m *ItemState) bool {
			return ItemRequiresSkill(m, skillCruiseMissiles) || ItemRequiresSkill(m, skillTorpedoes) ||
				ItemRequiresSkill(m, skillTorpedoSpec) || ItemRequiresSkill(m, skillCruiseMissileSpec)
		}
		for _, target := range ctx.Modules {
			if target.Charge != nil && matchMissileCharge(target.Charge) && missileVelocityBonus != 0 {
				pp(target.Charge, attrMaxVelocity, missileVelocityBonus, defGroup(attrMaxVelocity))
			}
			if matchMissileLauncherROF(target) && missileRofBonus != 0 {
				pp(target, attrSpeed, missileRofBonus, defGroup(attrSpeed))
			}
		}

		// Riparazioni armor/shield: quantita' e durata/cap.
		armorRepBonus := mod.GetFinal(attrArmorDamageAmountBonus, 0)
		shieldBoostBonus := mod.GetFinal(attrShieldBoostMultiplier, 0)
		repairDurationBonus := mod.GetFinal(attrBastionRepairDurationBonus, 0)
		for _, target := range ctx.Modules {
			isArmor := ItemRequiresSkill(target, skillRepairSystems)
			isShield := ItemRequiresSkill(target, skillShieldOperation)
			if isArmor && armorRepBonus != 0 {
				pp(target, attrArmorRepAmount, armorRepBonus, defGroup(attrArmorRepAmount))
			}
			if isShield && shieldBoostBonus != 0 {
				pp(target, attrShieldRepAmount, shieldBoostBonus, defGroup(attrShieldRepAmount))
			}
			if (isArmor || isShield) && repairDurationBonus != 0 {
				pp(target, attrDurationMs, repairDurationBonus, nil)
				pp(target, attrCapacitorNeed, repairDurationBonus, nil)
			}
		}

		// Velocita' della nave.
		speedPenalty := mod.GetFinal(attrSpeedFactor, 0)
		if speedPenalty != 0 {
			ship.AddAffliction(attrMaxVelocity, aff("module", sourceID, types.OpPostPercent, speedPenalty/100, nil), 0)
		}

		// Sensori.
		sensorBonusPairs := [4][2]int{
			{1027, attrScanGravimetric},
			{1028, attrScanLadar},
			{1029, attrScanMagnetometric},
			{1030, attrScanRadar},
		}
		for _, p := range sensorBonusPairs {
			v := mod.GetFinal(p[0], 0)
			if v == 0 {
				continue
			}
			ship.AddAffliction(p[1], aff("module", sourceID, types.OpPostPercent, v/100, defGroup(p[1])), 0)
		}

		// Resistenze agli effetti remoti.
		resistPairs := [5][2]int{
			{attrRemoteRepairImpedanceBonus, attrRemoteRepairImpedance},
			{attrRemoteAssistImpedanceBonus, attrRemoteAssistImpedance},
			{attrSensorDampResistBonus, attrSensorDampResist},
			{attrTargetPaintResistBonus, attrTargetPaintResist},
			{attrWeaponDisruptResistBonus, attrWeaponDisruptResist},
		}
		for _, p := range resistPairs {
			v := mod.GetFinal(p[0], 0)
			if v == 0 {
				continue
			}
			ship.AddAffliction(p[1], aff("module", sourceID, types.OpPostPercent, v/100, nil), 0)
		}

		// Blocco dei Micro Jump Drive.
		mjdBlock := mod.GetFinal(attrActivationBlockedStr, 0)
		if mjdBlock != 0 {
			for _, target := range ctx.Modules {
				if ItemRequiresSkill(target, skillMjdOperation) {
					target.AddAffliction(attrActivationBlocked, aff("module", sourceID, types.OpModAdd, mjdBlock, nil), 0)
				}
			}
		}

		// Stato warp scramble.
		siegeStatus := mod.GetFinal(attrSiegeWarpStatus, 0)
		if siegeStatus != 0 {
			ship.AddAffliction(attrWarpScrambleStatus, aff("module", sourceID, types.OpModAdd, siegeStatus, nil), 0)
		}
	}
}

// ApplyLegacyMutadaptiveSpool: spool del Mutadaptive Remote Armor Repairer (effetto 7166).
func ApplyLegacyMutadaptiveSpool(ctx *FitContext, spoolPercent float64) {
	if spoolPercent <= 0 {
		return
	}
	clampedSpool := jsmath.Max(0, jsmath.Min(1, spoolPercent))
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		if !mod.EffectIDs.Has(mutadaptiveRarEffectId) {
			continue
		}
		maxBonusPct := mod.GetFinal(attrMutadaptiveBonusMax, 0)
		if maxBonusPct <= 0 {
			continue
		}
		mod.AddAffliction(attrArmorRepAmount, aff("module", mod.ID, types.OpPostPercent, (maxBonusPct/100)*clampedSpool, nil), 0)
	}
}

// miningDroneEffectID: effetto 17 `mining` dei droni minatori (modifierInfo vuoto nell'SDE).
const (
	miningDroneEffectID          = 17
	attrMiningAmount             = 77
	attrMiningDroneAmountPercent = 428
)

// Effetto 5030 shipBonusMiningDroneAmountPercentRookie (Velator, Gnosis, ...): nell'SDE alza il
// miningDroneAmountPercent del personaggio, in pyfa e' un boost diretto al miningAmount dei droni che
// richiedono Mining Drone Operation (filteredItemBoost, senza stacking).
const (
	rookieMiningDroneEffectID = 5030
	attrRookieDroneBonus      = 1831
	skillMiningDroneOperation = 3438
)

// ApplyLegacyRookieMiningDrone: pyfa Effect5030.
func ApplyLegacyRookieMiningDrone(ctx *FitContext) {
	if !ctx.Ship.EffectIDs.Has(rookieMiningDroneEffectID) {
		return
	}
	bonus := ctx.Ship.GetFinal(attrRookieDroneBonus, 0)
	if bonus == 0 {
		return
	}
	for _, d := range ctx.Drones {
		if ItemRequiresSkill(d, skillMiningDroneOperation) {
			d.AddAffliction(attrMiningAmount, aff("ship", ctx.Ship.ID, types.OpPostPercent, bonus/100, nil), 0)
		}
	}
}

// ApplyLegacyMiningDrone: pyfa Effect17, miningAmount del drone x miningDroneAmountPercent/100 (passivo;
// nulla se l'attributo vale 0). Letture eager: dopo tutto cio' che tocca miningDroneAmountPercent. Assente =
// default SDE (100): oggi nessun modificatore lo raggiunge sui droni (la skill Drone Interfacing nell'SDE
// agisce direttamente su miningAmount), quindi il moltiplicatore vale 1.
func ApplyLegacyMiningDrone(ctx *FitContext) {
	def := 0.0
	if a, ok := ctx.Dataset.Attributes.Get(attrMiningDroneAmountPercent); ok {
		def = a.DefaultValue
	}
	for _, d := range ctx.Drones {
		if !d.EffectIDs.Has(miningDroneEffectID) {
			continue
		}
		pct := d.GetFinal(attrMiningDroneAmountPercent, def)
		if pct == 0 || pct == 100 {
			continue
		}
		d.AddAffliction(attrMiningAmount, aff("drone", d.ID, types.OpPostMul, pct/100, nil), 0)
	}
}

// ApplyLegacyDoomsdaySelfEffects: effetti su se' stessi dei doomsday (velocita', stato warp).
func ApplyLegacyDoomsdaySelfEffects(ctx *FitContext) {
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		isDD := false
		for _, eid := range legacyDoomsdayEffectIds.Values() {
			if mod.EffectIDs.Has(eid) {
				isDD = true
				break
			}
		}
		if !isDD {
			continue
		}
		speedFactor := mod.GetFinal(attrSpeedFactor, 0)
		if speedFactor != 0 {
			ctx.Ship.AddAffliction(attrMaxVelocity, aff("module", mod.ID, types.OpPostPercent, speedFactor/100, defGroup(attrMaxVelocity)), 0)
		}
		siegeStatus := mod.GetFinal(attrSiegeWarpStatus, 0)
		if siegeStatus != 0 {
			ctx.Ship.AddAffliction(attrWarpScrambleStatus, aff("module", mod.ID, types.OpModAdd, siegeStatus, nil), 0)
		}
	}
}

// operationByDbuffName e' OPERATION_BY_DBUFF_NAME.
func operationByDbuffName(name string) (types.ModifierOperation, bool) {
	switch name {
	case "PreAssignment":
		return types.OpPreAssign, true
	case "PreMul":
		return types.OpPreMul, true
	case "PreDiv":
		return types.OpPreDiv, true
	case "ModAdd":
		return types.OpModAdd, true
	case "ModSub":
		return types.OpModSub, true
	case "PostMul":
		return types.OpPostMul, true
	case "PostDiv":
		return types.OpPostDiv, true
	case "PostPercent":
		return types.OpPostPercent, true
	case "PostAssignment":
		return types.OpPostAssign, true
	}
	return "", false
}

// commandBonus e' una voce di Fit.commandBonuses di pyfa: valore del buff e chi lo porta (provenienza per
// derived.commandBonuses e attribuzione dell'affliction).
type commandBonus struct {
	value    float64
	kind     string // LOCAL | LINK | FIT
	index    int    // indice in commandLinks / commandFits; -1 per LOCAL
	sourceID string
	affKind  string
	affID    string
}

// commandBonusMap e' Fit.commandBonuses + Fit.addCommandBonus: UNA voce per warfareBuffID, sostituita solo da
// un |valore| strettamente maggiore (a parita' resta la prima inserita).
type commandBonusMap struct {
	m *omap.Map[float64, commandBonus]
}

func (c commandBonusMap) add(buffID float64, b commandBonus) {
	if prev, ok := c.m.Get(buffID); !ok || math.Abs(prev.value) < math.Abs(b.value) {
		c.m.Set(buffID, b)
	}
}

// BurstSource e' un burst di comando ATTIVO e caricato: il modulo e i suoi (warfareBuffID, valore), letti
// come gli effetti 6732-6736 di pyfa (ID dalla carica, valore dal modulo).
type BurstSource struct {
	Mod    *ItemState
	BuffID float64
	Value  float64
}

// CollectBursts: i buff dei command burst attivi e caricati di una lista di moduli, nell'ordine dei moduli
// e degli attributi warfareBuffN (quello in cui pyfa chiama addCommandBonus).
func CollectBursts(modules []*ItemState) []BurstSource {
	var out []BurstSource
	for _, mod := range modules {
		if !activeOrOverload(mod) {
			continue
		}
		isBurst := false
		for _, eid := range commandBurstEffectIds.Values() {
			if mod.EffectIDs.Has(eid) {
				isBurst = true
				break
			}
		}
		if !isBurst {
			continue
		}
		charge := mod.Charge
		if charge == nil {
			continue
		}
		for _, p := range attrWarfareBuffIds {
			idAttr, valueAttr := p[0], p[1]
			buffID := getBaseOr(charge, idAttr, 0)
			if buffID == 0 {
				continue
			}
			value := mod.GetFinal(valueAttr, 0)
			if value == 0 {
				continue
			}
			out = append(out, BurstSource{Mod: mod, BuffID: buffID, Value: value})
		}
	}
	return out
}

// CommandFitBursts: i burst di un fit comando (commandFits[Index]) gia' calcolato con le sue skill.
type CommandFitBursts struct {
	Index  int
	Bursts []BurstSource
}

// ApplyLegacyCommandBursts: buff di comando sul fit, porto di Fit.addCommandBonus + __applyCommandLinks +
// __runCommandBoosts di pyfa. Ordine di inserimento come pyfa: (1) i fit comando attivi (calcolati prima,
// CalcType.COMMAND), (2) i link generici attivi, (3) i burst locali (Command Burst attivi e caricati,
// applicati anche alla nave che li monta, come in gioco). Due burst con la stessa carica non si sommano.
// Va chiamato PRIMA di ApplyLegacyPropMods: pyfa applica i command boost a fine runTime 'normal' e gli
// effetti AB/MWD (6730/6731) sono runTime 'late', quindi Rapid Deployment (speedFactor) entra nella
// velocita' massima. Restituisce i buff applicati (derived.commandBonuses).
func ApplyLegacyCommandBursts(ctx *FitContext, fits []CommandFitBursts, links []types.CommandLink) []types.CommandBonus {
	bonuses := commandBonusMap{omap.New[float64, commandBonus]()}
	for _, f := range fits {
		for _, b := range f.Bursts {
			bonuses.add(b.BuffID, commandBonus{value: b.Value, kind: "FIT", index: f.Index, sourceID: b.Mod.ID,
				affKind: "fleet", affID: "fit:" + strconv.Itoa(f.Index) + ":" + b.Mod.ID})
		}
	}
	for i := range links {
		link := &links[i]
		if !link.Active {
			continue
		}
		def, ok := commandLinkDef(link.LinkType)
		if !ok {
			continue // pyfa: "Unknown command link type", nessun buff
		}
		multiplier := CommandLinkMultiplier(link.Strength, link.Mindlink)
		for _, buffID := range def {
			base, ok := warfareLinkBaseValue(buffID)
			if !ok {
				continue
			}
			bonuses.add(float64(buffID), commandBonus{value: base * multiplier, kind: "LINK", index: i,
				sourceID: link.LinkType, affKind: "fleet", affID: "link:" + strconv.Itoa(i)})
		}
	}
	for _, b := range CollectBursts(ctx.Modules) {
		bonuses.add(b.BuffID, commandBonus{value: b.Value, kind: "LOCAL", index: -1, sourceID: b.Mod.ID,
			affKind: "module", affID: b.Mod.ID})
	}
	applied := []types.CommandBonus{}
	for i := 0; i < bonuses.m.Len(); i++ {
		buffID, b := bonuses.m.At(i)
		applyCommandBuff(buffID, b.value, b.affKind, b.affID, ctx)
		var idx *int
		if b.index >= 0 {
			v := b.index
			idx = &v
		}
		applied = append(applied, types.CommandBonus{WarfareBuffID: int(buffID), Value: b.value,
			SourceKind: b.kind, SourceIndex: idx, SourceID: b.sourceID})
	}
	return applied
}

// applyCommandBuff applica un buff di comando (dbuff collection) a nave, moduli, droni e fighter.
func applyCommandBuff(buffID float64, value float64, affKind, affID string, ctx *FitContext) {
	// buffID e' un numero JS usato come chiave di Map: un non-intero non trova nulla.
	if buffID != math.Trunc(buffID) || math.IsInf(buffID, 0) {
		return
	}
	dbuff, ok := ctx.Dataset.DbuffCollections.Get(int(buffID))
	if !ok {
		return
	}
	op, ok := operationByDbuffName(dbuff.OperationName)
	if !ok {
		return
	}
	scaledValue := value
	if op == types.OpPostPercent {
		scaledValue = value / 100
	}
	affliction := func(operation types.ModifierOperation, attrID int) types.ModifierAffliction {
		return aff(affKind, affID, operation, scaledValue, defGroup(attrID))
	}

	for _, mi := range dbuff.ItemModifiers {
		ctx.Ship.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
	}
	for _, mi := range dbuff.LocationModifiers {
		ctx.Ship.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
		for _, m := range ctx.Modules {
			m.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
		}
		for _, d := range ctx.Drones {
			d.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
		}
		for _, f := range ctx.Fighters {
			f.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
		}
	}
	for _, mi := range dbuff.LocationGroupModifiers {
		for _, m := range ctx.Modules {
			if m.GroupID == mi.GroupID {
				m.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
			}
			if m.Charge != nil && m.Charge.GroupID == mi.GroupID {
				m.Charge.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
			}
		}
		for _, d := range ctx.Drones {
			if d.GroupID == mi.GroupID {
				d.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
			}
		}
	}
	for _, mi := range dbuff.LocationRequiredSkillModifiers {
		for _, m := range ctx.Modules {
			if ItemRequiresSkill(m, mi.SkillID) {
				m.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
			}
			if m.Charge != nil && ItemRequiresSkill(m.Charge, mi.SkillID) {
				m.Charge.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
			}
		}
		for _, d := range ctx.Drones {
			if ItemRequiresSkill(d, mi.SkillID) {
				d.AddAffliction(mi.DogmaAttributeID, affliction(op, mi.DogmaAttributeID), 0)
			}
		}
	}
}

// Effetti di sistema (beacon: wormhole, Incursion, Triglavian, Drifter, tempeste metaliminali). Porto
// letterale degli handler di pyfa `eos/effects.py` per effectID: pyfa aggiunge il beacon come modulo
// proiettato e ne esegue gli effetti (runTime 'early'), una chiamata = una riga qui, nello stesso ordine.
// Ricevente: ship (fit.ship), modules (fit.modules.filteredItem*), charges (filteredCharge*: modulo con
// carica, filtro sulla carica), drones, fighters. Filtro: requiresSkill (uno qualsiasi degli ID, skill
// richieste DIRETTE come pyfa), group.name ==, `'attr' in itemModifiedAttributes` (l'attributo bersaglio).
// Operazione: multiply = PostMul, boost = PostPercent/100, increase = ModAdd. penaltyGroup: "" = nessuna
// penalita', altrimenti `stackingPenalties=True` col suo penaltyGroup ("default" se omesso), concordi
// con il registro generato (test). Effetti pyfa-custom 100000/100002 (warfare buff dei beacon) non coperti.
type sysEffRecv int

const (
	sysRecvShip sysEffRecv = iota
	sysRecvModules
	sysRecvCharges
	sysRecvDrones
	sysRecvFighters
)

type sysEffFilter int

const (
	sysFilterAll sysEffFilter = iota
	sysFilterSkill
	sysFilterGroup
	sysFilterHasAttr
)

type systemEffectRow struct {
	effectID     int
	receiver     sysEffRecv
	filter       sysEffFilter
	filterIDs    []int
	targetAttr   int
	sourceAttr   int
	operation    types.ModifierOperation
	penaltyGroup string
}

// systemEffectRows: SYSTEM_EFFECT_ROWS nello stesso ordine (effectID ascendente, poi ordine delle chiamate).
var systemEffectRows = []systemEffectRow{
	// 3992 systemShieldHP
	{3992, sysRecvShip, sysFilterAll, nil, 263, 146, types.OpPostMul, ""}, // shieldCapacity mul shieldCapacityMultiplier
	// 3993 systemTargetingRange
	{3993, sysRecvShip, sysFilterAll, nil, 76, 237, types.OpPostMul, "postMul"}, // maxTargetRange mul maxTargetRangeMultiplier
	// 3995 systemSignatureRadius
	{3995, sysRecvShip, sysFilterAll, nil, 552, 652, types.OpPostMul, "postMul"}, // signatureRadius mul signatureRadiusMultiplier
	// 3996 systemArmorEmResistance
	{3996, sysRecvShip, sysFilterAll, nil, 267, 1465, types.OpPostPercent, "default"}, // armorEmDamageResonance boost armorEmDamageResistanceBonus
	// 3997 systemArmorExplosiveResistance
	{3997, sysRecvShip, sysFilterAll, nil, 268, 1468, types.OpPostPercent, "default"}, // armorExplosiveDamageResonance boost armorExplosiveDamageResistanceBonus
	// 3998 systemArmorKineticResistance
	{3998, sysRecvShip, sysFilterAll, nil, 269, 1466, types.OpPostPercent, "default"}, // armorKineticDamageResonance boost armorKineticDamageResistanceBonus
	// 3999 systemArmorThermalResistance
	{3999, sysRecvShip, sysFilterAll, nil, 270, 1467, types.OpPostPercent, "default"}, // armorThermalDamageResonance boost armorThermalDamageResistanceBonus
	// 4002 systemMissileVelocity
	{4002, sysRecvCharges, sysFilterSkill, []int{3319}, 37, 1469, types.OpPostMul, "postMul"}, // maxVelocity mul missileVelocityMultiplier [Missile Launcher Operation]
	// 4003 systemMaxVelocity
	{4003, sysRecvShip, sysFilterAll, nil, 37, 1470, types.OpPostMul, "postMul"}, // maxVelocity mul maxVelocityMultiplier
	// 4016 systemDamageMultiplierGunnery
	{4016, sysRecvModules, sysFilterSkill, []int{3300}, 64, 1482, types.OpPostMul, "default"}, // damageMultiplier mul damageMultiplierMultiplier [Gunnery]
	// 4017 systemDamageThermalMissiles
	{4017, sysRecvCharges, sysFilterSkill, []int{3319}, 118, 1482, types.OpPostMul, "postMul"}, // thermalDamage mul damageMultiplierMultiplier [Missile Launcher Operation]
	// 4018 systemDamageEmMissiles
	{4018, sysRecvCharges, sysFilterSkill, []int{3319}, 114, 1482, types.OpPostMul, "postMul"}, // emDamage mul damageMultiplierMultiplier [Missile Launcher Operation]
	// 4019 systemDamageExplosiveMissiles
	{4019, sysRecvCharges, sysFilterSkill, []int{3319}, 116, 1482, types.OpPostMul, "postMul"}, // explosiveDamage mul damageMultiplierMultiplier [Missile Launcher Operation]
	// 4020 systemDamageKineticMissiles
	{4020, sysRecvCharges, sysFilterSkill, []int{3319}, 117, 1482, types.OpPostMul, "postMul"}, // kineticDamage mul damageMultiplierMultiplier [Missile Launcher Operation]
	// 4021 systemDamageDrones
	{4021, sysRecvDrones, sysFilterSkill, []int{3436}, 64, 1482, types.OpPostMul, "postMul"}, // damageMultiplier mul damageMultiplierMultiplier [Drones]
	// 4022 systemTracking
	{4022, sysRecvModules, sysFilterSkill, []int{3300}, 160, 244, types.OpPostMul, "postMul"}, // trackingSpeed mul trackingSpeedMultiplier [Gunnery]
	// 4023 systemAoeVelocity
	{4023, sysRecvCharges, sysFilterSkill, []int{3319}, 653, 1483, types.OpPostMul, "postMul"}, // aoeVelocity mul aoeVelocityMultiplier [Missile Launcher Operation]
	// 4033 systemHeatDamage
	{4033, sysRecvModules, sysFilterHasAttr, nil, 1211, 1485, types.OpPostMul, ""}, // heatDamage mul heatDamageMultiplier [has heatDamage]
	// 4034 systemOverloadArmor
	{4034, sysRecvModules, sysFilterHasAttr, nil, 1230, 1486, types.OpPostMul, ""}, // overloadArmorDamageAmount mul overloadBonusMultiplier [has overloadArmorDamageAmount]
	// 4035 systemOverloadDamageModifier
	{4035, sysRecvModules, sysFilterHasAttr, nil, 1210, 1486, types.OpPostMul, ""}, // overloadDamageModifier mul overloadBonusMultiplier [has overloadDamageModifier]
	// 4036 systemOverloadDurationBonus
	{4036, sysRecvModules, sysFilterHasAttr, nil, 1181, 1486, types.OpPostMul, ""}, // overloadDurationBonus mul overloadBonusMultiplier [has overloadDurationBonus]
	// 4037 systemOverloadEccmStrength
	{4037, sysRecvModules, sysFilterHasAttr, nil, 1226, 1486, types.OpPostMul, ""}, // overloadECCMStrenghtBonus mul overloadBonusMultiplier [has overloadECCMStrenghtBonus]
	// 4038 systemOverloadEcmStrength
	{4038, sysRecvModules, sysFilterHasAttr, nil, 1225, 1486, types.OpPostMul, ""}, // overloadECMStrengthBonus mul overloadBonusMultiplier [has overloadECMStrengthBonus]
	// 4039 systemOverloadHardening
	{4039, sysRecvModules, sysFilterHasAttr, nil, 1208, 1486, types.OpPostMul, ""}, // overloadHardeningBonus mul overloadBonusMultiplier [has overloadHardeningBonus]
	// 4040 systemOverloadRange
	{4040, sysRecvModules, sysFilterHasAttr, nil, 1222, 1486, types.OpPostMul, ""}, // overloadRangeBonus mul overloadBonusMultiplier [has overloadRangeBonus]
	// 4041 systemOverloadRof
	{4041, sysRecvModules, sysFilterHasAttr, nil, 1205, 1486, types.OpPostMul, ""}, // overloadRofBonus mul overloadBonusMultiplier [has overloadRofBonus]
	// 4042 systemOverloadSelfDuration
	{4042, sysRecvModules, sysFilterHasAttr, nil, 1206, 1486, types.OpPostMul, ""}, // overloadSelfDurationBonus mul overloadBonusMultiplier [has overloadSelfDurationBonus]
	// 4043 systemOverloadShieldBonus
	{4043, sysRecvModules, sysFilterHasAttr, nil, 1231, 1486, types.OpPostMul, ""}, // overloadShieldBonus mul overloadBonusMultiplier [has overloadShieldBonus]
	// 4044 systemOverloadSpeedFactor
	{4044, sysRecvModules, sysFilterHasAttr, nil, 1223, 1486, types.OpPostMul, ""}, // overloadSpeedFactorBonus mul overloadBonusMultiplier [has overloadSpeedFactorBonus]
	// 4045 systemSmartBombRange
	{4045, sysRecvModules, sysFilterGroup, []int{72}, 99, 1487, types.OpPostMul, ""}, // empFieldRange mul empFieldRangeMultiplier [Smart Bomb]
	// 4046 systemSmartBombEmDamage
	{4046, sysRecvModules, sysFilterGroup, []int{72}, 114, 1488, types.OpPostMul, ""}, // emDamage mul smartbombDamageMultiplier [Smart Bomb]
	// 4047 systemSmartBombThermalDamage
	{4047, sysRecvModules, sysFilterGroup, []int{72}, 118, 1488, types.OpPostMul, ""}, // thermalDamage mul smartbombDamageMultiplier [Smart Bomb]
	// 4048 systemSmartBombKineticDamage
	{4048, sysRecvModules, sysFilterGroup, []int{72}, 117, 1488, types.OpPostMul, ""}, // kineticDamage mul smartbombDamageMultiplier [Smart Bomb]
	// 4049 systemSmartBombExplosiveDamage
	{4049, sysRecvModules, sysFilterGroup, []int{72}, 116, 1488, types.OpPostMul, ""}, // explosiveDamage mul smartbombDamageMultiplier [Smart Bomb]
	// 4054 systemSmallEnergyDamage
	{4054, sysRecvModules, sysFilterSkill, []int{3303}, 64, 1493, types.OpPostMul, "default"}, // damageMultiplier mul smallWeaponDamageMultiplier [Small Energy Turret]
	// 4055 systemSmallProjectileDamage
	{4055, sysRecvModules, sysFilterSkill, []int{3302}, 64, 1493, types.OpPostMul, "default"}, // damageMultiplier mul smallWeaponDamageMultiplier [Small Projectile Turret]
	// 4056 systemSmallHybridDamage
	{4056, sysRecvModules, sysFilterSkill, []int{3301}, 64, 1493, types.OpPostMul, "default"}, // damageMultiplier mul smallWeaponDamageMultiplier [Small Hybrid Turret]
	// 4057 systemRocketEmDamage
	{4057, sysRecvCharges, sysFilterSkill, []int{3320}, 114, 1493, types.OpPostMul, "postMul"}, // emDamage mul smallWeaponDamageMultiplier [Rockets]
	// 4058 systemRocketExplosiveDamage
	{4058, sysRecvCharges, sysFilterSkill, []int{3320}, 116, 1493, types.OpPostMul, "postMul"}, // explosiveDamage mul smallWeaponDamageMultiplier [Rockets]
	// 4059 systemRocketKineticDamage
	{4059, sysRecvCharges, sysFilterSkill, []int{3320}, 117, 1493, types.OpPostMul, "postMul"}, // kineticDamage mul smallWeaponDamageMultiplier [Rockets]
	// 4060 systemRocketThermalDamage
	{4060, sysRecvCharges, sysFilterSkill, []int{3320}, 118, 1493, types.OpPostMul, "postMul"}, // thermalDamage mul smallWeaponDamageMultiplier [Rockets]
	// 4061 systemStandardMissileThermalDamage
	{4061, sysRecvCharges, sysFilterSkill, []int{3321}, 118, 1493, types.OpPostMul, "postMul"}, // thermalDamage mul smallWeaponDamageMultiplier [Light Missiles]
	// 4062 systemStandardMissileEmDamage
	{4062, sysRecvCharges, sysFilterSkill, []int{3321}, 114, 1493, types.OpPostMul, "postMul"}, // emDamage mul smallWeaponDamageMultiplier [Light Missiles]
	// 4063 systemStandardMissileExplosiveDamage
	{4063, sysRecvCharges, sysFilterSkill, []int{3321}, 116, 1493, types.OpPostMul, "postMul"}, // explosiveDamage mul smallWeaponDamageMultiplier [Light Missiles]
	// 4086 systemArmorRepairAmount
	{4086, sysRecvModules, sysFilterSkill, []int{3393, 21803}, 84, 1495, types.OpPostMul, "postMul"}, // armorDamageAmount mul armorDamageAmountMultiplier [Repair Systems / Capital Repair Systems]
	// 4088 systemArmorRemoteRepairAmount
	{4088, sysRecvModules, sysFilterSkill, []int{16069, 24568}, 84, 1498, types.OpPostMul, "postMul"}, // armorDamageAmount mul armorDamageAmountMultiplierRemote [Remote Armor Repair Systems / Capital Remote Armor Repair Systems]
	// 4089 systemShieldRemoteRepairAmount
	{4089, sysRecvModules, sysFilterSkill, []int{3422, 24571}, 68, 1497, types.OpPostMul, "postMul"}, // shieldBonus mul shieldBonusMultiplierRemote [Shield Emission Systems / Capital Shield Emission Systems]
	// 4090 systemCapacitorCapacity
	{4090, sysRecvShip, sysFilterAll, nil, 482, 1499, types.OpPostMul, ""}, // capacitorCapacity mul capacitorCapacityMultiplierSystem
	// 4091 systemCapacitorRecharge
	{4091, sysRecvShip, sysFilterAll, nil, 55, 1500, types.OpPostMul, ""}, // rechargeRate mul rechargeRateMultiplier
	// 4135 systemShieldEmResistance
	{4135, sysRecvShip, sysFilterAll, nil, 271, 1489, types.OpPostPercent, "default"}, // shieldEmDamageResonance boost shieldEmDamageResistanceBonus
	// 4136 systemShieldExplosiveResistance
	{4136, sysRecvShip, sysFilterAll, nil, 272, 1490, types.OpPostPercent, "default"}, // shieldExplosiveDamageResonance boost shieldExplosiveDamageResistanceBonus
	// 4137 systemShieldKineticResistance
	{4137, sysRecvShip, sysFilterAll, nil, 273, 1491, types.OpPostPercent, "default"}, // shieldKineticDamageResonance boost shieldKineticDamageResistanceBonus
	// 4138 systemShieldThermalResistance
	{4138, sysRecvShip, sysFilterAll, nil, 274, 1492, types.OpPostPercent, "default"}, // shieldThermalDamageResonance boost shieldThermalDamageResistanceBonus
	// 4280 systemAgility
	{4280, sysRecvShip, sysFilterAll, nil, 70, 169, types.OpPostMul, "default"}, // agility mul agilityMultiplier
	// 4728 OffensiveDefensiveReduction
	{4728, sysRecvCharges, sysFilterSkill, []int{3319}, 114, 1686, types.OpPostPercent, ""}, // emDamage boost systemEffectDamageReduction [Missile Launcher Operation]
	{4728, sysRecvModules, sysFilterGroup, []int{72}, 114, 1686, types.OpPostPercent, ""},   // emDamage boost systemEffectDamageReduction [Smart Bomb]
	{4728, sysRecvShip, sysFilterAll, nil, 267, 1465, types.OpPostPercent, ""},              // armorEmDamageResonance boost armorEmDamageResistanceBonus
	{4728, sysRecvShip, sysFilterAll, nil, 271, 1489, types.OpPostPercent, ""},              // shieldEmDamageResonance boost shieldEmDamageResistanceBonus
	{4728, sysRecvCharges, sysFilterSkill, []int{3319}, 118, 1686, types.OpPostPercent, ""}, // thermalDamage boost systemEffectDamageReduction [Missile Launcher Operation]
	{4728, sysRecvModules, sysFilterGroup, []int{72}, 118, 1686, types.OpPostPercent, ""},   // thermalDamage boost systemEffectDamageReduction [Smart Bomb]
	{4728, sysRecvShip, sysFilterAll, nil, 270, 1467, types.OpPostPercent, ""},              // armorThermalDamageResonance boost armorThermalDamageResistanceBonus
	{4728, sysRecvShip, sysFilterAll, nil, 274, 1492, types.OpPostPercent, ""},              // shieldThermalDamageResonance boost shieldThermalDamageResistanceBonus
	{4728, sysRecvCharges, sysFilterSkill, []int{3319}, 117, 1686, types.OpPostPercent, ""}, // kineticDamage boost systemEffectDamageReduction [Missile Launcher Operation]
	{4728, sysRecvModules, sysFilterGroup, []int{72}, 117, 1686, types.OpPostPercent, ""},   // kineticDamage boost systemEffectDamageReduction [Smart Bomb]
	{4728, sysRecvShip, sysFilterAll, nil, 269, 1466, types.OpPostPercent, ""},              // armorKineticDamageResonance boost armorKineticDamageResistanceBonus
	{4728, sysRecvShip, sysFilterAll, nil, 273, 1491, types.OpPostPercent, ""},              // shieldKineticDamageResonance boost shieldKineticDamageResistanceBonus
	{4728, sysRecvCharges, sysFilterSkill, []int{3319}, 116, 1686, types.OpPostPercent, ""}, // explosiveDamage boost systemEffectDamageReduction [Missile Launcher Operation]
	{4728, sysRecvModules, sysFilterGroup, []int{72}, 116, 1686, types.OpPostPercent, ""},   // explosiveDamage boost systemEffectDamageReduction [Smart Bomb]
	{4728, sysRecvShip, sysFilterAll, nil, 268, 1468, types.OpPostPercent, ""},              // armorExplosiveDamageResonance boost armorExplosiveDamageResistanceBonus
	{4728, sysRecvShip, sysFilterAll, nil, 272, 1490, types.OpPostPercent, ""},              // shieldExplosiveDamageResonance boost shieldExplosiveDamageResistanceBonus
	{4728, sysRecvDrones, sysFilterAll, nil, 64, 1686, types.OpPostPercent, ""},             // damageMultiplier boost systemEffectDamageReduction
	{4728, sysRecvModules, sysFilterSkill, []int{3300}, 64, 1686, types.OpPostPercent, ""},  // damageMultiplier boost systemEffectDamageReduction [Gunnery]
	// 4906 systemDamageFighters
	{4906, sysRecvFighters, sysFilterSkill, []int{23069}, 64, 1482, types.OpPostMul, "postMul"}, // damageMultiplier mul damageMultiplierMultiplier [Fighters]
	// 4961 systemShieldRepairAmountShieldSkills
	{4961, sysRecvModules, sysFilterSkill, []int{3416, 21802}, 68, 1496, types.OpPostMul, "postMul"}, // shieldBonus mul shieldBonusMultiplier [Shield Operation / Capital Shield Operation]
	// 5440 systemStandardMissileKineticDamage
	{5440, sysRecvCharges, sysFilterSkill, []int{3321}, 117, 1493, types.OpPostMul, "postMul"}, // kineticDamage mul smallWeaponDamageMultiplier [Light Missiles]
	// 5912 systemRemoteCapTransmitterAmount
	{5912, sysRecvModules, sysFilterGroup, []int{67}, 90, 1840, types.OpPostMul, "postMul"}, // powerTransferAmount mul energyTransferAmountBonus [Remote Capacitor Transmitter]
	// 5913 systemArmorHP
	{5913, sysRecvShip, sysFilterAll, nil, 265, 148, types.OpPostMul, ""}, // armorHP mul armorHPMultiplier
	// 5914 systemEnergyNeutMultiplier
	{5914, sysRecvModules, sysFilterGroup, []int{71}, 97, 1966, types.OpPostMul, "postMul"}, // energyNeutralizerAmount mul energyWarfareStrengthMultiplier [Energy Neutralizer]
	// 5915 systemEnergyVampireMultiplier
	{5915, sysRecvModules, sysFilterGroup, []int{68}, 90, 1966, types.OpPostMul, "postMul"}, // powerTransferAmount mul energyWarfareStrengthMultiplier [Energy Nosferatu]
	// 5916 systemDamageExplosiveBombs
	{5916, sysRecvCharges, sysFilterSkill, []int{28073}, 116, 1488, types.OpPostMul, "postMul"}, // explosiveDamage mul smartbombDamageMultiplier [Bomb Deployment]
	// 5917 systemDamageKineticBombs
	{5917, sysRecvCharges, sysFilterSkill, []int{28073}, 117, 1488, types.OpPostMul, "postMul"}, // kineticDamage mul smartbombDamageMultiplier [Bomb Deployment]
	// 5918 systemDamageThermalBombs
	{5918, sysRecvCharges, sysFilterSkill, []int{28073}, 118, 1488, types.OpPostMul, "postMul"}, // thermalDamage mul smartbombDamageMultiplier [Bomb Deployment]
	// 5919 systemDamageEMBombs
	{5919, sysRecvCharges, sysFilterSkill, []int{28073}, 114, 1488, types.OpPostMul, "postMul"}, // emDamage mul smartbombDamageMultiplier [Bomb Deployment]
	// 5920 systemAoeCloudSize
	{5920, sysRecvCharges, sysFilterSkill, []int{3319}, 654, 1967, types.OpPostMul, "postMul"}, // aoeCloudSize mul aoeCloudSizeMultiplier [Missile Launcher Operation]
	// 5921 systemTargetPainterMultiplier
	{5921, sysRecvModules, sysFilterSkill, []int{19921}, 554, 1968, types.OpPostMul, "postMul"}, // signatureRadiusBonus mul targetPainterStrengthMultiplier [Target Painting]
	// 5922 systemWebifierStrengthMultiplier
	{5922, sysRecvModules, sysFilterGroup, []int{65}, 20, 1969, types.OpPostMul, "postMul"}, // speedFactor mul stasisWebStrengthMultiplier [Stasis Web]
	// 5923 systemNeutBombs
	{5923, sysRecvCharges, sysFilterSkill, []int{28073}, 97, 1488, types.OpPostMul, "postMul"}, // energyNeutralizerAmount mul smartbombDamageMultiplier [Bomb Deployment]
	// 5924 systemGravimetricECMBomb
	{5924, sysRecvCharges, sysFilterSkill, []int{28073}, 238, 1488, types.OpPostMul, "postMul"}, // scanGravimetricStrengthBonus mul smartbombDamageMultiplier [Bomb Deployment]
	// 5925 systemLadarECMBomb
	{5925, sysRecvCharges, sysFilterSkill, []int{28073}, 239, 1488, types.OpPostMul, "postMul"}, // scanLadarStrengthBonus mul smartbombDamageMultiplier [Bomb Deployment]
	// 5926 systemMagnetrometricECMBomb
	{5926, sysRecvCharges, sysFilterSkill, []int{28073}, 240, 1488, types.OpPostMul, "postMul"}, // scanMagnetometricStrengthBonus mul smartbombDamageMultiplier [Bomb Deployment]
	// 5927 systemRadarECMBomb
	{5927, sysRecvCharges, sysFilterSkill, []int{28073}, 241, 1488, types.OpPostMul, "postMul"}, // scanRadarStrengthBonus mul smartbombDamageMultiplier [Bomb Deployment]
	// 5929 systemDroneTracking
	{5929, sysRecvDrones, sysFilterAll, nil, 160, 244, types.OpPostMul, "postMul"}, // trackingSpeed mul trackingSpeedMultiplier
	// 6164 systemMaxVelocityPercentage
	{6164, sysRecvShip, sysFilterAll, nil, 37, 20, types.OpPostPercent, "default"}, // maxVelocity boost speedFactor
	// 7111 systemSmallPrecursorTurretDamage
	{7111, sysRecvModules, sysFilterSkill, []int{47870}, 64, 1493, types.OpPostMul, "default"}, // damageMultiplier mul smallWeaponDamageMultiplier [Small Precursor Weapon]
	// 7193 systemMiningCycleTimeBonus
	{7193, sysRecvModules, sysFilterSkill, []int{3386}, 73, 203, types.OpPostPercent, ""}, // duration boost miningDurationMultiplier [Mining]
	// 7202 systemDroneSpeedBonusPercent
	{7202, sysRecvDrones, sysFilterSkill, []int{3436}, 37, 591, types.OpPostPercent, "default"}, // maxVelocity boost droneMaxVelocityBonus [Drones]
	// 7203 systemDroneDamageBonusPercent
	{7203, sysRecvDrones, sysFilterSkill, []int{3436}, 64, 1255, types.OpPostPercent, "default"}, // damageMultiplier boost droneDamageBonus [Drones]
	// 7223 systemAgilityBonusPercentItem
	{7223, sysRecvShip, sysFilterAll, nil, 70, 151, types.OpPostPercent, "default"}, // agility boost agilityBonus
	// 7227 systemHullHPBonusPercentItem
	{7227, sysRecvShip, sysFilterAll, nil, 9, 327, types.OpPostPercent, ""}, // hp boost hullHpBonus
	// 7237 systemWarpSpeedBonus
	{7237, sysRecvShip, sysFilterAll, nil, 600, 601, types.OpPostPercent, "default"}, // warpSpeedMultiplier boost warpSpeedBonus
	// 8020 systemWarpSpeedAddition
	{8020, sysRecvShip, sysFilterAll, nil, 600, 1950, types.OpModAdd, ""}, // warpSpeedMultiplier increase warpSpeedAdd
	// 8076 systemHullThermalResistance
	{8076, sysRecvShip, sysFilterAll, nil, 110, 987, types.OpPostPercent, "default"}, // thermalDamageResonance boost thermalDamageResistanceBonus
	// 8082 systemScanResolutionBonus
	{8082, sysRecvShip, sysFilterAll, nil, 564, 566, types.OpPostPercent, "default"}, // scanResolution boost scanResolutionBonus
	// 8099 systemHeatDamageBonus
	{8099, sysRecvModules, sysFilterHasAttr, nil, 1211, 1229, types.OpPostPercent, ""}, // heatDamage boost thermodynamicsHeatDamage [has heatDamage]
	// 8111 systemElectricalStorm
	{8111, sysRecvShip, sysFilterAll, nil, 2454, 2454, types.OpModAdd, ""},                          // disallowCloaking increase disallowCloaking
	{8111, sysRecvCharges, sysFilterSkill, []int{3412}, 1371, 3095, types.OpPostPercent, "default"}, // baseSensorStrength boost scanProbeStrengthBonus [Astrometrics]
	{8111, sysRecvModules, sysFilterSkill, []int{13278}, 1909, 1915, types.OpModAdd, ""},            // virusCoherence increase virusCoherenceBonus [Archaeology]
	{8111, sysRecvModules, sysFilterSkill, []int{21718}, 1909, 1915, types.OpModAdd, ""},            // virusCoherence increase virusCoherenceBonus [Hacking]
	{8111, sysRecvShip, sysFilterAll, nil, 271, 1489, types.OpPostPercent, "default"},               // shieldEmDamageResonance boost shieldEmDamageResistanceBonus
	{8111, sysRecvShip, sysFilterAll, nil, 267, 1465, types.OpPostPercent, "default"},               // armorEmDamageResonance boost armorEmDamageResistanceBonus
	{8111, sysRecvShip, sysFilterAll, nil, 113, 984, types.OpPostPercent, "default"},                // emDamageResonance boost emDamageResistanceBonus
	{8111, sysRecvShip, sysFilterAll, nil, 55, 1500, types.OpPostMul, ""},                           // rechargeRate mul rechargeRateMultiplier
	// 8112 systemExoticStorm
	{8112, sysRecvModules, sysFilterSkill, []int{3393, 21803}, 73, 3098, types.OpPostPercent, ""}, // duration boost armorRepairDurationBonus [Repair Systems / Capital Repair Systems]
	{8112, sysRecvModules, sysFilterSkill, []int{3416, 21802}, 73, 3099, types.OpPostPercent, ""}, // duration boost shieldBoosterDurationBonus [Shield Operation / Capital Shield Operation]
	{8112, sysRecvModules, sysFilterSkill, []int{3386}, 73, 203, types.OpPostPercent, ""},         // duration boost miningDurationMultiplier [Mining]
	{8112, sysRecvShip, sysFilterAll, nil, 600, 601, types.OpPostPercent, "default"},              // warpSpeedMultiplier boost warpSpeedBonus
	{8112, sysRecvShip, sysFilterAll, nil, 564, 566, types.OpPostPercent, "default"},              // scanResolution boost scanResolutionBonus
	{8112, sysRecvShip, sysFilterAll, nil, 273, 1491, types.OpPostPercent, "default"},             // shieldKineticDamageResonance boost shieldKineticDamageResistanceBonus
	{8112, sysRecvShip, sysFilterAll, nil, 269, 1466, types.OpPostPercent, "default"},             // armorKineticDamageResonance boost armorKineticDamageResistanceBonus
	{8112, sysRecvShip, sysFilterAll, nil, 109, 986, types.OpPostPercent, "default"},              // kineticDamageResonance boost kineticDamageResistanceBonus
	// 8113 systemGammaStorm
	{8113, sysRecvModules, sysFilterSkill, []int{3422, 24571}, 68, 1497, types.OpPostMul, "postMul"},  // shieldBonus mul shieldBonusMultiplierRemote [Shield Emission Systems / Capital Shield Emission Systems]
	{8113, sysRecvModules, sysFilterSkill, []int{16069, 24568}, 84, 1498, types.OpPostMul, "postMul"}, // armorDamageAmount mul armorDamageAmountMultiplierRemote [Remote Armor Repair Systems / Capital Remote Armor Repair Systems]
	{8113, sysRecvShip, sysFilterAll, nil, 263, 146, types.OpPostMul, ""},                             // shieldCapacity mul shieldCapacityMultiplier
	{8113, sysRecvShip, sysFilterAll, nil, 482, 1499, types.OpPostMul, ""},                            // capacitorCapacity mul capacitorCapacityMultiplierSystem
	{8113, sysRecvShip, sysFilterAll, nil, 552, 652, types.OpPostMul, "postMul"},                      // signatureRadius mul signatureRadiusMultiplier
	{8113, sysRecvShip, sysFilterAll, nil, 272, 1490, types.OpPostPercent, "default"},                 // shieldExplosiveDamageResonance boost shieldExplosiveDamageResistanceBonus
	{8113, sysRecvShip, sysFilterAll, nil, 268, 1468, types.OpPostPercent, "default"},                 // armorExplosiveDamageResonance boost armorExplosiveDamageResistanceBonus
	{8113, sysRecvShip, sysFilterAll, nil, 111, 985, types.OpPostPercent, "default"},                  // explosiveDamageResonance boost explosiveDamageResistanceBonus
	// 8114 systemPlasmaStorm
	{8114, sysRecvModules, sysFilterSkill, []int{3300}, 64, 1482, types.OpPostMul, "default"},     // damageMultiplier mul damageMultiplierMultiplier [Gunnery]
	{8114, sysRecvCharges, sysFilterSkill, []int{3319}, 114, 1482, types.OpPostMul, "postMul"},    // emDamage mul damageMultiplierMultiplier [Missile Launcher Operation]
	{8114, sysRecvCharges, sysFilterSkill, []int{3319}, 116, 1482, types.OpPostMul, "postMul"},    // explosiveDamage mul damageMultiplierMultiplier [Missile Launcher Operation]
	{8114, sysRecvCharges, sysFilterSkill, []int{3319}, 117, 1482, types.OpPostMul, "postMul"},    // kineticDamage mul damageMultiplierMultiplier [Missile Launcher Operation]
	{8114, sysRecvCharges, sysFilterSkill, []int{3319}, 118, 1482, types.OpPostMul, "postMul"},    // thermalDamage mul damageMultiplierMultiplier [Missile Launcher Operation]
	{8114, sysRecvDrones, sysFilterSkill, []int{3436}, 64, 1482, types.OpPostMul, "postMul"},      // damageMultiplier mul damageMultiplierMultiplier [Drones]
	{8114, sysRecvFighters, sysFilterSkill, []int{23069}, 64, 1482, types.OpPostMul, "postMul"},   // damageMultiplier mul damageMultiplierMultiplier [Fighters]
	{8114, sysRecvModules, sysFilterSkill, []int{3300}, 160, 244, types.OpPostMul, "postMul"},     // trackingSpeed mul trackingSpeedMultiplier [Gunnery]
	{8114, sysRecvDrones, sysFilterAll, nil, 160, 244, types.OpPostMul, "postMul"},                // trackingSpeed mul trackingSpeedMultiplier
	{8114, sysRecvFighters, sysFilterSkill, []int{23069}, 2234, 1967, types.OpPostMul, "postMul"}, // fighterAbilityAttackMissileExplosionRadius mul aoeCloudSizeMultiplier [Fighters]
	{8114, sysRecvFighters, sysFilterSkill, []int{23069}, 2125, 1967, types.OpPostMul, "postMul"}, // fighterAbilityMissilesExplosionRadius mul aoeCloudSizeMultiplier [Fighters]
	{8114, sysRecvShip, sysFilterAll, nil, 265, 148, types.OpPostMul, ""},                         // armorHP mul armorHPMultiplier
	{8114, sysRecvCharges, sysFilterSkill, []int{3319}, 654, 1967, types.OpPostMul, "postMul"},    // aoeCloudSize mul aoeCloudSizeMultiplier [Missile Launcher Operation]
	{8114, sysRecvShip, sysFilterAll, nil, 274, 1492, types.OpPostPercent, "default"},             // shieldThermalDamageResonance boost shieldThermalDamageResistanceBonus
	{8114, sysRecvShip, sysFilterAll, nil, 270, 1467, types.OpPostPercent, "default"},             // armorThermalDamageResonance boost armorThermalDamageResistanceBonus
	{8114, sysRecvShip, sysFilterAll, nil, 110, 987, types.OpPostPercent, "default"},              // thermalDamageResonance boost thermalDamageResistanceBonus
	// 11445 systemSensorStrengthBonus
	{11445, sysRecvShip, sysFilterAll, nil, 211, 1851, types.OpPostPercent, "default"}, // scanGravimetricStrength boost sensorStrengthBonus
	{11445, sysRecvShip, sysFilterAll, nil, 209, 1851, types.OpPostPercent, "default"}, // scanLadarStrength boost sensorStrengthBonus
	{11445, sysRecvShip, sysFilterAll, nil, 210, 1851, types.OpPostPercent, "default"}, // scanMagnetometricStrength boost sensorStrengthBonus
	{11445, sysRecvShip, sysFilterAll, nil, 208, 1851, types.OpPostPercent, "default"}, // scanRadarStrength boost sensorStrengthBonus
	// 11946 systemSmallUpwellTurretDamage
	{11946, sysRecvModules, sysFilterSkill, []int{55034}, 64, 1493, types.OpPostMul, "default"}, // damageMultiplier mul smallWeaponDamageMultiplier [Small Vorton Projector]
	// 11947 systemUpwellAoeCloudSize
	{11947, sysRecvModules, sysFilterSkill, []int{55033}, 654, 1967, types.OpPostMul, "postMul"}, // aoeCloudSize mul aoeCloudSizeMultiplier [Vorton Projector Operation]
	// 11948 systemUpwellDamageMultiplier
	{11948, sysRecvModules, sysFilterSkill, []int{55033}, 64, 1482, types.OpPostMul, "postMul"}, // damageMultiplier mul damageMultiplierMultiplier [Vorton Projector Operation]
	// 11953 systemUpwellAoeVelocity
	{11953, sysRecvModules, sysFilterSkill, []int{55033}, 653, 1483, types.OpPostMul, "postMul"}, // aoeVelocity mul aoeVelocityMultiplier [Vorton Projector Operation]
	// 13098 systemCryostormOverloadBonus
	{13098, sysRecvModules, sysFilterGroup, []int{5140}, 6543, 6548, types.OpModAdd, ""}, // rigCryostormOverloadBonus increase systemCryostormOverloadBonus [Rig Synchronizer]
}

// SystemEffectNoPyfaHandler: effetti presenti sui beacon dell'SDE per cui pyfa non ha un handler in
// effects.py (nessun effetto in pyfa, quindi nessuno qui): 3698 dungeonMaxTargetingRangeShip,
// 3794 dungeonMaxVelocityModifier, 3795 dungeonMiningLaserDurationBonus, 3796 dungeonTurretTrackingBonus.
var SystemEffectNoPyfaHandler = []int{3698, 3794, 3795, 3796}

// SystemEffectHasRow: l'effetto ha almeno una riga in systemEffectRows (test di copertura dei beacon).
func SystemEffectHasRow(effectID int) bool {
	for i := range systemEffectRows {
		if systemEffectRows[i].effectID == effectID {
			return true
		}
	}
	return false
}

func sysEffMatches(row *systemEffectRow, item *ItemState) bool {
	switch row.filter {
	case sysFilterSkill:
		for _, id := range row.filterIDs {
			if ItemRequiresSkill(item, id) {
				return true
			}
		}
		return false
	case sysFilterGroup:
		return item.GroupID == row.filterIDs[0]
	case sysFilterHasAttr:
		return item.HasAttr(row.targetAttr)
	}
	return true
}

// ApplyLegacySystemEffect applica gli effetti del beacon scelto (beaconTypeID nil o 0 = nessuno). Va
// chiamato PRIMA di skill e moduli: in pyfa gli effetti del beacon girano a runTime 'early', prima degli
// effetti 'normal' che leggono gli attributi che modificano (bonus di surriscaldamento del Red Giant).
func ApplyLegacySystemEffect(ctx *FitContext, beaconTypeID *int) {
	if beaconTypeID == nil || *beaconTypeID == 0 {
		return
	}
	beacon, ok := ctx.Dataset.GetType(*beaconTypeID)
	if !ok {
		return
	}
	// new Map(attributes.map(a => [a.id, a.v])): l'ultimo vince; solo letture per chiave.
	beaconAttrs := map[int]float64{}
	for _, a := range beacon.Attributes {
		beaconAttrs[a.ID] = a.V
	}
	// getModifiedItemAttr di pyfa: attributo assente = defaultValue dell'SDE, poi 0.
	read := func(id int) float64 {
		if v, ok := beaconAttrs[id]; ok {
			return v
		}
		if a, ok := ctx.Dataset.Attributes.Get(id); ok {
			return a.DefaultValue
		}
		return 0
	}
	sourceID := fmt.Sprintf("beacon:%d", *beaconTypeID)

	for _, eRef := range beacon.Effects {
		for i := range systemEffectRows {
			row := &systemEffectRows[i]
			if row.effectID != eRef.ID {
				continue
			}
			value := read(row.sourceAttr)
			if row.operation == types.OpPostPercent {
				value = value / 100
			}
			var group *string
			if row.penaltyGroup != "" {
				g := fmt.Sprintf("%s:%d", row.penaltyGroup, row.targetAttr)
				group = &g
			}
			a := aff("module", sourceID, row.operation, value, group)
			// Bersaglio senza l'attributo: pyfa parte dal defaultValue SDE (__calculateValue), non da 0.
			base := 0.0
			if at, ok := ctx.Dataset.Attributes.Get(row.targetAttr); ok {
				base = at.DefaultValue
			}
			switch row.receiver {
			case sysRecvShip:
				ctx.Ship.AddAffliction(row.targetAttr, a, base)
			case sysRecvModules:
				for _, m := range ctx.Modules {
					if sysEffMatches(row, m) {
						m.AddAffliction(row.targetAttr, a, base)
					}
				}
			case sysRecvCharges:
				for _, m := range ctx.Modules {
					if m.Charge != nil && sysEffMatches(row, m.Charge) {
						m.Charge.AddAffliction(row.targetAttr, a, base)
					}
				}
			case sysRecvDrones:
				for _, d := range ctx.Drones {
					if sysEffMatches(row, d) {
						d.AddAffliction(row.targetAttr, a, base)
					}
				}
			case sysRecvFighters:
				for _, f := range ctx.Fighters {
					if sysEffMatches(row, f) {
						f.AddAffliction(row.targetAttr, a, base)
					}
				}
			}
		}
	}
}

// ApplyLegacyFighterAbilities: abilita' passive dei fighter (AB, MWD, Evasive Maneuvers).
func ApplyLegacyFighterAbilities(ctx *FitContext) {
	for _, fighter := range ctx.Fighters {
		pp := func(attr int, pct float64, g *string) {
			fighter.AddAffliction(attr, aff("fighter", fighter.ID, types.OpPostPercent, pct/100, g), 0)
		}
		if fighter.EffectIDs.Has(fighterAbEffectId) {
			speedPct := fighter.GetFinal(attrFighterAbSpeedBonus, 0)
			if speedPct != 0 {
				pp(attrMaxVelocity, speedPct, defGroup(attrMaxVelocity))
			}
		}
		if fighter.EffectIDs.Has(fighterMwdEffectId) {
			speedPct := fighter.GetFinal(attrFighterMwdSpeedBonus, 0)
			if speedPct != 0 {
				pp(attrMaxVelocity, speedPct, defGroup(attrMaxVelocity))
			}
			sigPct := fighter.GetFinal(attrFighterMwdSigBonus, 0)
			if sigPct != 0 {
				pp(attrSignatureRadius, sigPct, defGroup(attrSignatureRadius))
			}
		}
		if fighter.EffectIDs.Has(fighterEvasiveEffectId) {
			speedPct := fighter.GetFinal(attrFighterEvasiveSpeedBonus, 0)
			if speedPct != 0 {
				pp(attrMaxVelocity, speedPct, defGroup(attrMaxVelocity))
			}
			sigPct := fighter.GetFinal(attrFighterEvasiveSigBonus, 0)
			if sigPct != 0 {
				pp(attrSignatureRadius, sigPct, defGroup(attrSignatureRadius))
			}
			resonances := [4][2]int{
				{attrFighterEvasiveEmRes, attrShieldEmReso},
				{attrFighterEvasiveThmRes, attrShieldThmReso},
				{attrFighterEvasiveKinRes, attrShieldKinReso},
				{attrFighterEvasiveExpRes, attrShieldExpReso},
			}
			for _, p := range resonances {
				mul := fighter.GetFinal(p[0], 0)
				if mul == 0 || mul == 1 {
					continue
				}
				fighter.AddAffliction(p[1], aff("fighter", fighter.ID, types.OpPostMul, mul, defGroup(p[1])), 0)
			}
		}
	}
}

// DisintegratorSpoolBonus: bonus di danno al grado di spool dato.
func DisintegratorSpoolBonus(maxBonus, spoolPercent float64) float64 {
	if maxBonus <= 0 {
		return 0
	}
	p := jsmath.Max(0, jsmath.Min(1, spoolPercent))
	return maxBonus * p
}

// DisintegratorCyclesToFullSpool: cicli per arrivare a spool pieno.
func DisintegratorCyclesToFullSpool(maxBonus, bonusPerCycle float64) float64 {
	if maxBonus <= 0 || bonusPerCycle <= 0 {
		return 0
	}
	return math.Ceil(maxBonus / bonusPerCycle)
}

// ApplyLegacyDisintegratorSpool: spool dei disintegratori Triglavian (effetto 6995).
func ApplyLegacyDisintegratorSpool(ctx *FitContext, spoolPercent float64) {
	p := jsmath.Max(0, jsmath.Min(1, spoolPercent))
	if p <= 0 {
		return
	}
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		if !mod.EffectIDs.Has(disintegratorEffectId) {
			continue
		}
		if !mod.HasAttr(attrDmgMultBonusMax) {
			continue
		}
		maxBonus := mod.GetFinal(attrDmgMultBonusMax, 0)
		if maxBonus <= 0 {
			continue
		}
		mod.AddAffliction(attrDamageMultiplier, aff("module", mod.ID, types.OpPostPercent, p*maxBonus, nil), 0)
	}
}

// pyRound3 = `round(x, 3)` di Python: valore binario esatto arrotondato a 3 decimali, pari in caso di
// parità esatta. strconv 'f' arrotonda allo stesso modo (pyRound3 nel TS lo ricostruisce da toFixed).
func pyRound3(x float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', 3, 64), 64)
	return v
}

// ApplyLegacyRAH: hardener reattivi, Reactive Armor Hardener (effetto 4928) e Reactive Shield Hardener
// (effetto 13096, stesso algoritmo sulle risonanze shield): simula il ciclo di adattamento contro il
// profilo di danno e applica la media delle resistenze del ciclo come PreMul alla nave.
func ApplyLegacyRAH(ctx *FitContext, damageProfile *types.DamageProfile) {
	// pyfa guarda prima l'override del modulo, poi il profilo del fit: la distribuzione a mano vale anche
	// senza profilo (reactive_hardener.go).
	adapt := damageProfile != nil &&
		damageProfile.Em+damageProfile.Thermal+damageProfile.Kinetic+damageProfile.Explosive > 0
	for _, mod := range ctx.Modules {
		if !activeOrOverload(mod) {
			continue
		}
		layer := -1
		for i := range reactiveHardenerLayers {
			if mod.EffectIDs.Has(reactiveHardenerLayers[i].effectID) {
				layer = i
				break
			}
		}
		if layer < 0 {
			continue
		}
		res := reactiveHardenerLayers[layer].resonances
		if applyManualReactive(ctx, mod, res) || !adapt {
			continue
		}
		ship := ctx.Ship

		// Danno ricevuto per tipo con le resistenze correnti della nave (senza la RAH).
		baseDamageTaken := [4]float64{
			damageProfile.Em * ship.GetFinal(res[0], 1),
			damageProfile.Thermal * ship.GetFinal(res[1], 1),
			damageProfile.Kinetic * ship.GetFinal(res[2], 1),
			damageProfile.Explosive * ship.GetFinal(res[3], 1),
		}
		resistanceShift := orElse(mod.GetFinal(attrRahResistanceShift, 0), 6) / 100
		rahResistance := [4]float64{
			getBaseOr(mod, res[0], 1),
			getBaseOr(mod, res[1], 1),
			getBaseOr(mod, res[2], 1),
			getBaseOr(mod, res[3], 1),
		}

		var cycles [][4]float64
		loopStart := -1
		for cycle := 0; cycle < 50; cycle++ {
			// [indice, danno, resistenza]
			tuples := [4][3]float64{
				{0, baseDamageTaken[0] * rahResistance[0], rahResistance[0]},
				{3, baseDamageTaken[3] * rahResistance[3], rahResistance[3]},
				{2, baseDamageTaken[2] * rahResistance[2], rahResistance[2]},
				{1, baseDamageTaken[1] * rahResistance[1], rahResistance[1]},
			}
			sort.SliceStable(tuples[:], func(i, j int) bool {
				return jsmath.CmpResult(tuples[i][1]-tuples[j][1]) < 0
			})

			var change0, change1, change2, change3 float64
			if tuples[2][1] == 0 {
				change0 = 1 - tuples[0][2]
				change1 = 1 - tuples[1][2]
				change2 = 1 - tuples[2][2]
				change3 = -(change0 + change1 + change2)
			} else if tuples[1][1] == 0 {
				change0 = 1 - tuples[0][2]
				change1 = 1 - tuples[1][2]
				change2 = -(change0 + change1) / 2
				change3 = -(change0 + change1) / 2
			} else {
				change0 = jsmath.Min(resistanceShift, 1-tuples[0][2])
				change1 = jsmath.Min(resistanceShift, 1-tuples[1][2])
				change2 = -(change0 + change1) / 2
				change3 = -(change0 + change1) / 2
			}
			rahResistance[int(tuples[0][0])] = tuples[0][2] + change0
			rahResistance[int(tuples[1][0])] = tuples[1][2] + change1
			rahResistance[int(tuples[2][0])] = tuples[2][2] + change2
			rahResistance[int(tuples[3][0])] = tuples[3][2] + change3

			// Cerca un ciclo gia' visto (a meno della tolleranza): da li' inizia il loop.
			const tolerance = 1e-6
			for i := 0; i < len(cycles); i++ {
				v := cycles[i]
				if math.Abs(rahResistance[0]-v[0]) <= tolerance &&
					math.Abs(rahResistance[1]-v[1]) <= tolerance &&
					math.Abs(rahResistance[2]-v[2]) <= tolerance &&
					math.Abs(rahResistance[3]-v[3]) <= tolerance {
					loopStart = i
					break
				}
			}
			if loopStart >= 0 {
				break
			}
			cycles = append(cycles, rahResistance)
		}

		var loopCycles [][4]float64
		if loopStart >= 0 {
			loopCycles = cycles[loopStart:]
		} else {
			start := len(cycles) - 20
			if start < 0 {
				start = 0
			}
			loopCycles = cycles[start:]
		}
		if len(loopCycles) == 0 {
			continue
		}

		avg := [4]float64{0, 0, 0, 0}
		for _, c := range loopCycles {
			avg[0] += c[0]
			avg[1] += c[1]
			avg[2] += c[2]
			avg[3] += c[3]
		}
		// pyfa arrotonda il profilo medio a 3 decimali (`round(x, 3)`) prima di applicarlo; un profilo
		// che cicla senza fermarsi (Reactive Shield Hardener con hardener EM + Multispectrum) altrimenti
		// leggeva ~0,02 pp di resistenza shield diversa dall'oracolo.
		for i := 0; i < 4; i++ {
			avg[i] = pyRound3(avg[i] / float64(len(loopCycles)))
		}

		targets := [4][2]float64{
			{avg[0], float64(res[0])},
			{avg[1], float64(res[1])},
			{avg[2], float64(res[2])},
			{avg[3], float64(res[3])},
		}
		for _, p := range targets {
			factor, tgtAttr := p[0], int(p[1])
			ctx.Ship.AddAffliction(tgtAttr, aff("module", mod.ID, types.OpPreMul, factor, defGroup(tgtAttr)), 0)
		}
		mod.Reactive = &types.ReactiveHardenerState{Em: 1 - avg[0], Thermal: 1 - avg[1], Kinetic: 1 - avg[2], Explosive: 1 - avg[3]}
	}
}

// ApplyLegacySubsystemSlots: gli slot/hardpoint dei subsystem T3C si sommano alla nave.
func ApplyLegacySubsystemSlots(ctx *FitContext) {
	for _, sub := range ctx.Subsystems {
		for _, p := range subsystemSlotBonusMap {
			sourceAttr, targetAttr := p[0], p[1]
			bonus := getBaseOr(sub, sourceAttr, 0)
			if bonus == 0 {
				continue
			}
			ctx.Ship.AddAffliction(targetAttr, aff("subsystem", sub.ID, types.OpModAdd, bonus, nil), 0)
		}
	}
}

// subsystemAddPassiveEffects: (effectID, srcAttr, tgtAttr, nome descrittivo).
var subsystemAddPassiveEffects = []struct {
	effectID, srcAttr, tgtAttr int
	name                       string
}{
	{3831, 263, 263, "shieldCapacity"},
	{3771, 1159, 265, "armorHP"},
	{6920, 2688, 9, "structureHP"},
	{3810, 2689, 38, "cargoCapacity"},
	{3811, 482, 482, "capacitorCapacity"},
	{3808, 552, 552, "signatureRadius"},
}

// LegacyHandledEffectIds: effetti rivendicati da gestori hardcoded, che il dispatcher generico salta
// (LEGACY_HANDLED_PASSIVE_ADD_EFFECTS, poi LEGACY_HANDLED_HARDCODED_EFFECTS).
var LegacyHandledEffectIds = newLegacyHandled()

func newLegacyHandled() *intSet {
	s := newIntSet(nil)
	for _, e := range subsystemAddPassiveEffects {
		s.Add(e.effectID)
	}
	for _, id := range legacyHandledHardcodedEffects.Values() {
		s.Add(id)
	}
	return s
}

// ApplyLegacySubsystemAddPassive: bonus "AddPassive" dei subsystem T3C (HP, capacita', ecc.).
func ApplyLegacySubsystemAddPassive(ctx *FitContext) {
	for _, sub := range ctx.Subsystems {
		for _, e := range subsystemAddPassiveEffects {
			if !sub.EffectIDs.Has(e.effectID) {
				continue
			}
			value := getBaseOr(sub, e.srcAttr, 0)
			if value == 0 {
				continue
			}
			ctx.Ship.AddAffliction(e.tgtAttr, aff("subsystem", sub.ID, types.OpModAdd, value, nil), 0)
		}
	}
}

// resolveSkillTargets: i bersagli di un modificatore di skill (sorgente = il personaggio).
func resolveSkillTargets(mi *types.SdeModifierInfo, ctx *FitContext) []*ItemState {
	return ctx.TargetsForModifier(mi, ctx.Character, nil)
}
