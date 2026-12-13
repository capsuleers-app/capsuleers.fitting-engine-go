package graphs

// Grafico del danno (pyfa graphs/data/fitDamageStats): getter.py (assi distanza, tempo, velocita' e firma
// del bersaglio; y = dps, volley, danno inflitto), calc/application.py (applicazione per arma),
// calc/projected.py + cache/projected.py (web e target painter della sorgente sul bersaglio),
// cache/time.py (cicli, reload e spool nel tempo). Bersaglio = profilo (TargetProfile di pyfa), non un fit.
// Coperti: torrette, lanciamissili (anche FoF), smartbomb, droni. Fighter, breacher, bombe, doomsday e
// vorton non sono portati: finiscono in GraphResult.Unsupported e NON entrano nelle curve.

import (
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/derived"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/engine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/jsmath"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/omap"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// FloatUnerr e' eos.utils.float.floatUnerr: round(value, 7 - ceil(log10|value|)) di Python, cioe' le
// cifre significative che restano dopo quell'arrotondamento decimale, arrotondate correttamente sul valore
// binario (formato 'e': il formato 'f' di strconv perde i denormali). Python lascia il valore intatto oltre
// 323 decimali (NDIGITS_MAX).
func FloatUnerr(v float64) float64 {
	if v == 0 || math.IsInf(v, 1) || math.IsNaN(v) {
		return v
	}
	nd := 7 - int(math.Ceil(math.Log10(math.Abs(v))))
	if nd > 323 {
		return v
	}
	sig := nd + int(math.Floor(math.Log10(math.Abs(v)))) + 1
	if sig <= 0 {
		// Python: multiplo di 10^-nd piu' vicino (0 o +-10^-nd).
		p := math.Pow(10, float64(-nd))
		if math.Abs(v) > p/2 {
			return math.Copysign(p, v)
		}
		return math.Copysign(0, v)
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'e', sig-1, 64), 64)
	return r
}

// dmg e' DmgTypes senza breacher: em, termico, cinetico, esplosivo.
type dmg [4]float64

func (d dmg) total() float64 { return d[0] + d[1] + d[2] + d[3] }

func (d dmg) scale(f float64) dmg { return dmg{d[0] * f, d[1] * f, d[2] * f, d[3] * f} }

func (d dmg) add(o dmg) dmg { return dmg{d[0] + o[0], d[1] + o[1], d[2] + o[2], d[3] + o[3]} }

func (d dmg) div(f float64) dmg { return dmg{d[0] / f, d[1] / f, d[2] / f, d[3] / f} }

// eq e' DmgTypes.__eq__ (confronto a floatUnerr).
func (d dmg) eq(o dmg) bool {
	for i := 0; i < 4; i++ {
		if FloatUnerr(d[i]) != FloatUnerr(o[i]) {
			return false
		}
	}
	return true
}

const (
	kindTurret    = "TURRET"
	kindMissile   = "MISSILE"
	kindSmartbomb = "SMARTBOMB"
	kindDrone     = "DRONE"
)

// dealer: un "key" della mappa di pyfa (modulo o stack di droni).
type dealer struct {
	id, kind, group string
	item            *engine.ItemState
	typeID          int
	chargeTypeID    *int
	count           float64
	volley          dmg // getVolley alle stat correnti (spool = opzione del motore)
	dps             dmg // getDps alle stat correnti
	// Ciclo per la cache del tempo (getCycleParametersForDps(reloadOverride=True)).
	activeMs, inactiveMs, reloadMs, numShots float64
	baseVolley                               dmg // volley senza spool
	spoolMax, spoolStep                      float64
}

type damageCtx struct {
	st          *engine.FitState
	ds          *types.FittingDataset
	names       *nameIndex
	shipRadius  float64
	shipRadOK   bool
	radiusGap   bool // un raggio servito alla curva manca nel dataset (letto come 0)
	maxTarget   float64
	droneRange  float64
	ignoreLock  bool
	ignoreDCR   bool
	ignoreRes   bool
	applyProj   bool
	droneMode   string
	tgtMaxSpeed float64
	tgtSig      float64
	tgtRadius   float64
	resists     [4]float64
	dealers     []*dealer
	webMods     []projData
	tpMods      []projData
	webDrones   []projData
	tpDrones    []projData
	timeCache   *timeCache
}

// nameIndex: attributi per nome (pyfa legge per nome). Tabella fissa (ID di CCP, verificati sull'eve.db
// di pyfa al pin): attributes.json del bundle e' potato e non nomina tutti gli attributi che i type portano.
type nameIndex struct {
	attrs map[string]int // solo lookup
	ds    *types.FittingDataset
}

var graphAttrIDs = map[string]int{
	"agility": 70, "aoeCloudSize": 654, "aoeDamageReductionFactor": 1353, "aoeVelocity": 653, "capacity": 38,
	"cargoScanRange": 126, "chargeRate": 56, "crystalsGetDamaged": 786, "crystalVolatilityChance": 783,
	"crystalVolatilityDamage": 784, "doomsdayAOERange": 2279, "duration": 73, "durationECMJammerBurstProjector": 2398,
	"durationHighisGood": 3115, "durationSensorDampeningBurstProjector": 2399,
	"durationTargetIlluminationBurstProjector": 2400, "durationWeaponDisruptionBurstProjector": 2397,
	"ecmBurstRange": 142, "ECMRangeOptimal": 936, "empFieldRange": 99, "explosionDelay": 281, "falloff": 158,
	"falloffEffectiveness": 2044, "hp": 9, "mass": 4, "maxFOFTargetRange": 2700, "maxRange": 54, "maxVelocity": 37,
	"moduleReactivationDelay": 669, "optimalSigRadius": 620, "powerTransferRange": 91, "radius": 162,
	"reloadTime": 1795, "shieldTransferRange": 87, "shipScanFalloff": 510, "shipScanRange": 125,
	"signatureRadiusBonus": 554, "speed": 51, "speedFactor": 20, "surveyScanRange": 197, "trackingSpeed": 160,
	"volume": 161, "warpScrambleRange": 103,
}

// graphEffectIDs: effetti per nome (dgmeffects di pyfa al pin).
var graphEffectIDs = map[string]int{
	"ChainLightning": 8037, "doomsdayAOEPaint": 6478, "doomsdayAOEWeb": 6476, "dotMissileLaunching": 12174,
	"fofMissileLaunching": 104, "launcherFitted": 40, "remoteTargetPaintEntity": 6692, "remoteTargetPaintFalloff": 6425,
	"remoteWebifierEntity": 6690, "remoteWebifierFalloff": 6426, "structureModuleEffectStasisWebifier": 6682,
	"structureModuleEffectTargetPainter": 6683,
}

