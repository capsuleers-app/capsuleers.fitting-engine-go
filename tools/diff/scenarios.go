package main

// Parity-ext: hand-written scenarios (test/parity-ext/scenarios.json) for what the random corpora never
// reach (overheat, system effects, then fleet boosts, fit projection, remote reps, mining…), checked two
// ways from the SAME file:
//   - live, against the pinned pyfa: `go run ./tools/diff -source=scenarios` (needs .pyfa);
//   - offline, against committed values: TestParityExt (ext_test.go, part of `go test ./...`) compares
//     the engine with test/parity-ext/fixtures-ext.json and prints `Summary ext: N passed, 0 failed.`.
// `go run ./tools/diff -write-ext` regenerates fixtures-ext.json from the oracle; the bytes are written by
// oracle/pyfa_oracle.py itself, so the file is identical to eve-fit-engine's (`npm run diff --
// --write-ext`) by construction. scenarios.json, fixtures-ext.json and the oracle are byte-identical in
// the two repos.
//
// A scenario is an oracle fit-spec plus what our engine needs (module id/slotType/position) and a
// `pending` note while the engine does not take one of its inputs yet (commandFits, projectedFits,
// commandLinks…): pending scenarios are still sent to the oracle by -write-ext (their values are the
// contract of the PR that implements the input) but skipped by both comparisons.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine/profiles"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

const (
	scenariosPath   = "test/parity-ext/scenarios.json"
	extFixturesPath = "test/parity-ext/fixtures-ext.json"
)

type scenarioFit struct {
	ShipTypeID int  `json:"shipTypeID"`
	ModeTypeID *int `json:"modeTypeID"`
	Modules    []struct {
		ID           string            `json:"id"`
		SlotType     types.SlotType    `json:"slotType"`
		Position     int               `json:"position"`
		TypeID       int               `json:"typeID"`
		State        types.ModuleState `json:"state"`
		ChargeTypeID *int              `json:"chargeTypeID"`
		// ReactiveResists: manual reactive hardener resists (engine); RahPattern: pyfa's per-module
		// pattern override, "disable" or [em,th,ki,ex] (oracle). A scenario pairs a manual vector with the
		// pattern pyfa converges to it from.
		ReactiveResists *types.Resistances `json:"reactiveResists"`
		RahPattern      json.RawMessage    `json:"rahPattern"`
	} `json:"modules"`
	Drones     []specDrone   `json:"drones"`
	Fighters   []specFighter `json:"fighters"`
	Implants   []specImplant `json:"implants"`
	Subsystems []oTyped      `json:"subsystems"`
	Boosters   []struct {
		TypeID      int   `json:"typeID"`
		SideEffects []int `json:"sideEffects"`
	} `json:"boosters"`
}

type scenario struct {
	ID      string `json:"id"`
	Note    string `json:"note"`
	Pending string `json:"pending"`
	scenarioFit
	SystemEffectTypeID *int `json:"systemEffectTypeID"`
	// SpoolPercent: spool dei riparatori remoti (Mutadaptive), a entrambi gli engine.
	SpoolPercent *float64 `json:"spoolPercent"`
	// Skills: skill del pilota (assente = All V), a entrambi gli engine.
	Skills       *specSkills `json:"skills"`
	CommandLinks []struct {
		LinkType string  `json:"linkType"`
		Strength float64 `json:"strength"`
		Mindlink bool    `json:"mindlink"`
		Active   *bool   `json:"active"`
	} `json:"commandLinks"`
	CommandFits []struct {
		Fit    scenarioFit `json:"fit"`
		Active *bool       `json:"active"`
	} `json:"commandFits"`
	ProjectedFits []struct {
		Fit             scenarioFit `json:"fit"`
		Amount          *int        `json:"amount"`
		ProjectionRange *float64    `json:"projectionRange"`
		Active          *bool       `json:"active"`
	} `json:"projectedFits"`
	// Projected: moduli proiettati singoli (la lista "Projected" di pyfa), con stato, carica e portata.
	Projected []struct {
		TypeID          int               `json:"typeID"`
		State           types.ModuleState `json:"state"`
		ChargeTypeID    *int              `json:"chargeTypeID"`
		ProjectionRange *float64          `json:"projectionRange"`
	} `json:"projected"`
	// raw keeps every key verbatim for the oracle (commandLinks, factorReload, amounts, ranges…).
	raw map[string]json.RawMessage
}

