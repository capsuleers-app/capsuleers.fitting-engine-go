# Parità con Pyfa: suite, known-diffs, pin

Leggi se tocchi `test/`, `tools/diff`, `tools/stacking`, `oracle/`, `PYFA_REF` o i workflow di parità.
Dettagli harness: `test/diff/README.md`.

## Due suite, un'invariante
1. **Fixture** (`go test ./test/parity`): 662 asserzioni su 21 fit curati vs screenshot Pyfa, All-V,
   profilo Uniform. Verità di riferimento e gate di rilascio. Verifica la riga
   `Summary: 662 passed, 0 failed.` (`-v`), non solo `ok`.
2. **Harness** (`go run ./tools/diff`): ogni stat vs pyfa headless (`oracle/pyfa_oracle.py` in `.pyfa/`,
   da `scripts/setup-pyfa-oracle.sh`) su tre corpus: `generated` 1720, `implants` ~1870, `workbench` ~900
   (`go run ./tools/workbench`). Exit 0 sse nessun diff INATTESO e nessuna deriva di staticdata.
   `test/diff/known-diffs.json` = diff accettati con causa radice (vuoto); `-strict` li fa fallire.

> **INVARIANTE: mai regredire 662/0 per far passare l'harness, mai allargare known-diffs.** Modifiche
> all'engine: girare entrambe le suite; un fix che risolve un diff accettato ne cancella la voce.

Misura (SDE 3820848, pin 42df937 = pyfa master al 2026-12-12, staticdata client 3798390), identica a
`npm run diff -- --source=all`: 4537/4538 fit uguali, 0 diff inattesi, known-diffs vuoto, 1 fit saltato per
deriva SDE (exit 1, come sempre con deriva). Il 97955/98845 dello scorso pin è risolto (pyfa ha aggiornato la
staticdata). Il fit saltato è di nuovo ritardo della staticdata di pyfa: CCP ha aggiunto
`rigSetTrueSanshaModule` (6373) al 98828 True Sansha Large Shield Extender dopo lo snapshot di pyfa (Bustard
`mixed`); si risolve al prossimo aggiornamento di pyfa, non va in known-diffs. Misura fatta copiando in
`data/` il bundle 3820848 del TS e ripristinando poi `data/` (che arriva solo da npm via syncdata).
Lo stesso pin porta il Reactive Shield Hardener (effetto 13096, True Sansha 98817): in pyfa armor (4928) e
shield passano da un solo helper, `eos/utils/reactiveHardener.py`, portato in `ApplyLegacyRAH` sui due strati
con il suo `round(avg, 3)` (pyRound3). Nessun fit dei corpus monta 98817: verificato a parte su 42 fit
(6 scafi × 7 combinazioni con DCU, hardener, due RSH, offline, RAH), uguali a pyfa a 1e-4 in entrambi i repo.

## Suite parity-ext (`test/parity-ext/`, identica nei due repo)
Terza verifica, per ciò che i corpora casuali non raggiungono (overheat, effetti di sistema; poi fleet boost,
fit proiettati, RR, mining: piano SITE-230 in `../../docs/claude/pyfa-parity-plan.md`).
- `scenarios.json`: scenari scritti a mano = fit-spec dell'oracolo + id/slotType/position per l'engine; chiavi
  opzionali `systemEffectTypeID`, `factorReload`, `commandLinks`, `commandFits`, `projectedFits`, `projected`; `pending`
  = input che l'engine non prende ancora (saltati dai confronti, ma calcolati dall'oracolo).