func newNameIndex(ds *types.FittingDataset) *nameIndex {
	return &nameIndex{attrs: graphAttrIDs, ds: ds}
}

// attr e' getModifiedItemAttr(name, def) di pyfa: def se l'item non ha l'attributo e nessuno lo modifica;
// se il type non lo porta ma un modificatore lo tocca, pyfa parte dal defaultValue dell'attributo
// (getAttrDefault), mentre il motore parte da 0 per le operazioni non moltiplicative (es. il +25 % di
// falloff dei disintegratori: pyfa 1,25 m, motore 0). Qui si segue pyfa.
func (n *nameIndex) attr(item *engine.ItemState, name string, def float64) float64 {
	id, ok := n.attrs[name]
	if !ok || item == nil || !item.HasAttr(id) {
		return def
	}
	if !typeHasAttr(item.Type, id) && id != engine.AttrMass && id != engine.AttrVolume && id != engine.AttrCapacity {
		ma, _ := item.Attrs.Get(id)
		if len(ma.Afflictions) == 0 {
			return def
		}
		if a, ok := n.ds.Attributes.Get(id); ok && a.DefaultValue != ma.Base {
			cp := engine.NewModifiedAttribute(id, a.DefaultValue)
			for _, af := range ma.Afflictions {
				cp.AddAffliction(af)
			}
			return cp.Compute(nil)
		}
	}
	return item.GetFinal(id, def)
}

func typeHasAttr(t *types.SdeType, id int) bool {
	if t == nil {
		return false
	}
	for _, a := range t.Attributes {
		if a.ID == id {
			return true
		}
	}
	return false
}

func (n *nameIndex) has(item *engine.ItemState, name string) bool {
	id, ok := n.attrs[name]
	return ok && item != nil && item.HasAttr(id)
}

// base e' item.attributes[name].value (valore del type, senza modificatori).
func (n *nameIndex) base(item *engine.ItemState, name string) (float64, bool) {
	id, ok := n.attrs[name]
	if !ok || item == nil {
		return 0, false
	}
	return item.GetBase(id)
}

func hasEffect(_ *types.FittingDataset, item *engine.ItemState, name string) bool {
	id, ok := graphEffectIDs[name]
	if !ok {
		panic("graphs: unknown effect " + name)
	}
	return item != nil && item.EffectIDs.Has(id)
}

func groupName(ds *types.FittingDataset, item *engine.ItemState) string {
	if g, ok := ds.Groups.Get(item.GroupID); ok && g.Name != nil {
		return *g.Name
	}
	return ""
}

// moduleMaxRange e' Module.maxRange.
func (c *damageCtx) moduleMaxRange(m *engine.ItemState) (float64, bool) {
	for _, a := range []string{"maxRange", "shieldTransferRange", "powerTransferRange", "energyDestabilizationRange",
		"empFieldRange", "ecmBurstRange", "warpScrambleRange", "cargoScanRange", "shipScanRange", "surveyScanRange"} {
		if v := c.names.attr(m, a, 0); v != 0 {
			return v, true
		}
	}
	lo, hi, chance, ok := c.missileMaxRangeData(m)
	if !ok {
		return 0, false
	}
	return float64(lo*(1-chance)) + float64(hi*chance), true
}

// moduleFalloff e' Module.falloff.
func (c *damageCtx) moduleFalloff(m *engine.ItemState) float64 {
	for _, a := range []string{"falloffEffectiveness", "falloff", "shipScanFalloff"} {
		if v := c.names.attr(m, a, 0); v != 0 {
			return v
		}
	}
	return 0
}

func (c *damageCtx) droneMaxRange(d *engine.ItemState) float64 {
	for _, a := range []string{"shieldTransferRange", "powerTransferRange", "energyDestabilizationRange", "empFieldRange",
		"ecmBurstRange", "maxRange", "ECMRangeOptimal"} {
		if v := c.names.attr(d, a, 0); v != 0 {
			return v
		}
	}
	return 0
}

func (c *damageCtx) droneFalloff(d *engine.ItemState) float64 {
	for _, a := range []string{"falloff", "falloffEffectiveness"} {
		if v := c.names.attr(d, a, 0); v != 0 {
			return v
		}
	}
	return 0
}

// missileMaxRangeData e' Module.missileMaxRangeData: (lowerRange, higherRange, higherChance).
func (c *damageCtx) missileMaxRangeData(m *engine.ItemState) (float64, float64, float64, bool) {
	ch := m.Charge
	if ch == nil {
		return 0, 0, 0, false
	}
	if g := groupName(c.ds, ch); g == "Scanner Probe" || g == "Survey Probe" {
		return 0, 0, 0, false
	}
	maxVelocity := c.names.attr(ch, "maxVelocity", 0)
	if maxVelocity == 0 {
		return 0, 0, 0, false
	}
	atkRadius := c.atkRadius()
	flightTime := FloatUnerr(c.names.attr(ch, "explosionDelay", 0)/1000 + atkRadius/maxVelocity)
	mass := c.names.attr(ch, "mass", 0)
	agility := c.names.attr(ch, "agility", 0)
	calcRange := func(ft float64) float64 {
		accel := jsmath.Min(ft, mass*agility/1000000)
		during := maxVelocity / 2 * accel
		full := maxVelocity * (ft - accel)
		return during + full
	}
	lowerTime, higherTime := math.Floor(flightTime), math.Ceil(flightTime)
	lower, higher := calcRange(lowerTime), calcRange(higherTime)
	if hasEffect(c.ds, ch, "fofMissileLaunching") {
		if limit := c.names.attr(ch, "maxFOFTargetRange", 0); limit != 0 {
			lower, higher = jsmath.Min(lower, limit), jsmath.Min(higher, limit)
		}
	}
	lower = jsmath.Max(0, lower-atkRadius)
	higher = jsmath.Max(0, higher-atkRadius)
	return lower, higher, flightTime - lowerTime, true
}

// RangeFactor e' eos.calc.calculateRangeFactor (distance nil = 1).
func RangeFactor(optimal, falloff float64, distance *float64, restricted bool) float64 {
	if distance == nil {
		return 1
	}
	d := *distance
	if falloff > 0 {
		if restricted && d > optimal+float64(3*falloff) {
			return 0
		}
		r := jsmath.Max(0, d-optimal) / falloff
		return math.Pow(0.5, r*r)
	} else if d <= optimal {
		return 1
	}
	return 0
}

