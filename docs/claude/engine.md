# Engine

Leggi se tocchi `fitengine/` o `internal/`. Ogni modifica di comportamento va anche in eve-fit-engine
(twin.md). Percorsi relativi alla root del repo.

## Cosa è
Motore fitting **a parità con Pyfa**: `fitengine.ComputeFit(fit, dataset, opts)` → `ComputedFit`
(`Derived`: offense, defense, capacitor, tank, navigation, targeting, drones, projected, structure).
GPL-3.0-or-later, derivato dichiarato di pyfa `eos` (porting diretto ammesso).
- `fitengine` non usa fs né rete: il dataset si inietta. `fitengine/bundle` incorpora `data/`
  (`go:embed`) e offre `LoadBundledDataset`, `BuildAllVSkillProfile`, `ComputeFromEft`.
- Sotto-package pubblici: `eft` (parse/format), `export`, `checks`, `profiles`; `EncodeJSON` riproduce il
  JSON del TS campo per campo (tag `encode:"null"` = campo nil emesso come null).

## Architettura (`internal/`)
- `engine/engine.go` (`computeFit`): effetti di sistema (beacon, runTime 'early' di pyfa: prima di chi legge gli
  attributi che toccano, es. overload* del Red Giant) → skill → nave → subsystem → impianti/booster (peer, poi outgoing) →
  pass `earliest` dei moduli → cariche (PRIMA del loro modulo: script/cristalli) → moduli → droni →
  fighter → mode → gestori legacy → derive. Le letture sono EAGER (quelle di pyfa lazy): una sorgente va
  applicata dopo tutto ciò che modifica gli attributi che inoltra (impianti 'Xyston' prima dei rig;
  `RuntimeEarliestEffectIds` = Rig Synchronizer per tutti i moduli prima). Command burst: PRIMA dei prop
  mod (Rapid Deployment entra nella velocita'), una voce per warfareBuffID come `addCommandBonus`, in
  ordine fit comando (`CommandFits`, calcolati prima da soli con `nestedState`, skill proprie o All V) → link
  generici (`CommandLinks`, tabelle `commandLinkDefs`/`warfareLinkBaseValues` di commandLink.py) → burst locali.
  Passo 6, proiezioni: prima i `Projected` singoli (item nudi), poi i `ProjectedFits` (item del fit sorgente gia'
  calcolato, `PassProjected` = solo domain targetID; droni una volta per drone attivo e fighter a portata 0, moduli
  a `ProjectionRange`, tutto x `Amount`). `CollectIncomingReps` → `derived.IncomingReps` (rendimenti decrescenti
  `_getApplied*Rr`). Contratto per il sito: `../../docs/claude/fitting-fleet-contract.md`.
  Overload: SOLO gli effetti dogma di categoria 5 (`AppliesAtState`), nessun gestore legacy (lo
  raddoppiava: MWD surriscaldato +50% +50%). Fixture e harness non surriscaldano: coperto da `overload_test.go`.
- `engine/modifier_engine.go`: dispatcher `modifierInfo` + ~85 gestori `applyLegacy*` + tabelle. Beacon:
  `systemEffectRows` = porto per effectID degli handler pyfa (ricevente, filtro requiresSkill/gruppo/attributo,
  op, penaltyGroup; test di coerenza col registro generato). AB/MWD sulla velocità: gruppo `postMul:37` come
  pyfa 6730/6731 (si penalizza col ×2 del Black Hole).
  (`modifier_engine_tables.go`, `num_tables.go`): scaling skill per bonus di scafo, bonus di ruolo FLAT,
  effetti scalati dalla sec status, gruppi di stacking. Target delle skill del proprietario: droni,
  fighter, cariche, MAI i moduli nave (fantasma +50% DPS sui moduli combo, come `Effect6556` di pyfa).
- `gen/stacking_penalised_gen.go` (GENERATO da `tools/stacking`): quali (effetto, attributo, ricevente)
  pyfa penalizza e in che `penaltyGroup`; la penalità è della CHIAMATA, non dell'attributo. Chiavi per
  ID attributo (anche non pubblicati, es. `warpSpeedMultiplier` 600). Override per handler pyfa trasposti
  (6001 ← Effect5998).
- `engine/stacking_groups.go`: effectID → penaltyGroup (a mano, doppia col TS); onorati tutti tranne `preMul`.
- `derived/`: offense, ehp, tank, capacitor (porto di `eos/capSim.py`: cicli interi, torrette a volley,
  cap booster `clipSize=0` = infinito, `moduleReactivationDelay` nel ciclo, costo di attivazione una volta
  per modulo anche con più effetti di scarica: Dual Afocal Light Laser I, 6633; niente stagger per chi ha
  l'effetto `turretFitted` 42, armi e anche laser minerari, come `mod.hardpoint == TURRET` di pyfa;
  nos locale = riempimento come il force di 6197; in coda i drain proiettati di `ctx.IncomingCapDrains`),
  structure, application.
- `engine/cap_warfare.go`: guerra del cap proiettata = `Fit.addDrain` di pyfa (101 bombe Void, 6184, 6187,
  6197, 6216, 6434 x squadrone, 6477, 6691), raccolta al passo 6 per sorgente e copia; lo stesso numero va in
  `derived.projected[].perSecond`. Un singolo di runTime 'normal' legge la signature senza l'MWD.
- `derived/remote_reps.go`: RR in uscita (pyfa Module/Drone/Fit.getRemoteReps): gruppi di pyfa, ciclo
  `rawCycleTime` + `moduleReactivationDelay` (factorReload spento), spool a gradini `SpoolupScale` (attr
  2797/2796, non il gestore legacy `ApplyLegacyMutadaptiveSpool`, che legge 2767 ed e' inerte), attributo
  assente = default SDE (`attrOr`). Modificatori Location* sulla nave: droni/fighter solo per gli effetti che
  pyfa estende a loro (`locationTargets`), come `fit.modules.filtered*`.
- `derived/mining.go`: resa mineraria m³/s (pyfa __calculateMining/Fit.calculatemining): yield, drain = yield
  x (1 + scarto), critico solo sui moduli; droni = tutto lo stack se almeno uno attivo. Gestori legacy
  `ApplyLegacyMiningDrone` (effetto 17, miningAmount x 428/100) e `ApplyLegacyRookieMiningDrone` (5030: in
  pyfa boost al miningAmount dei droni, nell'SDE all'attributo 428 del personaggio). `derived/bombing.go`:
  vista Bombing di pyfa (codice GUI), bombe per tipo di danno e Covert Ops 0..5, beacon Red Giant.
- `derived/heat.go`: tempo al burnout dei moduli surriscaldati (pyfa Thermodynamics, heat.py, codice GUI):
  posizione nel rack da `FitModule.Position`, `heatDamage` dalle LocationModifier sulla nave (che vanno ai
  moduli, mai allo scafo: Thermodynamics 3196 & co.). `engine/reactive_hardener.go`: RAH/RSH a mano
  (`FitModule.ReactiveResists`, passo finale del ramo 'disable' di pyfa) e `ReactiveHardenerResult`.
  Contratto per il sito: docs/claude/heat-rah.md.
- `engine/constants.go` (`LegacyEffectIDs`, `OutOfScopeEffectIDs`, attributi, categorie), `fit_context.go`,
  `item_state.go`, `modified_attribute.go`, `stacking.go`; `effects/` (weapon, ewar).
- `jsmath` (semantica JS dove Go differisce), `omap` (Map/Set con ordine di inserimento), `types`.

## Regole di codice
Porto letterale del TS (stesso ordine di operazioni), `float64(a*b) + c`, niente `range` su map nei
package dell'engine (lint bloccante), funzioni JS → `jsmath` (CONTRIBUTING.md §6). Gate dopo ogni
modifica: `bash scripts/gate.sh` + `go run ./tools/diff -source=all`.