- `fixtures-ext.json`: valori pyfa al pin, GENERATI (`go run ./tools/diff -write-ext`; i byte li scrive
  l'oracolo, quindi identici al TS per costruzione; rifiuta se un tipo è in deriva). Mai a mano.
- `TestParityExt` (`tools/diff/ext_test.go`, dentro `go test ./...` e `scripts/gate.sh`): engine vs fixture,
  ogni chiave dello schema = 1 asserzione, tolleranza dell'harness (1 % / 0,01). Gate:
  `Summary ext: N passed, 0 failed.` (oggi 6624, 74 scenari, 0 pending).
- `go run ./tools/diff -source=scenarios`: stessi scenari contro pyfa dal vivo; NON ancora in `-source=all`.
- Grafici (`docs/claude/graphs.md`): `graph-scenarios.json` (fit + `requests` = GraphRequest) e
  `fixtures-graphs.json` (serie dei getter di pyfa, op `graph-fixtures`, `go run ./tools/diff -write-graphs`,
  byte identici al TS). `TestParityGraphs` confronta la curva "total" punto per punto (stesso numero di punti,
  abs 1e-6 + rel 1e-9): `Summary ext-graphs: N passed, 0 failed, M pending-data.` (gate). `pending-data` =
  la risposta ha `dataGaps` (il bundle non porta ancora `radius`): ammesso SOLO finché il dataset non ha il
  campo (`datasetHasRadius`), poi è un errore.
- Uno scenario che diverge non entra (né pending né known-diffs): si corregge l'engine nei due repo, poi si
  aggiunge. I 3 effetti di sistema divergenti di PR-0 (Black Hole, Magnetar, Red Giant C6) sono rientrati
  dopo fix/system-effects-parity. Sweep usa e getta di quel fix (36 beacon WH × 17 fit + 37 altri × 8 fit,
  925 casi): 727 uguali a pyfa; il resto è indipendente dai beacon (già senza beacon: DPS bomba Manticore,
  fighter Thanatos, cap del Vexor con neut/nos/smartbomb) più il cap del Punisher sotto Pulsar C4
  (cicli arrotondati da noi, troncati con int() in pyfa) e 29193/30391, che pyfa non sa proiettare.
  Bomba e fighter risolti in fix/fighter-bomb-dps (scenari `dps-*`): ciclo d'arma + `moduleReactivationDelay`,
  durata per abilità fighter, squadrone limitato a `fighterSquadronMaxSize`, abilità accese come pyfa.
- Skill del pilota (scenari `skl-*`): chiave `skills` `{"default": 0..5, "levels": {"<typeID>": n}}` a oracolo ed
  engine, assente = All V. Gli altri corpora sono solo All V e non vedevano i filtri per skill legati al livello:
  la skill di un Location/OwnerRequiredSkillModifier SCEGLIE i bersagli, non va addestrata (bug report 110, siege).
  Dopo il fix il corpus `generated` a skill 0 e III e' uguale a pyfa (prima, a 0, 408 fit su 1720 diversi).
- Schema: `offense.droneDps` = droni + fighter (come `getDroneDps` di pyfa); per item, sommati per tipo,
  `offense.droneDpsByType.<typeID>`, `offense.fighterAbilityDps.<typeID>.<effectID>` e
  `offense.fighterAbilityEnabled.<typeID>.<effectID>` (= `drones[id].dps`, `fighters[id].abilities`).
- RR in uscita (PR-1, scenari `rr-*`): `remoteReps.{shield,armor,hull,capacitor,armorPreSpool,armorFullSpool}`
  (Fit.getRemoteReps allo spool dello scenario, chiave opzionale `spoolPercent` passata a oracolo ed engine,
  default 1, e a 0/1) e per tipo `remoteReps.moduleByType.<typeID>.<strato>` / `droneByType` (= `modules[id]
  .remoteReps`, `drones[id].remoteReps`). Chiavi emesse dall'oracolo per ogni fit: confrontate anche in
  `-source=all` (workbench ha logi e droni da riparazione). Trovato lì: i modificatori Location* della nave
  arrivavano ai droni che richiedono la stessa skill (bonus di scafo RR su droni logistici), pyfa li applica
  solo a `fit.modules` salvo 7 effetti (`locationTargets` in `fit_context.go`).
- Mining e bombing (PR-2, scenari `mine-*`, bombing su tutti): `mining.{minerYield,minerDrain,droneYield,
  droneDrain,totalYield,totalDrain}`, per tipo `mining.moduleYieldByType/moduleDrainByType.<typeID>`;
  `bombing.<em|thermal|kinetic|explosive>.<0..5>` (formula GUI copiata nell'oracolo, chiavi stringa perche'
  gli array non si appiattiscono; divisione per zero = null). L'oracolo ora mette i beacon in ONLINE come
  la GUI (toModule accetta il fallback ACTIVE solo se `isValidState`): nessuna fixture esistente cambia.
- Fleet (PR-3a/3b/4, scenari `cmd-*` e `prj-*`): chiavi di scenario `commandLinks`, `commandFits`,
  `projectedFits` passate a oracolo ed engine; `incomingReps.{shield,armor,hull,armorPreSpool,armorFullSpool}`
  (Fit._getApplied*Rr, emesso per ogni fit, 0 senza proiezioni). Trovati dal vivo: ewar proiettato nel gruppo
  `default:<attr>` come gli handler pyfa, effetti dei droni 6687-6690/6692-6694 portati (prima fuori scope).
- Guerra del cap proiettata (PR-4b, scenari `prj-*` con neut/nos/transmitter, `cap-vexor-local-neut-nos`): nuova
  chiave di scenario `projected` (moduli proiettati singoli `{typeID, state, chargeTypeID?, projectionRange?}`,
  aggiunti come la GUI di pyfa) a oracolo ed engine. Neut/nos/cap transmitter/bombe Void/droni EV (6691)/
  fighter Cenobite entrano nella simulazione del cap del bersaglio come `Fit.addDrain` (resistenza, riduzione
  per signature, portata). Trovati dal vivo: un singolo di runTime 'normal' legge la signature PRIMA dell'MWD
  (6730 e' 'late'), un fit proiettato dopo; il nos LOCALE riempie il cap del fit (pyfa forza capacitorNeed =
  -powerTransferAmount). Scram proiettato (singolo o fit): l'MWD resta acceso nei valori come pyfa
  (`prj-scram-mwd-stiletto`, `prj-fit-scram-mwd-stiletto`); gli EffectStopper dell'SDE non toccano il 6730.
- Calore e RAH a mano (PR-5, scenari `heat-*`, `rah-manual-*`, calore anche sugli `ovl-*`):
  `heat.<HI|MED|LO>.<posizione>.cycles|seconds` (cicli confrontati ESATTI: floor di heat.py, l'1 % nasconderebbe
  119 vs 118), `heat.firstBurnoutSeconds`, `reactiveHardener.byType.<typeID>.<tipo>` (% sommate per tipo, anche
  in `-source=all`). L'oracolo riceve `position` dai moduli degli scenari (filler `Module.buildEmpty` negli slot
  vuoti, `appendIgnoreEmpty`) e `rahPattern` per modulo (override di pyfa); `reactiveResists` va solo
  all'engine. Trovato: le LocationModifier sulla nave (heatDamage: Thermodynamics, T3) andavano allo scafo.