const attrRadius = 162

// transversal e' la velocita' trasversale di _calcAngularSpeed.
func transversal(atkSpeed, atkAngle, tgtSpeed, tgtAngle float64) float64 {
	a := atkAngle * math.Pi / 180
	t := tgtAngle * math.Pi / 180
	return math.Abs(float64(atkSpeed*math.Sin(a)) - float64(tgtSpeed*math.Sin(t)))
}

// radiusOf e' getModifiedItemAttr('radius'): nel bundle il raggio sta sul type (campo come mass), non tra
// gli attributi dogma. ok=false se il dataset non lo porta (bundle precedente al campo).
func radiusOf(item *engine.ItemState) (float64, bool) {
	if item == nil {
		return 0, false
	}
	if item.HasAttr(attrRadius) {
		return item.GetFinal(attrRadius, 0), true
	}
	if item.Type != nil && item.Type.Radius != nil {
		return *item.Type.Radius, true
	}
	return 0, false
}

// atkRadius e' src.getRadius(): segna la lacuna se il raggio della nave manca.
func (c *damageCtx) atkRadius() float64 {
	if !c.shipRadOK {
		c.radiusGap = true
	}
	return c.shipRadius
}

func (c *damageCtx) radiusOf(item *engine.ItemState) float64 {
	v, ok := radiusOf(item)
	if !ok {
		c.radiusGap = true
	}
	return v
}

func angularSpeed(atkSpeed, atkAngle, atkRadius float64, distance *float64, tgtSpeed, tgtAngle, tgtRadius float64) float64 {
	if distance == nil {
		return 0
	}
	ctc := atkRadius + *distance + tgtRadius
	trans := transversal(atkSpeed, atkAngle, tgtSpeed, tgtAngle)
	if ctc == 0 {
		if trans == 0 {
			return 0
		}
		return math.Inf(1)
	}
	return trans / ctc
}

// turretChanceToHit e' _calcTurretChanceToHit (portata non ristretta: le torrette sparano a ogni distanza).
func turretChanceToHit(atkSpeed, atkAngle, atkRadius, optimal, falloff, tracking, optSig float64, distance *float64,
	tgtSpeed, tgtAngle, tgtRadius, tgtSig float64) float64 {
	ang := angularSpeed(atkSpeed, atkAngle, atkRadius, distance, tgtSpeed, tgtAngle, tgtRadius)
	rf := RangeFactor(optimal, falloff, distance, false)
	x := (ang * optSig) / (tracking * tgtSig)
	return rf * math.Pow(0.5, x*x)
}

// turretMult e' _calcTurretMult.
func turretMult(cth float64) float64 {
	wrecking := jsmath.Min(cth, 0.01)
	wreckingPart := wrecking * 3
	normal := cth - wrecking
	normalPart := 0.0
	if normal > 0 {
		avg := (0.01+cth)/2 + 0.49
		normalPart = normal * avg
	}
	return normalPart + wreckingPart
}

// missileFactor e' _calcMissileFactor.
func missileFactor(er, ev, drf, tgtSpeed, tgtSig float64) float64 {
	m := 1.0
	if er > 0 {
		m = jsmath.Min(m, tgtSig/er)
	}
	if tgtSpeed > 0 {
		m = jsmath.Min(m, math.Pow((ev*tgtSig)/(er*tgtSpeed), drf))
	}
	return m
}

func (c *damageCtx) inLock(distance *float64) bool {
	return distance == nil || c.ignoreLock || *distance <= c.maxTarget
}

func (c *damageCtx) inDroneRange(distance *float64) bool {
	return distance == nil || c.ignoreDCR || *distance <= c.droneRange
}

// application e' getApplicationPerKey (valori arrotondati con floatUnerr come pyfa).
func (c *damageCtx) application(atkSpeed, atkAngle float64, distance *float64, tgtSpeed, tgtAngle, tgtSig float64) []float64 {
	inLock := c.inLock(distance)
	inDrone := c.inDroneRange(distance)
	out := make([]float64, len(c.dealers))
	for i, d := range c.dealers {
		v := 0.0
		switch d.kind {
		case kindTurret:
			if inLock {
				optimal, _ := c.moduleMaxRange(d.item)
				// Il raggio entra solo nella velocita' angolare: con trasversale nulla non serve.
				r := 0.0
				if transversal(atkSpeed, atkAngle, tgtSpeed, tgtAngle) != 0 {
					r = c.atkRadius()
				}
				cth := turretChanceToHit(atkSpeed, atkAngle, r, optimal, c.moduleFalloff(d.item),
					c.names.attr(d.item, "trackingSpeed", 0), c.names.attr(d.item, "optimalSigRadius", 0),
					distance, tgtSpeed, tgtAngle, c.tgtRadius, tgtSig)
				v = turretMult(cth)
			}
		case kindMissile:
			if inLock || (d.item.Charge != nil && hasEffect(c.ds, d.item.Charge, "fofMissileLaunching")) {
				v = c.launcherMult(d.item, distance, tgtSpeed, tgtSig)
			}
		case kindSmartbomb:
			r, ok := c.moduleMaxRange(d.item)
			if ok && (distance == nil || *distance <= r) {
				v = 1
			}
		case kindDrone:
			if inLock && inDrone {
				v = c.droneMult(d.item, atkSpeed, atkAngle, distance, tgtSpeed, tgtAngle, tgtSig)
			}
		}
		out[i] = FloatUnerr(v)
	}
	return out
}

func (c *damageCtx) launcherMult(m *engine.ItemState, distance *float64, tgtSpeed, tgtSig float64) float64 {
	lower, higher, chance, ok := c.missileMaxRangeData(m)
	if !ok {
		return 0
	}
	df := 0.0
	switch {
	case distance == nil || *distance <= lower:
		df = 1
	case *distance <= higher:
		df = chance
	}
	ch := m.Charge
	return df * missileFactor(c.names.attr(ch, "aoeCloudSize", 0), c.names.attr(ch, "aoeVelocity", 0),
		c.names.attr(ch, "aoeDamageReductionFactor", 0), tgtSpeed, tgtSig)
}

