// Porting letterale di src/engine.ts, prima meta': costruzione degli item e applicazione di tutti i
// modificatori (fino ai report di proiezione). Le statistiche derivate e ComputeFit stanno in
// fitengine/compute.go (internal/derived importa questo package: niente cicli).
package engine

import (
	"fmt"
	"strconv"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/jsmath"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/omap"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// ComputeFitOptions e' ComputeFitOptions (nil / assente dove il TS ha `?`).
type ComputeFitOptions struct {
	SkillProfile              *types.SkillProfile
	DamageProfile             *types.DamageProfile
	TargetProfile             *types.TargetProfile
	Projected                 []types.ProjectedSource
	ProjectedSkillLevels      *omap.Map[int, float64]
	SpoolPercent              *float64
	DisintegratorSpoolPercent *float64
	SystemEffectTypeID        *int
	// CommandLinks: link di comando generici (la "lista burst" di pyfa), applicati dopo i fit comando.
	CommandLinks []types.CommandLink
	// CommandFits: fit comando interi (calcolati prima, i loro burst entrano prima dei link).
	CommandFits []types.CommandFit
	// ProjectedFits: fit interi proiettati sul fit (dopo i Projected singoli).
	ProjectedFits []types.ProjectedFit
	// BuildProjectionReport e' buildProjectionReport (effects/ewar.ts): iniettato da fitengine perche'
	// internal/effects dipende da internal/engine (niente cicli).
	BuildProjectionReport func(source *ItemState, ctx *FitContext) ProjectedEffectReport
}

type ProjectedEffectReport = types.ProjectedEffectReport

const (
	attrImplantness = 331
	attrBoosterness = 1087
)

// syntheticCharacterType e' SYNTHETIC_CHARACTER_TYPE: il personaggio non ha un type nell'SDE.
var syntheticCharacterType = types.SdeType{ID: -1, Name: "Character", GroupID: -1, CategoryID: -1,
	Attributes: []types.SdeTypeAttr{}, Effects: []types.SdeTypeEffect{}}

type slotItem struct {
	slot float64
	item *ItemState
}

// dropSlotCollisions tiene il PRIMO item di ogni slot e scarta gli altri.
func dropSlotCollisions(entries []slotItem) []*ItemState {
	taken := omap.NewSet[float64]()
	var out []*ItemState
	for _, e := range entries {
		if taken.Has(e.slot) {
			continue
		}
		taken.Add(e.slot)
		out = append(out, e.item)
	}
	return out
}

// FitState e' lo stato del fit dopo l'applicazione dei modificatori.
type FitState struct {
	Fit               *types.Fit
	Ctx               *FitContext
	Ship              *ItemState
	Character         *ItemState
	Mode              *ItemState
	Modules           []*ItemState
	Drones            []*ItemState
	Fighters          []*ItemState
	Implants          []*ItemState
	Boosters          []*ItemState
	Subsystems        []*ItemState
	ProjectionReports []ProjectedEffectReport
	// CommandBonuses: i buff di comando applicati (derived.commandBonuses).
	CommandBonuses []types.CommandBonus
	// IncomingReps: riparazioni remote ricevute dalle sorgenti proiettate (derived.incomingReps).
	IncomingReps []IncomingRep
}

func hasCharge(id *int) bool { return id != nil && *id != 0 }

func projectedModule(ps *types.ProjectedSource, dataset *types.FittingDataset) (*ItemState, bool) {
	t, ok := dataset.GetType(ps.TypeID)
	if !ok {
		return nil, false
	}
	var chargeType *types.SdeType
	if hasCharge(ps.ChargeTypeID) {
		if ct, ok := dataset.GetType(*ps.ChargeTypeID); ok {
			chargeType = ct
		}
	}
	return MakeModuleState(&types.FitModule{
		ID: ps.ID, TypeID: ps.TypeID, SlotType: types.SlotHI, Position: 0, State: ps.State,
		ChargeTypeID: ps.ChargeTypeID, Mutator: ps.Mutator,
	}, t, chargeType), true
}

// droneActiveCount: droni attivi dello stack (0 se lo stack non c'e').
func droneActiveCount(fit *types.Fit, id string) int {
	for i := range fit.Drones {
		if fit.Drones[i].ID == id {
			return int(fit.Drones[i].CountActive)
		}
	}
	return 0
}

// fighterCount: il count dello squadrone nel fit (0 se non c'e').
func fighterCount(fit *types.Fit, id string) float64 {
	for i := range fit.Fighters {
		if fit.Fighters[i].ID == id {
			return fit.Fighters[i].Count
		}
	}
	return 0
}

// projectedFitState: un fit proiettato attivo, gia' calcolato.
type projectedFitState struct {
	index           int
	st              *FitState
	amount          int
	projectionRange *float64
}

// projectionReportsFor: i rapporti di una sorgente proiettata attiva (RR in entrata, guerra del capacitore,
// ECM, poi quello generico iniettato da fitengine); fighterReports prima. sourceFitIndex nil = Projected
// singolo.
func projectionReportsFor(item *ItemState, distance *float64, ctx *FitContext, opts *ComputeFitOptions, sourceFitIndex *int, drains []IncomingCapDrain) []ProjectedEffectReport {
	var out []ProjectedEffectReport
	add := func(r ProjectedEffectReport) {
		if sourceFitIndex != nil {
			v := *sourceFitIndex
			r.SourceFitIndex = &v
		}
		out = append(out, r)
	}
	for _, fr := range ApplyLegacyFighterProjection(item, ctx) {
		ps := fr.PerSecond
		add(ProjectedEffectReport{TypeID: fr.TypeID, Kind: fr.Kind, PerSecond: &ps, Summary: fr.Summary})
	}
	if rep := BuildRemoteRepReport(item, distance, ctx); rep != nil {
		kind := "REMOTE_REP_HULL"
		if rep.Layer == "SHIELD" {
			kind = "REMOTE_REP_SHIELD"
		} else if rep.Layer == "ARMOR" {
			kind = "REMOTE_REP_ARMOR"
		}
		per := rep.PerSecond
		add(ProjectedEffectReport{TypeID: item.TypeID, Kind: kind, PerSecond: &per,
			Summary: rep.Layer + " rep incoming: " + jsmath.ToFixed(rep.PerSecond, 1) + " HP/s"})
		return out
	}
	if cap := BuildCapWarfareReport(item, distance, ctx); cap != nil {
		// Il valore e' quello che entra nel capSim (resistenza, signature, portata come pyfa).
		cap.PerSecond = CapWarfareFromDrains(drains)
		sign := "injection"
		if cap.PerSecond >= 0 {
			sign = "drain"
		}
		per := cap.PerSecond
		abs := cap.PerSecond
		if abs < 0 {
			abs = -abs
		}
		add(ProjectedEffectReport{TypeID: item.TypeID, Kind: cap.Kind, PerSecond: &per,
			Summary: "Cap " + sign + ": " + jsmath.ToFixed(abs, 1) + " GJ/s"})
		return out
	}
	if jam, ok := BuildEcmProjectionReport(item, distance, ctx); ok {
		j := jam
		add(ProjectedEffectReport{TypeID: item.TypeID, Kind: "ECM", JamChance: &j,
			Summary: "Per-cycle jam chance " + jsmath.ToFixed(jam*100, 1) + "%"})
		return out
	}
	if opts.BuildProjectionReport != nil {
		add(opts.BuildProjectionReport(item, ctx))
	}
	return out
}

// AllVSkillProfile: ogni skill del dataset a V (il personaggio di default di un fit annidato, come l'oracolo).
func AllVSkillProfile(dataset *types.FittingDataset) *types.SkillProfile {
	skills := omap.New[int, int]()
	bucket := &dataset.TypesByBucket[types.BucketSkills]
	for i := 0; i < bucket.Len(); i++ {
		id, _ := bucket.At(i)
		skills.Set(id, 5)
	}
	return &types.SkillProfile{Name: "All V", IsDefault: true, Source: "preset", Skills: skills}
}

// nestedState calcola un fit annidato (comando o proiettato) da solo: le sue skill (default All V), nessuna
// altra opzione del fit principale, nessun annidamento ulteriore (pyfa non segue i command/projected di un
// fit calcolato in CalcType.COMMAND/PROJECTED).
func nestedState(fit *types.Fit, sp *types.SkillProfile, dataset *types.FittingDataset, opts *ComputeFitOptions) (*FitState, error) {
	if sp == nil {
		sp = AllVSkillProfile(dataset)
	}
	return ApplyModifiers(fit, dataset, &ComputeFitOptions{SkillProfile: sp, BuildProjectionReport: opts.BuildProjectionReport})
}

// ApplyModifiers e' la prima parte di computeFit: costruisce gli item e applica, nell'ordine del TS,
// skill, nave, subsystem, bonus del personaggio, moduli, droni, fighter, mode, gestori legacy e
// proiezioni.
func ApplyModifiers(fit *types.Fit, dataset *types.FittingDataset, opts *ComputeFitOptions) (*FitState, error) {
	shipType, ok := dataset.GetType(fit.ShipTypeID)
	if !ok {
		return nil, fmt.Errorf("computeFit: unknown ship typeID %d", fit.ShipTypeID)
	}

	// Fit comando: pyfa li calcola PRIMA del fit (CalcType.COMMAND), ognuno da solo; i loro burst attivi e
	// caricati entrano in commandBonuses nell'ordine della lista.
	var commandFitBursts []CommandFitBursts
	for i := range opts.CommandFits {
		cf := &opts.CommandFits[i]
		if !cf.Active {
			continue
		}
		bst, err := nestedState(&cf.Fit, cf.SkillProfile, dataset, opts)
		if err != nil {
			return nil, fmt.Errorf("commandFits[%d]: %w", i, err)
		}
		commandFitBursts = append(commandFitBursts, CommandFitBursts{Index: i, Bursts: CollectBursts(bst.Ctx.Modules)})
	}
	// Fit proiettati: calcolati da soli anche loro (in pyfa il calcolo locale del proiettore non dipende dal
	// bersaglio); si applicano al passo 6.
	var projectedFits []projectedFitState
	for i := range opts.ProjectedFits {
		pf := &opts.ProjectedFits[i]
		if !pf.Active || pf.Amount < 1 {
			continue
		}
		pst, err := nestedState(&pf.Fit, pf.SkillProfile, dataset, opts)
		if err != nil {
			return nil, fmt.Errorf("projectedFits[%d]: %w", i, err)
		}
		tag := "fit:" + strconv.Itoa(i)
		for _, group := range [][]*ItemState{pst.Modules, pst.Drones, pst.Fighters} {
			for _, it := range group {
				it.ProjectedFrom = tag
			}
		}
		projectedFits = append(projectedFits, projectedFitState{index: i, st: pst, amount: pf.Amount,
			projectionRange: pf.ProjectionRange})
	}

	ship := MakeShipState(shipType)
	character := MakeCharacterState(&syntheticCharacterType)

	var modules []*ItemState
	for i := range fit.Modules {
		fm := &fit.Modules[i]
		t, ok := dataset.GetType(fm.TypeID)
		if !ok {
			continue
		}
		var charge *types.SdeType
		if hasCharge(fm.ChargeTypeID) {
			if ct, ok := dataset.GetType(*fm.ChargeTypeID); ok {
				charge = ct
			}
		}
		modules = append(modules, MakeModuleState(fm, t, charge))
	}
	var drones []*ItemState
	for i := range fit.Drones {
		fd := &fit.Drones[i]
		if t, ok := dataset.GetType(fd.TypeID); ok {
			drones = append(drones, MakeDroneState(fd, t))
		}
	}
	var fighters []*ItemState
	for i := range fit.Fighters {
		ff := &fit.Fighters[i]
		if t, ok := dataset.GetType(ff.TypeID); ok {
			fighters = append(fighters, MakeFighterState(ff, t))
		}
	}
	// Due impianti nello stesso slot non possono coesistere: si tiene il primo.
	var implantEntries []slotItem
	for i := range fit.Implants {
		fi := &fit.Implants[i]
		if t, ok := dataset.GetType(fi.TypeID); ok {
			slot := fi.Slot
			if v, ok := skillAttr(t, attrImplantness); ok {
				slot = v
			}
			implantEntries = append(implantEntries, slotItem{slot, MakeImplantState(fi, t)})
		}
	}
	implants := dropSlotCollisions(implantEntries)
	var boosterEntries []slotItem
	for i := range fit.Boosters {
		fb := &fit.Boosters[i]
		if t, ok := dataset.GetType(fb.TypeID); ok {
			slot := fb.Slot
			if v, ok := skillAttr(t, attrBoosterness); ok {
				slot = v
			}
			boosterEntries = append(boosterEntries, slotItem{slot, MakeBoosterState(fb, t)})
		}
	}
	boosters := dropSlotCollisions(boosterEntries)
	var subsystems []*ItemState
	for i := range fit.Subsystems {
		fs := &fit.Subsystems[i]
		if t, ok := dataset.GetType(fs.TypeID); ok {
			subsystems = append(subsystems, MakeSubsystemState(fs, t))
		}
	}

	// Modo T3D/T3C: quello del fit, altrimenti quello di default per la nave.
	var mode *ItemState
	var modeTypeID int
	hasMode := false
	if fit.ModeTypeID != nil {
		modeTypeID, hasMode = *fit.ModeTypeID, true
	} else if id, ok := DefaultModeTypeIDFor(shipType, dataset); ok {
		modeTypeID, hasMode = id, true
	}
	if hasMode {
		if t, ok := dataset.GetType(modeTypeID); ok {
			mode = MakeModeState(modeTypeID, t)
		}
	}

	// Il range di controllo droni parte dal default SDE (20 km se assente).
	droneControlDefault := 20000.0
	if a, ok := dataset.Attributes.Get(AttrDroneControlRange); ok {
		droneControlDefault = a.DefaultValue
	}
	ship.Attr(AttrDroneControlRange, droneControlDefault)

	setSchema := func(it *ItemState) {
		if it == nil {
			return
		}
		it.AttrSchema = &dataset.Attributes
		if it.Charge != nil {
			it.Charge.AttrSchema = &dataset.Attributes
		}
	}
	setSchema(ship)
	setSchema(character)
	setSchema(mode)
	for _, group := range [][]*ItemState{modules, drones, fighters, implants, boosters, subsystems} {
		for _, it := range group {
			setSchema(it)
		}
	}

	// Skill: Object.entries di un oggetto a chiavi intere -> id ascendente (gia' cosi' in SkillProfile).
	skillLevels := omap.New[int, float64]()
	if opts.SkillProfile != nil && opts.SkillProfile.Skills != nil {
		for i := 0; i < opts.SkillProfile.Skills.Len(); i++ {
			k, v := opts.SkillProfile.Skills.At(i)
			skillLevels.Set(k, float64(v))
		}
	}

	disintegratorSpool := 1.0
	if opts.DisintegratorSpoolPercent != nil {
		disintegratorSpool = *opts.DisintegratorSpoolPercent
	}
	ctx := NewFitContext(FitContextInit{
		Ship: ship, Character: character, SkillLevels: skillLevels, Modules: modules, Drones: drones,
		Fighters: fighters, Implants: implants, Boosters: boosters, Subsystems: subsystems, Mode: mode,
		SkillProfile: opts.SkillProfile, Dataset: dataset, DisintegratorSpoolPercent: disintegratorSpool,
	})

	// 0. Effetti di sistema (beacon): in pyfa runTime 'early', prima degli effetti 'normal' di skill, nave e
	// moduli che leggono gli attributi che modificano (es. overload* del Red Giant letti dal surriscaldamento).
	ApplyLegacySystemEffect(ctx, opts.SystemEffectTypeID)

	// 1. Skill, nave e subsystem.
	ApplySkills(ctx, dataset)
	ApplySourceItem(ship, ctx, dataset, PassAll)
	for _, s := range subsystems {
		ApplySourceItem(s, ctx, dataset, PassAll)
	}
	ApplyLegacySubsystemSlots(ctx)
	ApplyLegacySubsystemAddPassive(ctx)

	// 2. Pre-passata EffectStopper dalle sorgenti proiettate.
	if len(opts.Projected) > 0 {
		var earlyProjected []*ItemState
		for i := range opts.Projected {
			if it, ok := projectedModule(&opts.Projected[i], dataset); ok {
				earlyProjected = append(earlyProjected, it)
			}
		}
		ctx.StoppedLocalEffectIDs = CollectEffectStoppers(earlyProjected, dataset)
	}

	// 3. Lato personaggio: prima i bonus fra pari, poi quelli in uscita.
	var charSide []*ItemState
	charSide = append(charSide, implants...)
	charSide = append(charSide, boosters...)
	for _, it := range charSide {
		ApplySourceItem(it, ctx, dataset, PassPeer)
	}
	for _, it := range charSide {
		ApplySourceItem(it, ctx, dataset, PassOutgoing)
	}

	// 4. Effetti a runTime earliest, cariche prima dei moduli, poi moduli, droni, fighter, mode.
	for _, m := range modules {
		ApplySourceItem(m, ctx, dataset, PassEarliest)
	}
	for _, m := range modules {
		if m.Charge != nil {
			ApplySourceItem(m.Charge, ctx, dataset, PassAll)
		}
	}
	for _, m := range modules {
		ApplySourceItem(m, ctx, dataset, PassAll)
	}
	for _, d := range drones {
		ApplySourceItem(d, ctx, dataset, PassAll)
	}
	for _, f := range fighters {
		ApplySourceItem(f, ctx, dataset, PassAll)
	}
	if mode != nil {
		ApplySourceItem(mode, ctx, dataset, PassAll)
	}

	// 5. Gestori legacy.
	spool := 1.0
	if opts.SpoolPercent != nil {
		spool = *opts.SpoolPercent
	}
	// Niente gestore di overload: i bonus dei moduli in OVERLOAD sono gli effetti dogma di categoria 5
	// (overloadSelf*, applicati sopra con lo stacking pyfa); riapplicarli qui li raddoppiava.
	// Command burst prima dei prop mod: pyfa applica i command boost a fine runTime 'normal', AB/MWD sono
	// 'late' e leggono speedFactor gia' modificato (Rapid Deployment).
	commandBonuses := ApplyLegacyCommandBursts(ctx, commandFitBursts, opts.CommandLinks)
	ApplyLegacyPropMods(ctx)
	ApplyLegacyEntosisLink(ctx)
	ApplyLegacyCapitalEhe(ctx)
	ApplyLegacyHicBubble(ctx)
	ApplyLegacyMjdSigBloom(ctx)
	ApplyLegacyCapBoosterInjection(ctx)
	ApplyLegacyDoomsdaySelfEffects(ctx)
	ApplyLegacyBastion(ctx)
	ApplyLegacyMutadaptiveSpool(ctx, spool)
	ApplyLegacyRookieMiningDrone(ctx)
	ApplyLegacyMiningDrone(ctx)
	ApplyLegacyDisintegratorSpool(ctx, disintegratorSpool)
	ApplyLegacyFighterAbilities(ctx)
	ApplyLegacyRAH(ctx, opts.DamageProfile)

	// 6. Sorgenti proiettate sul fit: prima i Projected singoli (item nudi), poi i fit proiettati (item gia'
	// calcolati con le skill e i bonus del proiettore), come pyfa: projectedModules nel ciclo locale,
	// projectedFits dopo il calcolo locale completo (CalcType.PROJECTED).
	var projectionReports []ProjectedEffectReport
	var incomingReps []IncomingRep
	offensiveModifiersDisallowed := ctx.Ship.GetFinal(872, 0) > 0
	if len(opts.Projected) > 0 {
		previousTarget := ctx.Target
		ctx.Target = ctx.Ship
		for i := range opts.Projected {
			ps := &opts.Projected[i]
			projectedItem, ok := projectedModule(ps, dataset)
			if !ok {
				continue
			}
			ctx.ProjectedSources = append(ctx.ProjectedSources, projectedItem)
			if projectedItem.State == types.StateActive || projectedItem.State == types.StateOverload {
				isFriendly := projectedItem.EffectIDs.Has(6427) || projectedItem.EffectIDs.Has(6428)
				if !isFriendly && offensiveModifiersDisallowed {
					continue
				}
				ApplySourceItem(projectedItem, ctx, dataset, PassAll)
				if projectedItem.Charge != nil {
					ApplySourceItem(projectedItem.Charge, ctx, dataset, PassAll)
				}
				ApplyLegacyProjectionEwar(projectedItem, ps.ProjectionRange, ctx)
				incomingReps = append(incomingReps, CollectIncomingReps(projectedItem, ps.ProjectionRange, ctx)...)
				drains := CollectIncomingCapDrains(projectedItem, ps.ProjectionRange, ctx, true, 0)
				ctx.IncomingCapDrains = append(ctx.IncomingCapDrains, drains...)
				projectionReports = append(projectionReports, projectionReportsFor(projectedItem, ps.ProjectionRange, ctx, opts, nil, drains)...)
			}
		}
		ctx.Target = previousTarget
	}
	if len(projectedFits) > 0 {
		previousTarget := ctx.Target
		ctx.Target = ctx.Ship
		zero := 0.0
		for _, pf := range projectedFits {
			idx := pf.index
			apply := func(src *ItemState, distance *float64, squadron float64) {
				if src.State != types.StateActive && src.State != types.StateOverload {
					return
				}
				isFriendly := src.EffectIDs.Has(6427) || src.EffectIDs.Has(6428)
				if !isFriendly && offensiveModifiersDisallowed {
					return
				}
				ApplySourceItem(src, ctx, dataset, PassProjected)
				ApplyLegacyProjectionEwar(src, distance, ctx)
				incomingReps = append(incomingReps, CollectIncomingReps(src, distance, ctx)...)
				drains := CollectIncomingCapDrains(src, distance, ctx, false, squadron)
				ctx.IncomingCapDrains = append(ctx.IncomingCapDrains, drains...)
				projectionReports = append(projectionReports, projectionReportsFor(src, distance, ctx, opts, &idx, drains)...)
			}
			// pyfa __runProjectionEffects: droni e fighter a portata 0, poi i moduli alla portata della
			// proiezione, ognuno ripetuto amount volte.
			for c := 0; c < pf.amount; c++ {
				// Droni: ogni effetto per drone attivo (pyfa: amountActive volte, effetti non 'grouped').
				for _, d := range pf.st.Drones {
					for k := 0; k < droneActiveCount(pf.st.Fit, d.ID); k++ {
						apply(d, &zero, 0)
					}
				}
				for _, f := range pf.st.Fighters {
					apply(f, &zero, FighterSquadronAmount(f, fighterCount(pf.st.Fit, f.ID)))
				}
				for _, m := range pf.st.Modules {
					apply(m, pf.projectionRange, 0)
				}
			}
		}
		ctx.Target = previousTarget
	}

	return &FitState{
		Fit: fit, Ctx: ctx, Ship: ship, Character: character, Mode: mode, Modules: modules, Drones: drones,
		Fighters: fighters, Implants: implants, Boosters: boosters, Subsystems: subsystems,
		ProjectionReports: projectionReports, CommandBonuses: commandBonuses, IncomingReps: incomingReps,
	}, nil
}

// SnapshotMap e' snapshotMap: attributi di un item con il valore calcolato SENZA tetti (ma.compute()).
func SnapshotMap(item *ItemState) *omap.Map[int, ComputedAttribute] {
	out := omap.New[int, ComputedAttribute]()
	for i := 0; i < item.Attrs.Len(); i++ {
		id, ma := item.Attrs.At(i)
		final := ma.Compute(nil)
		out.Set(id, ComputedAttribute{ID: id, Base: ma.Base, Final: final, Afflictions: ma.Afflictions})
	}
	return out
}