// toSpec: scenario modules carry their rack position to the oracle too (heat.py counts the rack
// position, empty slots included), so a scenario lists each rack in ascending position.
func (f scenarioFit) toSpec(fitType string) fitSpec {
	s := fitSpec{ShipTypeID: f.ShipTypeID, FitType: fitType, ModeTypeID: f.ModeTypeID,
		Drones: f.Drones, Fighters: f.Fighters, Implants: f.Implants}
	for _, m := range f.Modules {
		s.Modules = append(s.Modules, specModule{ID: m.ID, Position: m.Position, SlotType: m.SlotType,
			TypeID: m.TypeID, State: m.State, ChargeTypeID: m.ChargeTypeID, ReactiveResists: m.ReactiveResists,
			RahPattern: m.RahPattern, SendPosition: true})
	}
	for _, x := range f.Subsystems {
		s.Subsystems = append(s.Subsystems, x.TypeID)
	}
	for _, b := range f.Boosters {
		side := b.SideEffects
		if side == nil {
			side = []int{}
		}
		s.Boosters = append(s.Boosters, specBooster{TypeID: b.TypeID, ActiveSideEffects: side})
	}
	return s
}

// spec: the scenario as a corpus entry. The oracle gets the extension keys verbatim; the types of the
// nested fits and of the beacon join the attribute-drift check.
func (sc scenario) spec() fitSpec {
	s := sc.toSpec(sc.ID)
	s.SystemEffectTypeID = sc.SystemEffectTypeID
	s.SpoolPercent = sc.SpoolPercent
	s.Skills = sc.Skills
	for _, l := range sc.CommandLinks {
		s.CommandLinks = append(s.CommandLinks, types.CommandLink{LinkType: l.LinkType, Strength: l.Strength,
			Mindlink: l.Mindlink, Active: l.Active == nil || *l.Active})
	}
	for _, c := range sc.CommandFits {
		// SkillProfile nil: il default del motore per i fit annidati (All V, come l'oracolo).
		s.CommandFits = append(s.CommandFits, types.CommandFit{Fit: *toOurFit(c.Fit.toSpec("")),
			Active: c.Active == nil || *c.Active})
	}
	for _, p := range sc.ProjectedFits {
		amount := 1
		if p.Amount != nil {
			amount = *p.Amount
		}
		s.ProjectedFits = append(s.ProjectedFits, types.ProjectedFit{Fit: *toOurFit(p.Fit.toSpec("")),
			Amount: amount, ProjectionRange: p.ProjectionRange, Active: p.Active == nil || *p.Active})
	}
	for i, p := range sc.Projected {
		state := p.State
		if state == "" {
			state = types.StateActive
		}
		s.Projected = append(s.Projected, types.ProjectedSource{ID: fmt.Sprintf("p%d", i), TypeID: p.TypeID,
			State: state, ChargeTypeID: p.ChargeTypeID, ProjectionRange: p.ProjectionRange})
	}
	s.oracleExtra = map[string]json.RawMessage{}
	for _, k := range []string{"factorReload", "commandLinks", "commandFits", "projectedFits", "projected"} {
		if v, ok := sc.raw[k]; ok {
			s.oracleExtra[k] = v
		}
	}
	if sc.SystemEffectTypeID != nil {
		s.extraTypes = append(s.extraTypes, *sc.SystemEffectTypeID)
	}
	for _, c := range sc.CommandFits {
		s.extraTypes = append(s.extraTypes, specTypes(c.Fit.toSpec(""))...)
	}
	for _, p := range sc.ProjectedFits {
		s.extraTypes = append(s.extraTypes, specTypes(p.Fit.toSpec(""))...)
	}
	for _, p := range sc.Projected {
		s.extraTypes = append(s.extraTypes, p.TypeID)
		if p.ChargeTypeID != nil {
			s.extraTypes = append(s.extraTypes, *p.ChargeTypeID)
		}
	}
	return s
}

// loadScenarios reads scenarios.json (path relative to the module root). raw holds each scenario's
// bytes, for -write-ext.
func loadScenarios(root string) ([]scenario, []json.RawMessage, error) {
	data, err := os.ReadFile(filepath.Join(root, scenariosPath))
	if err != nil {
		return nil, nil, err
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", scenariosPath, err)
	}
	seen := map[string]bool{}
	out := make([]scenario, 0, len(raw))
	for i, r := range raw {
		var sc scenario
		if err := json.Unmarshal(r, &sc); err != nil {
			return nil, nil, fmt.Errorf("%s[%d]: %w", scenariosPath, i, err)
		}
		if err := json.Unmarshal(r, &sc.raw); err != nil {
			return nil, nil, err
		}
		if sc.ID == "" || seen[sc.ID] {
			return nil, nil, fmt.Errorf("%s[%d]: missing or duplicate id %q", scenariosPath, i, sc.ID)
		}
		seen[sc.ID] = true
		out = append(out, sc)
	}
	return out, raw, nil
}

func uniformProfile() *types.DamageProfile {
	for i := range profiles.DamageProfilePresets {
		if profiles.DamageProfilePresets[i].Name == "Uniform" {
			return &profiles.DamageProfilePresets[i]
		}
	}
	return nil
}

