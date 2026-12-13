package fitengine_test

// Heat (time to burnout) and manual reactive hardener (SITE-230 PR-5), twin of test/heatRah.test.mjs.
// Parity with pyfa lives in the parity-ext suite (heat-*, rah-manual-*); here the cases pyfa cannot
// express: arbitrary manual vectors, invalid input, no damage profile, inactive hardener.

import (
	"math"
	"testing"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine/bundle"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

const (
	vexorNavyIssue   = 17843
	reactiveArmorHdn = 4403
	mediumArmorRepII = 3530
	afterburner10MN  = 12058
	armorEmResonance = 267
)

func TestHeatAndManualReactive(t *testing.T) {
	ds, err := bundle.LoadDataset(bundle.FS())
	if err != nil {
		t.Fatal(err)
	}
	skills := bundle.BuildAllVSkillProfile(ds)
	uniform := &types.DamageProfile{Name: "Uniform", Em: 25, Thermal: 25, Kinetic: 25, Explosive: 25}
	compute := func(dp *types.DamageProfile, mods ...types.FitModule) *fitengine.ComputedFit {
		t.Helper()
		c, err := fitengine.ComputeFit(&types.Fit{ShipTypeID: vexorNavyIssue, Modules: mods}, ds,
			&fitengine.ComputeFitOptions{SkillProfile: skills, DamageProfile: dp})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	rah := func(state types.ModuleState, r *types.Resistances) types.FitModule {
		return types.FitModule{ID: "rah", SlotType: types.SlotLO, Position: 0, TypeID: reactiveArmorHdn, State: state, ReactiveResists: r}
	}
	shipEm := func(c *fitengine.ComputedFit) float64 {
		a, _ := c.Ship.Get(armorEmResonance)
		return a.Final
	}
	bare := shipEm(compute(uniform))

	// An arbitrary vector pyfa never reaches (24/12/12/12) applies as given, with or without a profile.
	manual := &types.Resistances{Em: 0.24, Thermal: 0.12, Kinetic: 0.12, Explosive: 0.12}
	for _, dp := range []*types.DamageProfile{uniform, nil} {
		c := compute(dp, rah(types.StateActive, manual))
		r, _ := c.Modules.Get("rah")
		if r.ReactiveHardener == nil || !r.ReactiveHardener.Manual || r.ReactiveHardener.Em != 0.24 {
			t.Fatalf("manual vector not applied (profile %v): %+v", dp != nil, r.ReactiveHardener)
		}
		if got, want := shipEm(c), bare*(1-0.24); math.Abs(got-want) > 1e-12 {
			t.Fatalf("ship armor EM resonance %v, want %v", got, want)
		}
	}

	// Sum different from the module's 60 %: ignored, the hardener adapts as usual.
	auto := compute(uniform, rah(types.StateActive, nil))
	bad := compute(uniform, rah(types.StateActive, &types.Resistances{Em: 0.3, Thermal: 0.3, Kinetic: 0.3}))
	if r, _ := bad.Modules.Get("rah"); r.ReactiveHardener.Manual || shipEm(bad) != shipEm(auto) {
		t.Fatalf("invalid manual vector was not ignored: %+v", r.ReactiveHardener)
	}
	// Out of range: ignored too.
	neg := compute(uniform, rah(types.StateActive, &types.Resistances{Em: 0.7, Thermal: -0.1}))
	if r, _ := neg.Modules.Get("rah"); r.ReactiveHardener.Manual {
		t.Fatalf("out-of-range manual vector was not ignored")
	}
	// Online hardener: nothing applied, it keeps its own 15 % each.
	on := compute(uniform, rah(types.StateOnline, manual))
	if r, _ := on.Modules.Get("rah"); r.ReactiveHardener.Manual || math.Abs(r.ReactiveHardener.Em-0.15) > 1e-12 || shipEm(on) != bare {
		t.Fatalf("online hardener: %+v", r.ReactiveHardener)
	}

	// Heat: no overheated module = no estimate anywhere; otherwise the first to burn is the smallest time.
	cold := compute(uniform, rah(types.StateActive, nil))
	if r, _ := cold.Modules.Get("rah"); r.HeatBurnoutCycles != nil || cold.Derived.Heat.FirstBurnoutModuleID != nil {
		t.Fatalf("heat estimate without overheating")
	}
	hot := compute(uniform,
		types.FitModule{ID: "ab", SlotType: types.SlotMED, Position: 0, TypeID: afterburner10MN, State: types.StateOverload},
		types.FitModule{ID: "rep", SlotType: types.SlotLO, Position: 1, TypeID: mediumArmorRepII, State: types.StateOverload},
		types.FitModule{ID: "rep2", SlotType: types.SlotLO, Position: 2, TypeID: mediumArmorRepII, State: types.StateActive})
	ab, _ := hot.Modules.Get("ab")
	rep, _ := hot.Modules.Get("rep")
	rep2, _ := hot.Modules.Get("rep2")
	if ab.HeatBurnoutCycles == nil || rep.HeatBurnoutCycles == nil || rep2.HeatBurnoutCycles != nil {
		t.Fatalf("heat estimate on the wrong modules")
	}
	first := "ab"
	if *rep.HeatBurnoutSeconds < *ab.HeatBurnoutSeconds {
		first = "rep"
	}
	if h := hot.Derived.Heat; h.FirstBurnoutModuleID == nil || *h.FirstBurnoutModuleID != first {
		t.Fatalf("first burnout %v, want %s", h.FirstBurnoutModuleID, first)
	}
}
