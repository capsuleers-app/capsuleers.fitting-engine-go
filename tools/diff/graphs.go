package main

// Parity-ext, graphs (SITE-230 §B): test/parity-ext/graph-scenarios.json = scenario fits (same shape as
// scenarios.json) plus `requests: [{id, request}]`, where request is the engine's GraphRequest
// (docs/claude/graphs.md). test/parity-ext/fixtures-graphs.json holds, per request, the series pyfa's own
// getter (graphs/data/*/getter.py, run headless by the oracle, op graph-fixtures) returns; bytes written by
// the oracle, identical in the two repos. TestParityGraphs compares the engine's "total" series with it,
// point by point (same number of points, x and y within graphTol): `Summary ext-graphs: N passed, 0 failed.`
// with one assertion per request. A request whose result lists DataGaps (a type field the bundle does not
// carry yet, e.g. `radius`) is counted as pending-data, never as passed; it is allowed only while the
// dataset really lacks the field. `go run ./tools/diff -write-graphs` regenerates the fixtures.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

const (
	graphScenariosPath = "test/parity-ext/graph-scenarios.json"
	graphFixturesPath  = "test/parity-ext/fixtures-graphs.json"
	graphTolRel        = 1e-9
	graphTolAbs        = 1e-6
)

type graphScenario struct {
	scenario
	Requests []struct {
		ID      string             `json:"id"`
		Request types.GraphRequest `json:"request"`
	} `json:"requests"`
}

func loadGraphScenarios(root string) ([]graphScenario, []json.RawMessage, error) {
	data, err := os.ReadFile(filepath.Join(root, graphScenariosPath))
	if err != nil {
		return nil, nil, err
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", graphScenariosPath, err)
	}
	out := make([]graphScenario, 0, len(raw))
	seen := map[string]bool{}
	for i, r := range raw {
		var gs graphScenario
		if err := json.Unmarshal(r, &gs.scenario); err != nil {
			return nil, nil, fmt.Errorf("%s[%d]: %w", graphScenariosPath, i, err)
		}
		if err := json.Unmarshal(r, &gs.scenario.raw); err != nil {
			return nil, nil, err
		}
		var req struct {
			Requests json.RawMessage `json:"requests"`
		}
		if err := json.Unmarshal(r, &req); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(req.Requests, &gs.Requests); err != nil {
			return nil, nil, fmt.Errorf("%s[%d].requests: %w", graphScenariosPath, i, err)
		}
		if gs.ID == "" || seen[gs.ID] {
			return nil, nil, fmt.Errorf("%s[%d]: missing or duplicate id %q", graphScenariosPath, i, gs.ID)
		}
		seen[gs.ID] = true
		out = append(out, gs)
	}
	return out, raw, nil
}

type graphFixtureFile struct {
	PyfaRef  string `json:"pyfaRef"`
	Fixtures []struct {
		ID    string     `json:"id"`
		Graph string     `json:"graph"`
		Xs    []*float64 `json:"xs"`
		Ys    []*float64 `json:"ys"`
	} `json:"fixtures"`
}

func graphClose(ours float64, pyfa *float64) bool {
	if pyfa == nil {
		return math.IsNaN(ours) || math.IsInf(ours, 0)
	}
	return math.Abs(ours-*pyfa) <= graphTolAbs+graphTolRel*math.Abs(*pyfa)
}

