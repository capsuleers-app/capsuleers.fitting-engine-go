package main

// Shared stat schema + diff (port of test/diff/stat-schema.mjs of eve-fit-engine). Both engines emit the
// SAME nested stat object (same keys + units): ours via oursToSchema, pyfa (oracle/pyfa_oracle.py)
// already in this shape. Units: resists in %, targeting/drone range in km, cap stable in %, everything
// else in raw EVE units. Comparison: relative tolerance (default 1%) plus an absolute epsilon.

import (
	"math"
	"sort"
	"strings"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// flat is a flattened stat block ("group.path" -> float64 | bool | nil) that keeps its key order.
type flat struct {
	keys []string
	vals map[string]any
}

func newFlat() *flat { return &flat{vals: map[string]any{}} }

func (f *flat) set(k string, v any) {
	if _, ok := f.vals[k]; !ok {
		f.keys = append(f.keys, k)
	}
	f.vals[k] = v
}

func (f *flat) filter(keep func(string) bool) *flat {
	out := newFlat()
	for _, k := range f.keys {
		if keep(k) {
			out.set(k, f.vals[k])
		}
	}
	return out
}

func pct(resonanceResist float64) float64 { return resonanceResist * 100 }

// oursToSchema maps our engine's output onto the common schema (matches pyfa_oracle).
func oursToSchema(c *fitengine.ComputedFit) *flat {
	d := &c.Derived
	f := newFlat()
	fit, def, off, cp, nav, tgt := d.Fitting, d.Defense, d.Offense, d.Capacitor, d.Navigation, d.Targeting
	f.set("fitting.cpuUsed", fit.CpuUsed)
	f.set("fitting.cpuMax", fit.CpuMax)
	f.set("fitting.powerUsed", fit.PowerUsed)
	f.set("fitting.powerMax", fit.PowerMax)
	f.set("fitting.calibrationUsed", fit.CalibrationUsed)
	f.set("fitting.calibrationMax", fit.CalibrationMax)
	f.set("defense.shieldHp", def.Shield.Hp)
	f.set("defense.armorHp", def.Armor.Hp)
	f.set("defense.hullHp", def.Hull.Hp)
	for _, l := range []struct {
		name  string
		layer types.LayerEhp
	}{{"shieldResist", def.Shield}, {"armorResist", def.Armor}, {"hullResist", def.Hull}} {
		r := l.layer.Resistances
		f.set("defense."+l.name+".em", pct(r.Em))
		f.set("defense."+l.name+".thermal", pct(r.Thermal))
		f.set("defense."+l.name+".kinetic", pct(r.Kinetic))
		f.set("defense."+l.name+".explosive", pct(r.Explosive))
	}
	// The oracle uses a uniform 25/25/25/25 damage pattern; ehpAgainstProfile is the comparable value.
	f.set("defense.ehpShield", def.Shield.EhpAgainstProfile)
	f.set("defense.ehpArmor", def.Armor.EhpAgainstProfile)
	f.set("defense.ehpHull", def.Hull.EhpAgainstProfile)
	f.set("defense.ehpTotal", def.EhpTotalAgainstProfile)
	f.set("offense.weaponDps", off.WeaponDps)
	// pyfa's getDroneDps() counts drones AND fighters.
	f.set("offense.droneDps", off.DroneDps+off.FighterDps)
	f.set("offense.totalDps", off.TotalDps)
	// pyfa's getWeaponVolley() counts every weapon EXCEPT drones/fighters: subtract only those.
	alpha := 0.0
	for _, b := range off.Breakdown {
		if b.Kind != "DRONE" && b.Kind != "FIGHTER" {
			alpha += b.Alpha
		}
	}
	f.set("offense.alphaStrike", alpha)
	// Per item (pyfa Drone.getDps, Fighter.getDpsPerEffect + FighterAbility.active), summed per type so
	// that the key does not depend on the order of the stacks: drones[id].dps, fighters[id].abilities.
	for i := 0; i < c.Drones.Len(); i++ {
		_, dr := c.Drones.At(i)
		k := "offense.droneDpsByType." + itoa(dr.TypeID)
		prev, _ := f.vals[k].(float64)
		f.set(k, prev+dr.Dps)
	}
	for i := 0; i < c.Fighters.Len(); i++ {
		_, fg := c.Fighters.At(i)
		for _, a := range fg.Abilities {
			k := itoa(fg.TypeID) + "." + itoa(a.EffectID)
			prev, _ := f.vals["offense.fighterAbilityDps."+k].(float64)
			f.set("offense.fighterAbilityDps."+k, prev+a.Dps)
			f.set("offense.fighterAbilityEnabled."+k, a.Enabled)
		}
	}
	f.set("capacitor.capacity", cp.Capacity)
	f.set("capacitor.stable", cp.Stable)
	if cp.Stable {
		f.set("capacitor.stablePercent", cp.StablePercent*100)
		f.set("capacitor.secondsToEmpty", nil)
	} else {
		f.set("capacitor.stablePercent", nil)
		if cp.SecondsToEmpty != nil {
			f.set("capacitor.secondsToEmpty", *cp.SecondsToEmpty)
		} else {
			f.set("capacitor.secondsToEmpty", nil)
		}
	}
	f.set("navigation.maxVelocity", nav.MaxVelocity)
	f.set("navigation.alignTime", nav.AlignTimeSeconds)
	f.set("navigation.warpSpeed", nav.WarpSpeed)
	f.set("navigation.mass", nav.Mass)
	f.set("navigation.agility", nav.Agility)
	f.set("navigation.signatureRadius", tgt.SignatureRadius)
	f.set("targeting.maxTargetingRange", tgt.MaxTargetingRange/1000)
	f.set("targeting.scanResolution", tgt.ScanResolution)
	f.set("targeting.sensorStrength", tgt.SensorStrength)
	f.set("targeting.maxLockedTargets", tgt.MaxLockedTargets)
	// `x / 1000 || null`: 0 (and NaN) become null.
	if dcr := d.Drones.ControlRange / 1000; dcr != 0 && !math.IsNaN(dcr) {
		f.set("targeting.droneControlRange", dcr)
	} else {
		f.set("targeting.droneControlRange", nil)
	}
	remoteRepsToSchema(f, c)
	miningToSchema(f, c)
	bombingToSchema(f, c)
	incomingRepsToSchema(f, c)
	heatToSchema(f, c)
	reactiveToSchema(f, c)
	return f
}

// heatToSchema: time to burnout of each overheated module (pyfa heat.py, keyed by rack and rack position
// like the oracle: equal modules differ with their neighbours) and the first to burn. Only modules with
// an estimate emit keys, as on the oracle side.
func heatToSchema(f *flat, c *fitengine.ComputedFit) {
	pos := map[string]int{}
	for _, m := range c.Fit.Modules {
		pos[m.ID] = int(m.Position)
	}
	for i := 0; i < c.Modules.Len(); i++ {
		id, m := c.Modules.At(i)
		if m.HeatBurnoutCycles == nil {
			continue
		}
		k := "heat." + string(m.SlotType) + "." + itoa(pos[id]) + "."
		f.set(k+"cycles", *m.HeatBurnoutCycles)
		f.set(k+"seconds", *m.HeatBurnoutSeconds)
	}
	if s := c.Derived.Heat.FirstBurnoutSeconds; s != nil {
		f.set("heat.firstBurnoutSeconds", *s)
	}
}

// reactiveToSchema: resists (%) a reactive hardener ends up with (modules[id].reactiveHardener), summed per
// type like the other per-item keys.
func reactiveToSchema(f *flat, c *fitengine.ComputedFit) {
	for i := 0; i < c.Modules.Len(); i++ {
		_, m := c.Modules.At(i)
		r := m.ReactiveHardener
		if r == nil {
			continue
		}
		for _, kv := range []struct {
			k string
			v float64
		}{{"em", r.Em}, {"thermal", r.Thermal}, {"kinetic", r.Kinetic}, {"explosive", r.Explosive}} {
			k := "reactiveHardener.byType." + itoa(m.TypeID) + "." + kv.k
			prev, _ := f.vals[k].(float64)
			f.set(k, prev+pct(kv.v))
		}
	}
}

// miningToSchema: pyfa Fit.calculatemining (m³/s) and, summed per type, modules[id].miningYield/Drain of
// the modules that mine.
func miningToSchema(f *flat, c *fitengine.ComputedFit) {
	m := c.Derived.Mining
	f.set("mining.minerYield", m.MinerYield)
	f.set("mining.minerDrain", m.MinerDrain)
	f.set("mining.droneYield", m.DroneYield)
	f.set("mining.droneDrain", m.DroneDrain)
	f.set("mining.totalYield", m.TotalYield)
	f.set("mining.totalDrain", m.TotalDrain)
	for i := 0; i < c.Modules.Len(); i++ {
		_, mod := c.Modules.At(i)
		if mod.MiningYield == 0 && mod.MiningDrain == 0 {
			continue
		}
		for _, kv := range []struct {
			k string
			v float64
		}{{"mining.moduleYieldByType.", mod.MiningYield}, {"mining.moduleDrainByType.", mod.MiningDrain}} {
			k := kv.k + itoa(mod.TypeID)
			prev, _ := f.vals[k].(float64)
			f.set(k, prev+kv.v)
		}
	}
}

// bombingToSchema: bombs to kill the fit per damage type and Covert Ops level (pyfa's Bombing view,
// without its ceil to 0.1).
func bombingToSchema(f *flat, c *fitengine.ComputedFit) {
	b := c.Derived.Bombing
	for _, col := range []struct {
		k string
		v []float64
	}{{"em", b.Em}, {"thermal", b.Thermal}, {"kinetic", b.Kinetic}, {"explosive", b.Explosive}} {
		for i, v := range col.v {
			if math.IsInf(v, 0) || math.IsNaN(v) {
				f.set("bombing."+col.k+"."+itoa(i), nil) // JSON null, like the oracle's ZeroDivisionError
				continue
			}
			f.set("bombing."+col.k+"."+itoa(i), v)
		}
	}
}

// remoteRepsToSchema: outgoing remote reps (pyfa Fit.getRemoteReps at the scenario's spool, 0 and 1) and,
// summed per type, the per-item values (modules[id].remoteReps, drones[id].remoteReps).
func remoteRepsToSchema(f *flat, c *fitengine.ComputedFit) {
	rr := c.Derived.RemoteReps
	f.set("remoteReps.shield", rr.Shield)
	f.set("remoteReps.armor", rr.Armor)
	f.set("remoteReps.hull", rr.Hull)
	f.set("remoteReps.capacitor", rr.Capacitor)
	f.set("remoteReps.armorPreSpool", rr.ArmorPreSpool)
	f.set("remoteReps.armorFullSpool", rr.ArmorFullSpool)
	add := func(prefix string, typeID int, r *types.RemoteRepRates) {
		for _, kv := range []struct {
			k string
			v float64
		}{{"shield", r.Shield}, {"armor", r.Armor}, {"hull", r.Hull}, {"capacitor", r.Capacitor}} {
			k := prefix + itoa(typeID) + "." + kv.k
			prev, _ := f.vals[k].(float64)
			f.set(k, prev+kv.v)
		}
	}
	for i := 0; i < c.Modules.Len(); i++ {
		if _, m := c.Modules.At(i); m.RemoteReps != nil {
			add("remoteReps.moduleByType.", m.TypeID, m.RemoteReps)
		}
	}
	for i := 0; i < c.Drones.Len(); i++ {
		if _, d := c.Drones.At(i); d.RemoteReps != nil {
			add("remoteReps.droneByType.", d.TypeID, d.RemoteReps)
		}
	}
}

// flattenAny flattens the oracle's nested stats; keys follow `order`'s key order first (so a diff lists
// in the same order as the TS harness), then any key only pyfa has, sorted.
func flattenAny(stats map[string]any, order *flat) *flat {
	tmp := map[string]any{}
	var walk func(prefix string, m map[string]any)
	walk = func(prefix string, m map[string]any) {
		for k, v := range m {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			if sub, ok := v.(map[string]any); ok {
				walk(key, sub)
			} else {
				tmp[key] = v
			}
		}
	}
	walk("", stats)
	out := newFlat()
	for _, k := range order.keys {
		if v, ok := tmp[k]; ok {
			out.set(k, v)
			delete(tmp, k)
		}
	}
	rest := make([]string, 0, len(tmp))
	for k := range tmp {
		rest = append(rest, k)
	}
	sort.Strings(rest)
	for _, k := range rest {
		out.set(k, tmp[k])
	}
	return out
}

type statDiff struct {
	Ship     string   `json:"ship"`
	ShipID   int      `json:"shipId"`
	FitType  string   `json:"fitType"`
	Key      string   `json:"key"`
	Ours     any      `json:"ours"`
	Pyfa     any      `json:"pyfa"`
	AbsDelta *float64 `json:"absDelta"`
	PctDelta *float64 `json:"pctDelta"`
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	}
	return 0, false
}