// computeOurs is the engine side of every comparison (harness and ext suite): All-V, Uniform profile,
// the options the spec carries.
func computeOurs(ds *types.FittingDataset, allV *types.SkillProfile, uniform *types.DamageProfile, spec fitSpec) (*flat, error) {
	c, err := fitengine.ComputeFit(toOurFit(spec), ds, &fitengine.ComputeFitOptions{SkillProfile: spec.Skills.profile(allV),
		DamageProfile: uniform, SystemEffectTypeID: spec.SystemEffectTypeID, SpoolPercent: spec.SpoolPercent,
		CommandLinks: spec.CommandLinks, CommandFits: spec.CommandFits, ProjectedFits: spec.ProjectedFits,
		Projected: spec.Projected})
	if err != nil {
		return nil, err
	}
	return oursToSchema(c), nil
}

type extFixtureFile struct {
	PyfaRef  string `json:"pyfaRef"`
	Fixtures []struct {
		ID       string         `json:"id"`
		Expected map[string]any `json:"expected"`
	} `json:"fixtures"`
}

type extResult struct {
	passed, failed, pending int
	failures                []string
	pendingIDs              []string
}

// runExt: the offline parity-ext suite. Every stat key of every non-pending scenario is one assertion,
// compared like the harness (diffStats, 1 % / 0.01).
func runExt(root string, ds *types.FittingDataset, allV *types.SkillProfile) (extResult, error) {
	var res extResult
	scenarios, _, err := loadScenarios(root)
	if err != nil {
		return res, err
	}
	data, err := os.ReadFile(filepath.Join(root, extFixturesPath))
	if err != nil {
		return res, err
	}
	var file extFixtureFile
	if err := json.Unmarshal(data, &file); err != nil {
		return res, fmt.Errorf("%s: %w", extFixturesPath, err)
	}
	expected := map[string]map[string]any{}
	for _, f := range file.Fixtures {
		expected[f.ID] = f.Expected
	}
	uniform := uniformProfile()
	for _, sc := range scenarios {
		if sc.Pending != "" {
			res.pending++
			res.pendingIDs = append(res.pendingIDs, sc.ID+" ("+sc.Pending+")")
			continue
		}
		exp, ok := expected[sc.ID]
		if !ok {
			res.failed++
			res.failures = append(res.failures, sc.ID+": no fixture — regenerate with `go run ./tools/diff -write-ext`")
			continue
		}
		ours, err := computeOurs(ds, allV, uniform, sc.spec())
		if err != nil {
			res.failed++
			res.failures = append(res.failures, sc.ID+": "+err.Error())
			continue
		}
		pyfa := flattenAny(exp, ours)
		keys := map[string]bool{}
		for _, k := range ours.keys {
			keys[k] = true
		}
		for _, k := range pyfa.keys {
			keys[k] = true
		}
		diffs := diffStats(ours, pyfa, 0.01, 0.01)
		res.failed += len(diffs)
		res.passed += len(keys) - len(diffs)
		for _, d := range diffs {
			res.failures = append(res.failures, fmt.Sprintf("%s: %s ours=%s pyfa=%s", sc.ID, d.Key, fmtVal(d.Ours), fmtVal(d.Pyfa)))
		}
	}
	return res, nil
}

// writeExt regenerates fixtures-ext.json from the oracle (-write-ext). Refuses on attribute drift: a
// fixture must describe the fit as OUR bundle describes it.
func writeExt(ds *types.FittingDataset) {
	if _, err := os.Stat(filepath.Join(pyfaDir(), "eve.db")); err != nil {
		fatal("Oracle not set up. Run: bash scripts/setup-pyfa-oracle.sh")
	}
	scenarios, raw, err := loadScenarios(".")
	if err != nil {
		fatal(err.Error())
	}
	seen := map[int]bool{}
	var all []int
	for _, sc := range scenarios {
		for _, t := range specTypes(sc.spec()) {
			if !seen[t] {
				seen[t] = true
				all = append(all, t)
			}
		}
	}
	pyAttrs := oracleAttrs(all)
	var drifted []string
	for _, t := range all {
		if ty, ok := ds.GetType(t); ok {
			if d := typeAttrDrift(ds, ty, pyAttrs[t]); len(d) > 0 {
				drifted = append(drifted, fmt.Sprintf("%d %s", t, ty.Name))
			}
		} else {
			drifted = append(drifted, fmt.Sprintf("%d (absent from our bundle)", t))
		}
	}
	if len(drifted) > 0 {
		fatal("scenario types in staticdata drift vs the pinned pyfa, fixtures not written: " + strings.Join(drifted, ", "))
	}
	ref, _ := os.ReadFile("PYFA_REF")
	out := callOracleRaw(map[string]any{"op": "ext-fixtures", "pyfaRef": strings.TrimSpace(string(ref)), "scenarios": raw})
	if err := os.WriteFile(extFixturesPath, out, 0o644); err != nil {
		fatal(err.Error())
	}
	logf("[diff] wrote %d scenario fixtures to %s", len(scenarios), extFixturesPath)
}