func (c *damageCtx) droneMult(d *engine.ItemState, atkSpeed, atkAngle float64, distance *float64, tgtSpeed, tgtAngle, tgtSig float64) float64 {
	if distance != nil && ((!c.ignoreDCR && *distance > c.droneRange) || (!c.ignoreLock && *distance > c.maxTarget)) {
		return 0
	}
	droneSpeed := c.names.attr(d, "maxVelocity", 0)
	var cth float64
	if droneSpeed > 1 && ((c.droneMode == "auto" && droneSpeed >= tgtSpeed) || c.droneMode == "followTarget") {
		cth = 1
	} else {
		droneRadius := c.radiusOf(d)
		var cd *float64
		if distance != nil {
			v := *distance + c.atkRadius() - droneRadius
			cd = &v
		}
		cth = turretChanceToHit(jsmath.Min(atkSpeed, droneSpeed), atkAngle, droneRadius, c.droneMaxRange(d), c.droneFalloff(d),
			c.names.attr(d, "trackingSpeed", 0), c.names.attr(d, "optimalSigRadius", 0), cd, tgtSpeed, tgtAngle, c.tgtRadius, tgtSig)
	}
	return turretMult(cth)
}

// ---------------------------------------------------------------------------
// Web e target painter della sorgente (calc/projected.py, cache/projected.py). Il bersaglio e' un profilo:
// niente scram (getScrammables vuota), niente immunita'.

type projData struct {
	boost, optimal, falloff, speed, radius float64
	radiusOK                               bool
}

// mwRadius: raggio del drone che proietta (segna la lacuna solo quando serve davvero).
func (c *damageCtx) mwRadius(mw projData) float64 {
	if !mw.radiusOK {
		c.radiusGap = true
	}
	return mw.radius
}

func (c *damageCtx) collectProjected() {
	for _, m := range c.st.Ctx.Modules {
		if m.State != types.StateActive && m.State != types.StateOverload {
			continue
		}
		optimal, _ := c.moduleMaxRange(m)
		falloff := c.moduleFalloff(m)
		for _, e := range []string{"remoteWebifierFalloff", "structureModuleEffectStasisWebifier"} {
			if hasEffect(c.ds, m, e) {
				c.webMods = append(c.webMods, projData{boost: c.names.attr(m, "speedFactor", 0), optimal: optimal, falloff: falloff})
			}
		}
		if hasEffect(c.ds, m, "doomsdayAOEWeb") {
			c.webMods = append(c.webMods, projData{boost: c.names.attr(m, "speedFactor", 0),
				optimal: jsmath.Max(0, optimal+c.names.attr(m, "doomsdayAOERange", 0)), falloff: falloff})
		}
		for _, e := range []string{"remoteTargetPaintFalloff", "structureModuleEffectTargetPainter"} {
			if hasEffect(c.ds, m, e) {
				c.tpMods = append(c.tpMods, projData{boost: c.names.attr(m, "signatureRadiusBonus", 0), optimal: optimal, falloff: falloff})
			}
		}
		if hasEffect(c.ds, m, "doomsdayAOEPaint") {
			c.tpMods = append(c.tpMods, projData{boost: c.names.attr(m, "signatureRadiusBonus", 0),
				optimal: jsmath.Max(0, optimal+c.names.attr(m, "doomsdayAOERange", 0)), falloff: falloff})
		}
	}
	for _, d := range c.st.Ctx.Drones {
		active := c.droneActive(d)
		if active <= 0 {
			continue
		}
		radius, radiusOK := radiusOf(d)
		pd := func(boostAttr string) projData {
			return projData{boost: c.names.attr(d, boostAttr, 0), optimal: c.droneMaxRange(d), falloff: c.droneFalloff(d),
				speed: c.names.attr(d, "maxVelocity", 0), radius: radius, radiusOK: radiusOK}
		}
		for i := 0.0; i < active; i++ {
			if hasEffect(c.ds, d, "remoteWebifierEntity") {
				c.webDrones = append(c.webDrones, pd("speedFactor"))
			}
		}
		for i := 0.0; i < active; i++ {
			if hasEffect(c.ds, d, "remoteTargetPaintEntity") {
				c.tpDrones = append(c.tpDrones, pd("signatureRadiusBonus"))
			}
		}
	}
}

func (c *damageCtx) droneActive(d *engine.ItemState) float64 {
	for i := range c.st.Fit.Drones {
		if c.st.Fit.Drones[i].ID == d.ID {
			return c.st.Fit.Drones[i].CountActive
		}
	}
	return 0
}

// CalculateMultiplier e' eos.calc.calculateMultiplier per un solo gruppo di stacking ('default').
func CalculateMultiplier(mults []float64) float64 {
	val := 1.0
	var l1, l2 []float64
	for _, v := range mults {
		if v > 1 {
			l1 = append(l1, v)
		}
		if v < 1 {
			l2 = append(l2, v)
		}
	}
	for _, l := range [][]float64{l1, l2} {
		sort.SliceStable(l, func(i, j int) bool { return -math.Abs(l[i]-1) < -math.Abs(l[j]-1) })
		for i, bonus := range l {
			val *= 1 + float64((bonus-1)*math.Exp(-float64(i*i)/7.1289))
		}
	}
	return val
}

// tackledSpeed e' getTackledSpeed con un profilo come bersaglio.
func (c *damageCtx) tackledSpeed(current float64, distance *float64) float64 {
	maxUntackled := c.tgtMaxSpeed
	if maxUntackled == 0 {
		return maxUntackled
	}
	inLock := c.inLock(distance)
	inDrone := c.inDroneRange(distance)
	ratio := current / maxUntackled
	var applied []float64
	if inLock {
		for _, w := range c.webMods {
			b := w.boost * RangeFactor(w.optimal, w.falloff, distance, true)
			if b != 0 {
				applied = append(applied, 1+b/100)
			}
		}
	}
	maxTackled := maxUntackled * CalculateMultiplier(applied)
	currentTackled := maxTackled * ratio
	var mobile []projData
	if inLock && inDrone {
		mobile = append(mobile, c.webDrones...)
	}
	var rest []projData
	longEnough := false
	for _, mw := range mobile {
		if distance == nil || *distance <= mw.optimal-c.atkRadius()+c.mwRadius(mw) {
			applied = append(applied, 1+mw.boost/100)
			longEnough = true
		} else {
			rest = append(rest, mw)
		}
	}
	if longEnough {
		maxTackled = maxUntackled * CalculateMultiplier(applied)
		currentTackled = maxTackled * ratio
	}
	mobile = rest
	for len(mobile) > 0 {
		fastest := mobile[0].speed
		for _, mw := range mobile {
			if mw.speed > fastest {
				fastest = mw.speed
			}
		}
		var keep []projData
		for _, mw := range mobile {
			if mw.speed != fastest {
				keep = append(keep, mw)
				continue
			}
			var b float64
			if (c.droneMode == "auto" && mw.speed >= currentTackled) || c.droneMode == "followTarget" {
				b = mw.boost
			} else {
				var rd *float64
				if distance != nil {
					v := *distance + c.atkRadius() - c.mwRadius(mw)
					rd = &v
				}
				b = mw.boost * RangeFactor(mw.optimal, mw.falloff, rd, true)
			}
			applied = append(applied, 1+b/100)
		}
		mobile = keep
		maxTackled = maxUntackled * CalculateMultiplier(applied)
		currentTackled = maxTackled * ratio
	}
	return FloatUnerr(currentTackled)
}