// runGraphs: the offline graph suite, one assertion per request.
func runGraphs(root string, ds *types.FittingDataset, allV *types.SkillProfile) (extResult, error) {
	var res extResult
	scs, _, err := loadGraphScenarios(root)
	if err != nil {
		return res, err
	}
	data, err := os.ReadFile(filepath.Join(root, graphFixturesPath))
	if err != nil {
		return res, err
	}
	var file graphFixtureFile
	if err := json.Unmarshal(data, &file); err != nil {
		return res, fmt.Errorf("%s: %w", graphFixturesPath, err)
	}
	type fx = struct {
		ID    string     `json:"id"`
		Graph string     `json:"graph"`
		Xs    []*float64 `json:"xs"`
		Ys    []*float64 `json:"ys"`
	}
	expected := map[string]fx{}
	for _, f := range file.Fixtures {
		expected[f.ID+"/"+f.Graph] = f
	}
	uniform := uniformProfile()
	for _, sc := range scs {
		spec := sc.spec()
		for _, r := range sc.Requests {
			name := sc.ID + "/" + r.ID
			fail := func(msg string) {
				res.failed++
				res.failures = append(res.failures, name+": "+msg)
			}
			exp, ok := expected[name]
			if !ok {
				fail("no fixture — regenerate with `go run ./tools/diff -write-graphs`")
				continue
			}
			req := r.Request
			// Stesse opzioni di computeOurs: un grafico di un fit sotto proiezioni (neut, fit proiettati)
			// le vede come pyfa (graph_spec dell'oracolo costruisce il fit con build_fit + link_fits).
			out, err := fitengine.ComputeGraph(toOurFit(spec), ds, &fitengine.ComputeFitOptions{SkillProfile: spec.Skills.profile(allV),
				DamageProfile: uniform, SystemEffectTypeID: spec.SystemEffectTypeID, SpoolPercent: spec.SpoolPercent,
				CommandLinks: spec.CommandLinks, CommandFits: spec.CommandFits, ProjectedFits: spec.ProjectedFits,
				Projected: spec.Projected}, &req)
			if err != nil {
				fail(err.Error())
				continue
			}
			if len(out.DataGaps) > 0 {
				// Il dataset non porta un dato che la curva usa (es. raggio dei type prima del bundle che lo
				// aggiunge): curva approssimata, non confrontabile. Ammesso solo se il dataset manca davvero del
				// campo (TestParityGraphs: datasetHasRadius).
				res.pending++
				res.pendingIDs = append(res.pendingIDs, name+" ("+strings.Join(out.DataGaps, ",")+")")
				continue
			}
			total := out.Series[0]
			bad := ""
			for i := 0; i < len(total.Xs) && i < len(exp.Xs); i++ {
				if !graphClose(total.Xs[i], exp.Xs[i]) || !graphClose(total.Ys[i], exp.Ys[i]) {
					bad = fmt.Sprintf("point %d: ours (%v, %v) pyfa (%s, %s)", i, total.Xs[i], total.Ys[i], fmtPtr(exp.Xs[i]), fmtPtr(exp.Ys[i]))
					break
				}
			}
			if bad == "" && len(total.Xs) != len(exp.Xs) {
				bad = fmt.Sprintf("%d points, pyfa %d", len(total.Xs), len(exp.Xs))
			}
			if bad != "" {
				fail(bad)
				continue
			}
			res.passed++
		}
	}
	return res, nil
}

func fmtPtr(p *float64) string {
	if p == nil {
		return "null"
	}
	return fmt.Sprint(*p)
}

// writeGraphs regenerates fixtures-graphs.json from the oracle (-write-graphs).
func writeGraphs() {
	if _, err := os.Stat(filepath.Join(pyfaDir(), "eve.db")); err != nil {
		fatal("Oracle not set up. Run: bash scripts/setup-pyfa-oracle.sh")
	}
	scs, raw, err := loadGraphScenarios(".")
	if err != nil {
		fatal(err.Error())
	}
	n := 0
	for _, s := range scs {
		n += len(s.Requests)
	}
	ref, _ := os.ReadFile("PYFA_REF")
	out := callOracleRaw(map[string]any{"op": "graph-fixtures", "pyfaRef": strings.TrimSpace(string(ref)), "scenarios": raw})
	if err := os.WriteFile(graphFixturesPath, out, 0o644); err != nil {
		fatal(err.Error())
	}
	logf("[diff] wrote %d graph fixtures to %s", n, graphFixturesPath)
}
