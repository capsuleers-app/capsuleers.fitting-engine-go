package fitengine

import (
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/engine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/graphs"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

type (
	GraphRequest  = types.GraphRequest
	GraphParams   = types.GraphParams
	GraphTarget   = types.GraphTarget
	GraphResists  = types.GraphResists
	GraphSettings = types.GraphSettings
	GraphSeries   = types.GraphSeries
	GraphMarker   = types.GraphMarker
	GraphResult   = types.GraphResult
)

// ComputeGraph calcola un grafico del fit tool (computeGraph di eve-fit-engine): stesse opzioni di
// ComputeFit, piu' la richiesta. Le curve sono porti dei getter di pyfa graphs/data/* (piano SITE-230 §B,
// forma e unita' in docs/claude/graphs.md); la curva "total" e' confrontata con pyfa (test/parity-ext).
func ComputeGraph(fit *Fit, dataset *FittingDataset, opts *ComputeFitOptions, req *GraphRequest) (*GraphResult, error) {
	o := *opts
	o.BuildProjectionReport = buildProjectionReport
	st, err := engine.ApplyModifiers(fit, dataset, &o)
	if err != nil {
		return nil, err
	}
	recompute := func(f *types.Fit, ro *engine.ComputeFitOptions) (*engine.FitState, error) {
		r := *ro
		r.BuildProjectionReport = buildProjectionReport
		return engine.ApplyModifiers(f, dataset, &r)
	}
	return graphs.Compute(st, fit, dataset, &o, req, recompute)
}