// sigRadiusMult e' getSigRadiusMult con un profilo come bersaglio.
func (c *damageCtx) sigRadiusMult(tgtSpeed float64, distance *float64) float64 {
	inLock := c.inLock(distance)
	inDrone := c.inDroneRange(distance)
	initSig := c.tgtSig
	var applied []float64
	if inLock {
		for _, tp := range c.tpMods {
			b := tp.boost * RangeFactor(tp.optimal, tp.falloff, distance, true)
			if b != 0 {
				applied = append(applied, 1+b/100)
			}
		}
	}
	var mobile []projData
	if inLock && inDrone {
		mobile = append(mobile, c.tpDrones...)
	}
	for _, m := range mobile {
		var b float64
		if (c.droneMode == "auto" && m.speed >= tgtSpeed) || c.droneMode == "followTarget" {
			b = m.boost
		} else {
			var rd *float64
			if distance != nil {
				v := *distance + c.atkRadius() - c.mwRadius(m)
				rd = &v
			}
			b = m.boost * RangeFactor(m.optimal, m.falloff, rd, true)
		}
		applied = append(applied, 1+b/100)
	}
	modified := initSig * CalculateMultiplier(applied)
	if math.IsInf(modified, 1) && math.IsInf(initSig, 1) {
		return 1
	}
	return FloatUnerr(modified / initSig)
}

// ---------------------------------------------------------------------------
// Sorgenti del danno.

func (c *damageCtx) collectDealers(res *types.GraphResult) {
	ctx := c.st.Ctx
	for _, m := range ctx.Modules {
		if m.State != types.StateActive && m.State != types.StateOverload {
			continue
		}
		contrib := derived.WeaponContributionOf(m, ctx, c.ds)
		if contrib == nil || contrib.Alpha <= 0 {
			continue
		}
		kind := ""
		gname := groupName(c.ds, m)
		switch {
		case hasEffect(c.ds, m, "ChainLightning"):
		case m.Charge != nil && hasEffect(c.ds, m.Charge, "dotMissileLaunching"):
		case hasTurretHardpoint(m):
			kind = kindTurret
		case hasEffect(c.ds, m, "launcherFitted") || m.TypeID == 32461:
			kind = kindMissile
		case gname == "Smart Bomb" || gname == "Structure Area Denial Module":
			kind = kindSmartbomb
		}
		if kind == "" {
			res.Unsupported = append(res.Unsupported, m.ID)
			continue
		}
		d := &dealer{id: m.ID, kind: kind, item: m, typeID: m.TypeID, count: 1}
		if m.Charge != nil {
			cid := m.Charge.TypeID
			d.chargeTypeID = &cid
		}
		cs := ""
		if d.chargeTypeID != nil {
			cs = strconv.Itoa(*d.chargeTypeID)
		}
		d.group = fmt.Sprintf("%d|%s|%s", m.TypeID, cs, m.State)
		split := dmg{contrib.Damages.Em, contrib.Damages.Thermal, contrib.Damages.Kinetic, contrib.Damages.Explosive}
		d.volley = split
		if contrib.CycleSeconds > 0 {
			d.dps = split.div(contrib.CycleSeconds)
		}
		c.cycleOf(d, contrib)
		c.dealers = append(c.dealers, d)
	}
	for _, it := range ctx.Drones {
		active := c.droneActive(it)
		if active <= 0 {
			continue
		}
		contrib := derived.DroneContributionOf(it, active, ctx, c.ds)
		if contrib == nil || contrib.Alpha <= 0 {
			continue
		}
		split := dmg{contrib.Damages.Em, contrib.Damages.Thermal, contrib.Damages.Kinetic, contrib.Damages.Explosive}
		d := &dealer{id: it.ID, kind: kindDrone, group: "drone|" + it.ID, item: it, typeID: it.TypeID, count: active,
			volley: split, dps: split.div(contrib.CycleSeconds), activeMs: contrib.CycleSeconds * 1000,
			numShots: 0, baseVolley: split}
		c.dealers = append(c.dealers, d)
	}
	for _, f := range ctx.Fighters {
		res.Unsupported = append(res.Unsupported, f.ID)
	}
}

func hasTurretHardpoint(m *engine.ItemState) bool {
	for _, e := range m.Type.Effects {
		if e.ID == 42 { // turretFitted
			return true
		}
	}
	return false
}

// cycleOf: parametri di Module.getCycleParameters(reloadOverride=True) e spool (per la cache del tempo).
func (c *damageCtx) cycleOf(d *dealer, contrib *types.WeaponContribution) {
	m := d.item
	active := 0.0
	for _, a := range []string{"speed", "duration", "durationHighisGood", "durationSensorDampeningBurstProjector",
		"durationTargetIlluminationBurstProjector", "durationECMJammerBurstProjector", "durationWeaponDisruptionBurstProjector"} {
		active = jsmath.Max(active, c.names.attr(m, a, 0))
	}
	d.activeMs = active
	d.inactiveMs = c.names.attr(m, "moduleReactivationDelay", 0)
	reload := c.names.attr(m, "reloadTime", 0)
	if !c.names.has(m, "reloadTime") || reload == 0 {
		reload = derived.LegacyReloadMs(m)
	}
	d.reloadMs = reload
	d.numShots = c.numShots(m)
	d.baseVolley = d.volley
	if contrib.Disintegrator != nil {
		d.spoolMax = contrib.Disintegrator.MaxBonus
		d.spoolStep = contrib.Disintegrator.BonusPerCycle
		d.baseVolley = d.volley.div(1 + float64(c.st.Ctx.DisintegratorSpoolPercent*d.spoolMax))
	}
}