// diffStats returns every leaf that differs beyond tolerance. Booleans must match exactly; null on one
// side but a real number on the other is a difference (when the present side is non-trivial).
func diffStats(ours, pyfa *flat, tol, eps float64) []statDiff {
	var diffs []statDiff
	keys := append([]string(nil), ours.keys...)
	for _, k := range pyfa.keys {
		if _, ok := ours.vals[k]; !ok {
			keys = append(keys, k)
		}
	}
	for _, key := range keys {
		a, b := ours.vals[key], pyfa.vals[key]
		_, aBool := a.(bool)
		_, bBool := b.(bool)
		if aBool || bBool {
			if a != b {
				diffs = append(diffs, statDiff{Key: key, Ours: a, Pyfa: b})
			}
			continue
		}
		an, aok := num(a)
		bn, bok := num(b)
		if !aok && !bok {
			continue
		}
		if !aok || !bok || math.IsNaN(an) || math.IsNaN(bn) {
			present, has := an, aok
			if !aok {
				present, has = bn, bok
			}
			if has && math.Abs(present) > eps {
				diffs = append(diffs, statDiff{Key: key, Ours: a, Pyfa: b})
			}
			continue
		}
		abs := math.Abs(an - bn)
		// Burnout cycles are whole numbers (floor in heat.py): one cycle off is a real diff, even where the
		// relative tolerance would hide it (119 vs 118).
		exact := strings.HasPrefix(key, "heat.") && strings.HasSuffix(key, ".cycles")
		if (exact && an != bn) || (!exact && abs > math.Max(tol*math.Abs(bn), eps)) {
			d := statDiff{Key: key, Ours: an, Pyfa: bn, AbsDelta: &abs}
			if bn != 0 {
				p := (an - bn) / math.Abs(bn) * 100
				d.PctDelta = &p
			}
			diffs = append(diffs, d)
		}
	}
	return diffs
}

// incomingRepsToSchema: remote repairs received from projected sources after pyfa's diminishing returns
// (Fit._getApplied*Rr), derived.incomingReps.
func incomingRepsToSchema(f *flat, c *fitengine.ComputedFit) {
	in := c.Derived.IncomingReps
	for _, kv := range []struct {
		k string
		v float64
	}{{"shield", in.Shield}, {"armor", in.Armor}, {"hull", in.Hull}, {"armorPreSpool", in.ArmorPreSpool}, {"armorFullSpool", in.ArmorFullSpool}} {
		if math.IsInf(kv.v, 0) || math.IsNaN(kv.v) {
			f.set("incomingReps."+kv.k, nil)
			continue
		}
		f.set("incomingReps."+kv.k, kv.v)
	}
}