- Spike dell'oracolo riproducibile: `echo '{"op":"selftest"}' | (cd .pyfa && PYTHONPATH=.:_oracle_stubs
  .venv/bin/python ../oracle/pyfa_oracle.py)` → multi-fit (command/projected/link), isolamento del batch,
  `Thermodynamics` di heat.py e getter dei grafici importati headless.

## Deriva SDE (identica nei due repo)
Un fit è saltato e dichiarato sotto `=== ORACLE SDE DRIFT` (non UNEXPECTED) se usa un tipo che il pyfa
pinnato: (a) non conosce (`dropped` dell'oracolo), oppure (b) descrive con attributi base diversi
(`tools/diff/drift.go`, `test/diff/attr-drift.mjs` nel TS; op `attrs` dell'oracolo). Regola (b): per ogni
tipo dei fit confrontati che pyfa conosce, ogni attributo del NOSTRO bundle (è ciò che l'engine legge)
più mass/volume/capacity (attributi 4/161/38 di pyfa); deriva se pyfa non lo ha o se
|nostro − pyfa| > 1e-6·max(1,|pyfa|). Esclusi: attributi che ha solo pyfa (es. cloneGradeRestriction) e
1367 maxSubSystems, che `db_update.py` di pyfa forza da 5 a 4 di proposito. Misura sull'intero bundle:
9 tipi su 10 970 in deriva (97955, 4 'Vigilant' Vital, i 4 T3C solo per 1367 → esclusi). Il report
elenca tipo, attributo, valore nostro e di pyfa. La deriva fa fallire la run (pin vecchio = copertura
ridotta), con titolo issue distinto da "unexpected differences").

## Pin pyfa
`PYFA_REF` = SEMPRE il commit pinnato da eve-fit-engine (`PYFA_REF:` nel suo `diff-parity.yml`).
Calibrati su quel commit: `PYFA_REF`, `test/diff/known-diffs.json`, `generated/stacking-penalised.json` +
`internal/gen/stacking_penalised_gen.go`. Si muovono insieme, mai il solo pin:

```bash
echo <commit-di-eve-fit-engine> > PYFA_REF
bash scripts/setup-pyfa-oracle.sh                              # ri-pin di .pyfa + rebuild eve.db
go run ./tools/stacking -fetch-sde && go run ./tools/stacking  # JSON identico a quello del TS
bash scripts/gate.sh                                           # 662/0
go run ./tools/diff -recalibrate     # PENDING REVIEW → classificare (bug → fix in entrambi i repo)
go run ./tools/diff -source=all      # exit 0
go run ./tools/diff -write-ext       # fixtures-ext.json al nuovo pin (identico al TS), poi gate di nuovo
go run ./tools/diff -write-graphs    # fixtures-graphs.json al nuovo pin (identico al TS), poi gate di nuovo
```
Automatico: `pyfa-pin-bump.yml` (domenica 14:00 UTC, dopo il bump TS delle 12:00) legge il pin TS,
rigenera, gate, ricalibra (fixtures-ext NON ancora: da aggiungere al workflow, vedi piano SITE-230); commit solo senza voci da classificare, altrimenti PR `diff-parity` e run rossa.
`diff-parity.yml` avvisa se i due pin divergono.

## Generatore stacking (`tools/stacking`)
Porto riga per riga di `scripts/build-stacking-registry.mjs`: analizza `.pyfa/eos/effects.py` (chiamate
`boostItemAttr`/`filtered*` con `stackingPenalties`, `penaltyGroup`, contesti esenti; un handler che chiama
un helper importato da effects.py, `from eos.X import f`, è analizzato col corpo dell'helper in coda: da pyfa
42df937 i due hardener reattivi 4928/13096 sono solo `applyReactiveHardener(...)`), mappa i nomi su ID
con la SDE grezza (`.sde-src/dogmaAttributes.jsonl` + `dogmaEffects.jsonl`, da `-fetch-sde`), scrive JSON
+ Go. All'estrazione riproduce byte per byte il JSON del TS da pyfa b79cd90. `-check` (con pyfa) in
`diff-parity`, `-check -from-json` (senza pyfa) in `ci.yml`. Le 2 segnalazioni "handler drift" stampate
(5998→70, 6581→64) sono note; 5998 ha l'override 6001.

## Note operative
- `.pyfa/` si costruisce con fetch `--depth 1` del solo commit (~450 MB con venv ed eve.db); SQLAlchemy
  letto dal `pyproject.toml` del pin. `$PYFA_DIR` punta harness e generatore a un'altra checkout.
- Un pyfa-pin-bump rosso non è innocuo: il pin si congela e i lunedì successivi arrivano falsi "engine
  diff" che sono solo oracolo vecchio. Leggerne il log prima delle issue.