// numShots e' Module.numShots.
func (c *damageCtx) numShots(m *engine.ItemState) float64 {
	ch := m.Charge
	if ch == nil {
		return 0
	}
	vol, okV := c.names.base(ch, "volume")
	capy, okC := c.names.base(m, "capacity")
	numCharges := 0.0
	if okV && okC && vol != 0 {
		numCharges = math.Trunc(FloatUnerr(capy / vol))
	}
	if numCharges > 0 && c.names.has(m, "chargeRate") {
		return math.Floor(numCharges / c.names.attr(m, "chargeRate", 0))
	}
	if numCharges > 0 && c.names.has(ch, "crystalsGetDamaged") {
		if c.names.attr(ch, "crystalsGetDamaged", 0) == 1 {
			hp := c.names.attr(ch, "hp", 0)
			chance := c.names.attr(ch, "crystalVolatilityChance", 0)
			dmgV := c.names.attr(ch, "crystalVolatilityDamage", 0)
			return math.Floor((numCharges * hp) / (dmgV * chance))
		}
		return 0
	}
	return 0
}

// ---------------------------------------------------------------------------
// Cache del tempo (cache/time.py).

type segment struct {
	start, finish float64
	dps, volley   dmg
}

type timeCache struct {
	maxTime float64
	// Istanti ordinati e, per ciascuno, il valore per dealer (indice in c.dealers; presente = has).
	dpsTimes, dmgTimes []float64
	dps, volley, dmgs  [][]dmg
	has, hasDmg        [][]bool
}

func (c *damageCtx) prepareTime(maxTime float64) {
	n := len(c.dealers)
	segs := make([][]segment, n)
	dmgPts := make([]*omap.Map[float64, dmg], n)
	for i, d := range c.dealers {
		dmgPts[i] = omap.New[float64, dmg]()
		addDmg := func(t float64, v dmg) {
			if v.total() == 0 {
				return
			}
			dmgPts[i].Set(t, v)
		}
		addDpsVolley := func(start, finish float64, volleys []dmg) {
			if len(volleys) == 0 {
				return
			}
			sum := dmg{}
			for _, v := range volleys {
				sum = sum.add(v)
			}
			if sum.total() > 0 {
				best := volleys[0]
				for _, v := range volleys[1:] {
					if v.total() > best.total() {
						best = v
					}
				}
				segs[i] = append(segs[i], segment{start, finish, sum.div(finish - start), best})
			}
		}
		if d.activeMs == 0 {
			continue
		}
		current := 0.0
		nonstop := 0.0
		next := cycleIter(d)
		for {
			cycleMs, inactiveMs, ok := next()
			if !ok {
				break
			}
			volley := d.baseVolley
			if d.spoolMax != 0 && d.spoolStep != 0 {
				cycles := jsmath.Min(math.Floor(nonstop), math.Ceil(FloatUnerr(d.spoolMax/d.spoolStep)))
				volley = d.baseVolley.scale(1 + jsmath.Min(d.spoolMax, cycles*d.spoolStep))
			}
			addDmg(current, volley)
			addDpsVolley(current, current+cycleMs/1000, []dmg{volley})
			if inactiveMs > 0 {
				nonstop = 0
			} else {
				nonstop++
			}
			if current > maxTime {
				break
			}
			current += cycleMs/1000 + inactiveMs/1000
		}
	}
	tc := &timeCache{maxTime: maxTime}
	// Punti di cambio per dealer (_prepareDpsVolleyData).
	type pt struct {
		t           float64
		dps, volley dmg
	}
	points := make([][]pt, n)
	for i := range segs {
		var prevDps, prevVol dmg
		prevEnd := 0.0
		for k, s := range segs[i] {
			switch {
			case k == 0:
				points[i] = append(points[i], pt{s.start, s.dps, s.volley})
			case FloatUnerr(prevEnd) < FloatUnerr(s.start):
				points[i] = append(points[i], pt{prevEnd, dmg{}, dmg{}}, pt{s.start, s.dps, s.volley})
			case !s.dps.eq(prevDps) || !s.volley.eq(prevVol):
				points[i] = append(points[i], pt{s.start, s.dps, s.volley})
			}
			prevDps, prevVol, prevEnd = s.dps, s.volley, s.finish
		}
	}
	timesOf := func(get func(i int) []float64) []float64 {
		seen := map[float64]bool{} // solo lookup
		var ts []float64
		for i := 0; i < n; i++ {
			for _, t := range get(i) {
				if !seen[t] {
					seen[t] = true
					ts = append(ts, t)
				}
			}
		}
		sort.Float64s(ts)
		return ts
	}
	tc.dpsTimes = timesOf(func(i int) []float64 {
		out := make([]float64, len(points[i]))
		for k, p := range points[i] {
			out[k] = p.t
		}
		return out
	})
	curD, curV, curH := make([]dmg, n), make([]dmg, n), make([]bool, n)
	for _, t := range tc.dpsTimes {
		for i := 0; i < n; i++ {
			for _, p := range points[i] {
				if p.t == t {
					curD[i], curV[i], curH[i] = p.dps, p.volley, true
				}
			}
		}
		tc.dps = append(tc.dps, append([]dmg(nil), curD...))
		tc.volley = append(tc.volley, append([]dmg(nil), curV...))
		tc.has = append(tc.has, append([]bool(nil), curH...))
	}
	tc.dmgTimes = timesOf(func(i int) []float64 { return dmgPts[i].Keys() })
	acc, accH := make([]dmg, n), make([]bool, n)
	for _, t := range tc.dmgTimes {
		for i := 0; i < n; i++ {
			if v, ok := dmgPts[i].Get(t); ok {
				acc[i] = acc[i].add(v)
				accH[i] = true
			}
		}
		tc.dmgs = append(tc.dmgs, append([]dmg(nil), acc...))
		tc.hasDmg = append(tc.hasDmg, append([]bool(nil), accH...))
	}
	c.timeCache = tc
}

