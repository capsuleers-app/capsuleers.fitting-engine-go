// Package graphs: grafici del fit tool come serie campionate (porting di pyfa graphs/data/*: getter.py
// dei grafici, i limiter dei graph.py). Gemello di src/graphs/ di eve-fit-engine. Il client disegna e
// basta: tutto cio' che ha una formula di pyfa sta qui (piano SITE-230 §B).
package graphs

import (
	"fmt"
	"math"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/derived"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/engine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/jsmath"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// AuMeters e' AU_METERS di graphs/data/fitWarpTime/getter.py.
const AuMeters = 149597870700.0

const (
	attrScanSpeed         = 79
	attrBaseWarpSpeed     = 1281
	attrWarpCapacitorNeed = 153
)

// Recompute ricalcola i modificatori di un fit modificato (velocita' subwarp del grafico del warp).
type Recompute func(fit *types.Fit, opts *engine.ComputeFitOptions) (*engine.FitState, error)

// Compute e' FitGraph.getPlotPoints di pyfa per una richiesta: limiter, getter, curve e marcatori.
func Compute(st *engine.FitState, fit *types.Fit, ds *types.FittingDataset, opts *engine.ComputeFitOptions,
	req *types.GraphRequest, recompute Recompute) (*types.GraphResult, error) {
	res := &types.GraphResult{Graph: req.Graph, X: req.X, Y: req.Y, Series: []types.GraphSeries{}, Markers: []types.GraphMarker{}, Unsupported: []string{}, DataGaps: []string{}}
	ship := st.Ship
	lo, hi := req.Range[0], req.Range[1]
	total := func(xs, ys []float64) {
		res.Series = append(res.Series, types.GraphSeries{Key: "total", Kind: "TOTAL", SourceIDs: []string{}, Xs: xs, Ys: ys})
	}
	switch req.Graph {
	case "capacitor":
		capacity := ship.GetFinal(engine.AttrCapacitorCapacity, 0)
		regenTime := ship.GetFinal(engine.AttrCapacitorRechargeRate, 0) / 1000
		t0 := capacity
		if req.Params.CapAmountT0 != nil {
			t0 = *req.Params.CapAmountT0
		}
		t0 = clamp(t0, 0, capacity)
		useCapsim := req.Params.UseCapsim == nil || *req.Params.UseCapsim
		var xLim [2]float64
		switch req.X {
		case "time":
			xLim = [2]float64{0, 3600}
		case "capAmount":
			xLim = [2]float64{0, capacity}
		default:
			return nil, badAxis(req)
		}
		lo, hi = clamp(lo, xLim[0], xLim[1]), clamp(hi, xLim[0], xLim[1])
		amount := func(t float64) float64 { return CapAmount(capacity, regenTime, t0, t) }
		switch {
		case req.X == "time" && req.Y == "capAmount":
			if useCapsim {
				if trace := derived.RunCapSimTrace(st.Ctx, ds, t0, 3600); trace != nil && len(trace.Times) > 0 {
					xs, ys := capSimRange(trace, lo, hi, capacity, regenTime, t0)
					total(xs, ys)
					// Cap a vuoto: la simulazione finisce a 0 dentro l'intervallo (pyfa smette di disegnare).
					n := len(trace.Times)
					if trace.Caps[n-1] == 0 {
						res.Markers = append(res.Markers, types.GraphMarker{Key: "capEmpty", X: trace.Times[n-1]})
					}
					return res, nil
				}
			}
			total(smoothRange(lo, hi, 200, 0, amount))
		case req.X == "time" && req.Y == "capRegen":
			total(smoothRange(lo, hi, 200, 0, func(t float64) float64 { return CapRegen(capacity, regenTime, amount(t)) }))
		case req.X == "capAmount" && req.Y == "capAmount":
			total(smoothRange(lo, hi, 200, 0, func(c float64) float64 { return c }))
		case req.X == "capAmount" && req.Y == "capRegen":
			total(smoothRange(lo, hi, 200, 0, func(c float64) float64 { return CapRegen(capacity, regenTime, c) }))
			res.Markers = append(res.Markers, types.GraphMarker{Key: "peak", X: float64(0.25 * capacity)})
		default:
			return nil, badAxis(req)
		}
	case "shieldRegen":
		shield := ship.GetFinal(engine.AttrShieldCapacity, 0)
		regenTime := ship.GetFinal(engine.AttrShieldRechargeRate, 0) / 1000
		t0 := 0.0
		if req.Params.ShieldAmountT0 != nil {
			t0 = *req.Params.ShieldAmountT0
		}
		t0 = clamp(t0, 0, shield)
		if req.X == "shieldAmount" {
			lo, hi = clamp(lo, 0, shield), clamp(hi, 0, shield)
		}
		amount := func(t float64) float64 { return CapAmount(shield, regenTime, t0, t) }
		switch {
		case req.X == "time" && req.Y == "shieldAmount":
			total(smoothRange(lo, hi, 200, 0, amount))
		case req.X == "time" && req.Y == "shieldRegen":
			total(smoothRange(lo, hi, 200, 0, func(t float64) float64 { return CapRegen(shield, regenTime, amount(t)) }))
		case req.X == "shieldAmount" && req.Y == "shieldAmount":
			total(smoothRange(lo, hi, 200, 0, func(c float64) float64 { return c }))
		case req.X == "shieldAmount" && req.Y == "shieldRegen":
			total(smoothRange(lo, hi, 200, 0, func(c float64) float64 { return CapRegen(shield, regenTime, c) }))
			res.Markers = append(res.Markers, types.GraphMarker{Key: "peak", X: float64(0.25 * shield)})
		default:
			return nil, badAxis(req)
		}
	case "lockTime":
		if req.X != "tgtSigRad" || req.Y != "time" {
			return nil, badAxis(req)
		}
		lo, hi = clamp(lo, 1, math.Inf(1)), clamp(hi, 1, math.Inf(1))
		scanRes := ship.GetFinal(engine.AttrScanResolution, 0)
		scanSpeed := ship.GetFinal(attrScanSpeed, 0)
		total(smoothRange(lo, hi, 200, 0, func(sig float64) float64 { return LockTime(scanRes, scanSpeed, sig) }))
	case "mobility":
		if req.X != "time" {
			return nil, badAxis(req)
		}
		maxSpeed := ship.GetFinal(engine.AttrMaxVelocity, 0)
		mass := ship.GetFinal(engine.AttrMass, 0)
		agility := ship.GetFinal(engine.AttrAgility, 0)
		tgtMass, tgtInertia := 1300e6, 0.015
		if req.Params.TgtMass != nil {
			tgtMass = *req.Params.TgtMass
		}
		if req.Params.TgtInertia != nil {
			tgtInertia = *req.Params.TgtInertia
		}
		speed := func(t float64) float64 { return maxSpeed * (1 - math.Exp((-t*1000000)/(agility*mass))) }
		bumpSpeed := func(t float64) float64 {
			bumperMass := mass / 1e6
			return (2 * speed(t) * bumperMass) / (bumperMass + tgtMass/1e6)
		}
		var f func(float64) float64
		switch req.Y {
		case "speed":
			f = speed
		case "distance":
			f = func(t float64) float64 {
				dt := float64(maxSpeed*t) + maxSpeed*agility*mass*math.Exp((-t*1000000)/(agility*mass))/1000000
				d0 := float64(maxSpeed*0) + maxSpeed*agility*mass*math.Exp((-0*1000000)/(agility*mass))/1000000
				return dt - d0
			}
		case "momentum":
			f = func(t float64) float64 { return speed(t) * mass }
		case "bumpSpeed":
			f = bumpSpeed
		case "bumpDistance":
			f = func(t float64) float64 { return bumpSpeed(t) * (tgtMass / 1e6) * tgtInertia }
		default:
			return nil, badAxis(req)
		}
		total(smoothRange(lo, hi, 200, 0, f))
		// Allineamento (Fit.alignTime di pyfa): -ln(0,25) * agilita' * massa / 1e6.
		res.Markers = append(res.Markers, types.GraphMarker{Key: "align", X: -math.Log(0.25) * agility * mass / 1000000})
	case "warpTime":
		if req.X != "distance" || req.Y != "time" {
			return nil, badAxis(req)
		}
		maxDist := MaxWarpDistance(ship) * AuMeters
		lo, hi = clamp(lo, 0, maxDist), clamp(hi, 0, maxDist)
		subwarp, err := subwarpSpeed(fit, ds, opts, recompute)
		if err != nil {
			return nil, err
		}
		warpSpeed := orElse(ship.GetFinal(attrBaseWarpSpeed, 0), 1) * orElse(ship.GetFinal(engine.AttrWarpSpeedMultiplier, 0), 1)
		total(smoothRange(lo, hi, 500, 0, func(d float64) float64 { return TimeInWarp(warpSpeed, subwarp, d) }))
	case "damage":
		if err := computeDamage(res, st, fit, ds, req, lo, hi); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("graph: unknown graph %q", req.Graph)
	}
	return res, nil
}

func badAxis(req *types.GraphRequest) error {
	return fmt.Errorf("graph %s: unsupported axes x=%q y=%q", req.Graph, req.X, req.Y)
}

// clamp e' FitGraph.__limitToRange.
func clamp(v, lo, hi float64) float64 {
	return jsmath.Min(jsmath.Max(v, lo), hi)
}

// orElse e' `x or d` di Python su numeri.
func orElse(x, d float64) float64 {
	if x == 0 || math.IsNaN(x) {
		return d
	}
	return x
}

// smoothRange e' SmoothPointGetter.getRange: res+1 punti equidistanti e, se extraDepth > 0, punti
// intermedi dove y cambia. Come pyfa, il ramo sinistro della ricorsione riparte dal punto PRECEDENTE del
// ciclo esterno (prevX/prevY della closure), non da x1: lo si riproduce per avere gli stessi punti.
func smoothRange(lo, hi float64, res, extraDepth int, calc func(float64) float64) ([]float64, []float64) {
	xs, ys := []float64{}, []float64{}
	prevX, prevY := 0.0, 0.0
	hasPrev := false
	var addExtra func(x1, y1, x2, y2 float64, depth int)
	addExtra = func(x1, y1, x2, y2 float64, depth int) {
		if depth <= 0 || y1 == y2 {
			return
		}
		newX := (x1 + x2) / 2
		newY := calc(newX)
		addExtra(prevX, prevY, newX, newY, depth-1)
		xs = append(xs, newX)
		ys = append(ys, newY)
		addExtra(newX, newY, x2, y2, depth-1)
	}
	for _, x := range xIterLinear(lo, hi, res) {
		y := calc(x)
		if hasPrev && !math.IsNaN(prevY) {
			addExtra(prevX, prevY, x, y, extraDepth)
		}
		prevX, prevY, hasPrev = x, y, true
		xs = append(xs, x)
		ys = append(ys, y)
	}
	return xs, ys
}

// xIterLinear e' SmoothPointGetter._xIterLinear.
func xIterLinear(a, b float64, res int) []float64 {
	xLow, xHigh := jsmath.Min(a, b), jsmath.Max(a, b)
	step := (xHigh - xLow) / float64(res)
	if step == 0 || math.IsNaN(step) {
		return []float64{xLow}
	}
	out := make([]float64, 0, res+1)
	for i := 0; i <= res; i++ {
		out = append(out, xLow+float64(step*float64(i)))
	}
	return out
}

// CapAmount e' calculateCapAmount (fitCapacitor) = calculateShieldAmount (fitShieldRegen).
func CapAmount(maxAmount, regenTime, t0, t float64) float64 {
	b := 1 + float64(math.Exp(5*-t/regenTime)*(math.Sqrt(t0/maxAmount)-1))
	return maxAmount * (b * b)
}

// CapRegen e' calculateCapRegen = calculateShieldRegen.
func CapRegen(maxAmount, regenTime, current float64) float64 {
	return 10 * maxAmount / regenTime * (math.Sqrt(current/maxAmount) - current/maxAmount)
}

// LockTime e' Fit.calculateLockTime + eos.calc.calculateLockTime.
func LockTime(scanRes, scanSpeed, sig float64) float64 {
	if scanRes > 0 {
		if sig == 0 {
			return math.NaN()
		}
		a := math.Asinh(sig)
		return jsmath.Min(40000/scanRes/(a*a), 30*60)
	}
	return scanSpeed / 1000.0
}

// MaxWarpDistance e' Fit.maxWarpDistance (AU).
func MaxWarpDistance(ship *engine.ItemState) float64 {
	capacity := ship.GetFinal(engine.AttrCapacitorCapacity, 0)
	mass := ship.GetFinal(engine.AttrMass, 0)
	need := ship.GetFinal(attrWarpCapacitorNeed, 0)
	if need == 0 {
		return 0
	}
	return capacity / (mass * need)
}

// TimeInWarp e' calculate_time_in_warp (warp in AU/s, subwarp in m/s, distanza in m).
func TimeInWarp(maxWarpSpeed, maxSubwarpSpeed, warpDist float64) float64 {
	if warpDist == 0 {
		return 0
	}
	kAccel := maxWarpSpeed
	kDecel := jsmath.Min(maxWarpSpeed/3, 2)
	dropout := jsmath.Min(maxSubwarpSpeed/2, 100)
	maxMs := maxWarpSpeed * AuMeters
	accelDist := AuMeters
	decelDist := maxMs / kDecel
	minimumDist := accelDist + decelDist
	cruise := 0.0
	if minimumDist > warpDist {
		maxMs = warpDist * kAccel * kDecel / (kAccel + kDecel)
	} else {
		cruise = (warpDist - minimumDist) / maxMs
	}
	accel := math.Log(maxMs/kAccel) / kAccel
	decel := math.Log(maxMs/dropout) / kDecel
	return cruise + accel + decel
}

// warpDisallowedGroups: SubwarpSpeedCache.getSubwarpSpeed (fitWarpTime/cache.py).
var warpDisallowedGroups = []string{"Propulsion Module", "Mass Entanglers", "Cloaking Device", "Siege Module",
	"Super Weapon", "Cynosural Field Generator", "Clone Vat Bay", "Jump Portal Generator"}

// subwarpSpeed: velocita' massima con i moduli attivi di quei gruppi ONLINE e senza proiezioni ostili
// (pyfa spegne fit/moduli/droni/fighter proiettati, tranne gli effetti di sistema esclusivi).
func subwarpSpeed(fit *types.Fit, ds *types.FittingDataset, opts *engine.ComputeFitOptions, recompute Recompute) (float64, error) {
	f := *fit
	f.Modules = append([]types.FitModule(nil), fit.Modules...)
	for i := range f.Modules {
		m := &f.Modules[i]
		if m.State != types.StateActive && m.State != types.StateOverload {
			continue
		}
		t, ok := ds.GetType(m.TypeID)
		if !ok {
			continue
		}
		g, ok := ds.Groups.Get(t.GroupID)
		if !ok || g.Name == nil {
			continue
		}
		for _, name := range warpDisallowedGroups {
			if *g.Name == name {
				m.State = types.StateOnline
				break
			}
		}
	}
	o := *opts
	o.Projected = nil
	st, err := recompute(&f, &o)
	if err != nil {
		return 0, err
	}
	return st.Ship.GetFinal(engine.AttrMaxVelocity, 0), nil
}

// capSimRange e' Time2CapAmountGetter.getRange col simulatore (dati di Fit.getCapSimData).
func capSimRange(trace *derived.CapSimTrace, minTime, maxTime, maxCap, regenTime, t0 float64) ([]float64, []float64) {
	xs, ys := []float64{}, []float64{}
	n := len(trace.Times)
	simMax := trace.Times[n-1]
	maxTime = jsmath.Min(maxTime, simMax)
	maxPointXDistance := (maxTime - minTime) / 200
	// Ultimo punto prima dell'intervallo.
	beforeIdx := -1
	for i := 0; i < n && trace.Times[i] < minTime; i++ {
		beforeIdx = i
	}
	if beforeIdx >= 0 && trace.Times[beforeIdx] == simMax {
		return xs, ys
	}
	plotRegen := func(prevTime, prevCap, currentTime float64) {
		if !(maxPointXDistance > 0) {
			return
		}
		amount := math.Ceil((currentTime - prevTime) / maxPointXDistance)
		length := (currentTime - prevTime) / amount
		for i := 1.0; i <= amount; i++ {
			t := prevTime + float64(length*i)
			xs = append(xs, t)
			ys = append(ys, CapAmount(maxCap, regenTime, prevCap, t-prevTime))
		}
	}
	prevTime := minTime
	var prevCap float64
	if beforeIdx >= 0 {
		prevCap = CapAmount(maxCap, regenTime, trace.Caps[beforeIdx], prevTime-trace.Times[beforeIdx])
	} else {
		prevCap = CapAmount(maxCap, regenTime, t0, prevTime)
	}
	xs = append(xs, prevTime)
	ys = append(ys, prevCap)
	for i := 0; i < n; i++ {
		t := trace.Times[i]
		if t < minTime || t > maxTime {
			continue
		}
		if t > prevTime {
			plotRegen(prevTime, prevCap, t)
		}
		xs = append(xs, t)
		ys = append(ys, trace.Caps[i])
		prevTime, prevCap = t, trace.Caps[i]
	}
	if maxTime > prevTime {
		plotRegen(prevTime, prevCap, maxTime)
	}
	return xs, ys
}