// cycleIter e' iterCycles di CycleInfo/CycleSequence di getCycleParameters(reloadOverride=True).
func cycleIter(d *dealer) func() (float64, float64, bool) {
	if d.kind == kindDrone {
		return func() (float64, float64, bool) { return d.activeMs, 0, true }
	}
	untilReload := d.numShots
	if untilReload == 0 {
		untilReload = math.Inf(1)
	}
	forced := d.inactiveMs
	if math.IsInf(untilReload, 1) || forced >= d.reloadMs {
		return func() (float64, float64, bool) { return d.activeMs, forced, true }
	}
	early := untilReload - 1
	if early == 0 {
		return func() (float64, float64, bool) { return d.activeMs, d.reloadMs, true }
	}
	k := 0.0
	return func() (float64, float64, bool) {
		k++
		if k <= early {
			return d.activeMs, forced, true
		}
		k = 0
		return d.activeMs, d.reloadMs, true
	}
}

// dataPoint e' TimeCache._getDataPoint: ultimo istante <= t (floatUnerr), nil = mappa vuota.
func dataPoint(times []float64, t float64) int {
	idx := -1
	for i, x := range times {
		if FloatUnerr(x) <= FloatUnerr(t) {
			idx = i
		}
	}
	return idx
}

// ---------------------------------------------------------------------------
// Getter.

type dmgMap struct {
	vals []dmg
	has  []bool
}

// damagePerKey e' _getDamagePerKey del mixin Y.
func (c *damageCtx) damagePerKey(y string, time *float64) (dmgMap, error) {
	n := len(c.dealers)
	if time == nil {
		if y == "damage" {
			return dmgMap{}, fmt.Errorf("graph damage: y=damage needs params.time")
		}
		m := dmgMap{vals: make([]dmg, n), has: make([]bool, n)}
		for i, d := range c.dealers {
			if y == "dps" {
				m.vals[i] = d.dps
			} else {
				m.vals[i] = d.volley
			}
			m.has[i] = true
		}
		return m, nil
	}
	return c.timePoint(y, *time), nil
}

func (c *damageCtx) timePoint(y string, t float64) dmgMap {
	tc := c.timeCache
	n := len(c.dealers)
	empty := dmgMap{vals: make([]dmg, n), has: make([]bool, n)}
	switch y {
	case "damage":
		if i := dataPoint(tc.dmgTimes, t); i >= 0 {
			return dmgMap{vals: tc.dmgs[i], has: tc.hasDmg[i]}
		}
	case "dps":
		if i := dataPoint(tc.dpsTimes, t); i >= 0 {
			return dmgMap{vals: tc.dps[i], has: tc.has[i]}
		}
	default:
		if i := dataPoint(tc.dpsTimes, t); i >= 0 {
			return dmgMap{vals: tc.volley[i], has: tc.has[i]}
		}
	}
	return empty
}

// applyDamage e' applyDamage(...).total per i dealer selezionati (sel nil = tutti).
func (c *damageCtx) applyDamage(m dmgMap, app []float64, sel []bool) float64 {
	total := dmg{}
	for i := range c.dealers {
		if !m.has[i] || (sel != nil && !sel[i]) {
			continue
		}
		total = total.add(m.vals[i].scale(app[i]))
	}
	r := c.resists
	if c.ignoreRes {
		r = [4]float64{}
	}
	return float64(total[0]*(1-r[0])) + float64(total[1]*(1-r[1])) + float64(total[2]*(1-r[2])) + float64(total[3]*(1-r[3]))
}

func computeDamage(res *types.GraphResult, st *engine.FitState, fit *types.Fit, ds *types.FittingDataset, req *types.GraphRequest, lo, hi float64) error {
	_ = fit
	switch req.X {
	case "distance", "time", "tgtSpeed", "tgtSigRad":
	default:
		return badAxis(req)
	}
	switch req.Y {
	case "dps", "volley", "damage":
	default:
		return badAxis(req)
	}
	ship := st.Ship
	c := &damageCtx{st: st, ds: ds, names: newNameIndex(ds), droneMode: "auto"}
	c.shipRadius, c.shipRadOK = radiusOf(ship)
	c.maxTarget = ship.GetFinal(engine.AttrMaxTargetRange, 0)
	c.droneRange = ship.GetFinal(engine.AttrDroneControlRange, 20000)
	s := req.Settings
	c.ignoreRes = s.IgnoreResists == nil || *s.IgnoreResists
	c.applyProj = s.ApplyProjected == nil || *s.ApplyProjected
	c.ignoreLock = s.IgnoreLockRange == nil || *s.IgnoreLockRange
	c.ignoreDCR = s.IgnoreDCR != nil && *s.IgnoreDCR
	if s.MobileDroneMode != "" {
		c.droneMode = s.MobileDroneMode
	}
	c.tgtSig = math.Inf(1)
	if t := req.Target; t != nil {
		if t.SignatureRadius != nil && *t.SignatureRadius != -1 {
			c.tgtSig = *t.SignatureRadius
		}
		c.tgtMaxSpeed = t.MaxVelocity
		c.tgtRadius = t.Radius
		c.resists = [4]float64{t.Resists.Em, t.Resists.Thermal, t.Resists.Kinetic, t.Resists.Explosive}
	}
	c.collectDealers(res)
	if c.applyProj {
		c.collectProjected()
	}
	p := req.Params
	timeParam := p.Time
	if timeParam != nil {
		v := clamp(*timeParam, 0, 2500)
		timeParam = &v
	}
	tgtSpeedParam := c.tgtMaxSpeed
	if p.TgtSpeed != nil {
		tgtSpeedParam = *p.TgtSpeed
	}
	distParam := p.Distance
	if req.X == "time" {
		lo, hi = clamp(lo, 0, 2500), clamp(hi, 0, 2500)
	}

	groups := omap.New[string, []bool]()
	firstID := omap.New[string, *dealer]()
	counts := omap.New[string, float64]()
	for i, d := range c.dealers {
		sel, ok := groups.Get(d.group)
		if !ok {
			sel = make([]bool, len(c.dealers))
			firstID.Set(d.group, d)
		}
		sel[i] = true
		groups.Set(d.group, sel)
		n, _ := counts.Get(d.group)
		counts.Set(d.group, n+d.count)
	}

	var totalXs, totalYs []float64
	var perGroup func(sel []bool) ([]float64, []float64)
	if req.X == "time" {
		c.prepareTime(jsmath.Max(lo, hi))
		app := c.timeApplication(req, tgtSpeedParam, distParam)
		run := func(sel []bool) ([]float64, []float64) { return c.timeRange(req.Y, lo, hi, app, sel) }
		totalXs, totalYs = run(nil)
		perGroup = run
	} else {
		if timeParam != nil {
			c.prepareTime(*timeParam)
		}
		dm, err := c.damagePerKey(req.Y, timeParam)
		if err != nil {
			return err
		}
		var point func(x float64, sel []bool) float64
		switch req.X {
		case "distance":
			point = func(x float64, sel []bool) float64 {
				d := x
				tgtSpeed, sig := tgtSpeedParam, c.tgtSig
				if c.applyProj {
					tgtSpeed = c.tackledSpeed(tgtSpeed, &d)
					sig = sig * c.sigRadiusMult(tgtSpeed, &d)
				}
				return c.applyDamage(dm, c.application(p.AtkSpeed, p.AtkAngle, &d, tgtSpeed, p.TgtAngle, sig), sel)
			}
		case "tgtSpeed":
			point = func(x float64, sel []bool) float64 {
				tgtSpeed, sig := x, c.tgtSig
				if c.applyProj {
					tgtSpeed = c.tackledSpeed(tgtSpeed, distParam)
					sig = sig * c.sigRadiusMult(tgtSpeed, distParam)
				}
				return c.applyDamage(dm, c.application(p.AtkSpeed, p.AtkAngle, distParam, tgtSpeed, p.TgtAngle, sig), sel)
			}
		case "tgtSigRad":
			tgtSpeed, sigMult := tgtSpeedParam, 1.0
			if c.applyProj {
				tgtSpeed = c.tackledSpeed(tgtSpeed, distParam)
				sigMult = c.sigRadiusMult(tgtSpeed, distParam)
			}
			point = func(x float64, sel []bool) float64 {
				return c.applyDamage(dm, c.application(p.AtkSpeed, p.AtkAngle, distParam, tgtSpeed, p.TgtAngle, x*sigMult), sel)
			}
		}
		totalXs, totalYs = smoothRange(lo, hi, 50, 2, func(x float64) float64 { return point(x, nil) })
		perGroup = func(sel []bool) ([]float64, []float64) {
			ys := make([]float64, len(totalXs))
			for i, x := range totalXs {
				ys[i] = point(x, sel)
			}
			return totalXs, ys
		}
	}
	res.Series = append(res.Series, types.GraphSeries{Key: "total", Kind: "TOTAL", SourceIDs: []string{}, Xs: totalXs, Ys: totalYs})
	for gi := 0; gi < groups.Len(); gi++ {
		key, sel := groups.At(gi)
		first, _ := firstID.Get(key)
		ids := []string{}
		for i, d := range c.dealers {
			if sel[i] {
				ids = append(ids, d.id)
			}
		}
		xs, ys := perGroup(sel)
		cnt, _ := counts.Get(key)
		res.Series = append(res.Series, types.GraphSeries{Key: first.id, Kind: first.kind, TypeID: first.typeID,
			ChargeTypeID: first.chargeTypeID, Count: cnt, SourceIDs: ids, Xs: xs, Ys: ys})
		if req.X == "distance" {
			switch first.kind {
			case kindTurret:
				opt, _ := c.moduleMaxRange(first.item)
				res.Markers = append(res.Markers, types.GraphMarker{Key: "optimal", Series: first.id, X: opt},
					types.GraphMarker{Key: "falloff", Series: first.id, X: opt + c.moduleFalloff(first.item)})
			case kindMissile, kindSmartbomb:
				if r, ok := c.moduleMaxRange(first.item); ok {
					res.Markers = append(res.Markers, types.GraphMarker{Key: "range", Series: first.id, X: r})
				}
			case kindDrone:
				if !c.ignoreDCR {
					res.Markers = append(res.Markers, types.GraphMarker{Key: "droneControl", Series: first.id, X: c.droneRange})
				}
			}
		}
	}
	if c.radiusGap {
		res.DataGaps = append(res.DataGaps, "radius")
	}
	return nil
}

// timeApplication e' XTimeMixin._prepareApplicationMap.
func (c *damageCtx) timeApplication(req *types.GraphRequest, tgtSpeed float64, distance *float64) []float64 {
	p := req.Params
	sig := c.tgtSig
	if c.applyProj {
		tgtSpeed = c.tackledSpeed(tgtSpeed, distance)
		sig = sig * c.sigRadiusMult(tgtSpeed, distance)
	}
	return c.application(p.AtkSpeed, p.AtkAngle, distance, tgtSpeed, p.TgtAngle, sig)
}

// timeRange e' XTimeMixin.getRange (scalini a ogni cambio, ultimo punto a maxTime).
func (c *damageCtx) timeRange(y string, minTime, maxTime float64, app []float64, sel []bool) ([]float64, []float64) {
	tc := c.timeCache
	var times []float64
	var get func(i int) dmgMap
	if y == "damage" {
		times = tc.dmgTimes
		get = func(i int) dmgMap { return dmgMap{vals: tc.dmgs[i], has: tc.hasDmg[i]} }
	} else {
		times = tc.dpsTimes
		get = func(i int) dmgMap {
			if y == "dps" {
				return dmgMap{vals: tc.dps[i], has: tc.has[i]}
			}
			return dmgMap{vals: tc.volley[i], has: tc.has[i]}
		}
	}
	xs, ys := []float64{}, []float64{}
	var curDmg, prevDmg float64
	hasCur, hasPrev := false, false
	curTime, hasTime := 0.0, false
	for i, t := range times {
		prevDmg, hasPrev = curDmg, hasCur
		curDmg, hasCur = c.applyDamage(get(i), app, sel), true
		curTime, hasTime = t, true
		if t < minTime {
			continue
		}
		if len(xs) == 0 {
			initial := 0.0
			if hasPrev {
				initial = prevDmg
			}
			xs, ys = append(xs, minTime), append(ys, initial)
			if t > minTime {
				xs, ys = append(xs, t), append(ys, initial)
			}
			if !hasPrev || curDmg != prevDmg {
				xs, ys = append(xs, t), append(ys, curDmg)
			}
			continue
		}
		if t >= maxTime {
			xs, ys = append(xs, maxTime), append(ys, prevDmg)
			break
		}
		if curDmg != prevDmg {
			if hasPrev {
				xs, ys = append(xs, t), append(ys, prevDmg)
			}
			xs, ys = append(xs, t), append(ys, curDmg)
		}
	}
	if !hasCur && !hasTime {
		xs, ys = append(xs, minTime), append(ys, 0)
	}
	if maxTime > curTime {
		xs, ys = append(xs, maxTime), append(ys, curDmg)
	}
	return xs, ys
}
