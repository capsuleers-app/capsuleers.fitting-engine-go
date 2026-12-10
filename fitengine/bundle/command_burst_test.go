package bundle

import (
	"math"
	"strconv"
	"testing"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine"
)

// Command Burst montati sulla propria nave: il buff si applica anche al fit che lo attiva (pyfa
// Fit.addCommandBonus + __runCommandBoosts), solo se il modulo e' ACTIVE/OVERLOAD, una sola voce per
// warfareBuffID (vince il |valore| maggiore) e prima di AB/MWD (runTime 'late' in pyfa). Valori attesi:
// pyfa b79cd90 (PYFA_REF), All-V, attributi finali della nave. Gemello dei casi Command Burst di
// test/smoke-node.mjs di eve-fit-engine.

type burstMod struct {
	typeID int
	state  fitengine.ModuleState
	charge int
}

const (
	khizriel        = 78369
	mwd50           = 12076 // 50MN Microwarpdrive II
	ab10            = 12058 // 10MN Afterburner II
	presSkirmish    = 92458 // Presidential Skirmish Command Burst
	skirmishI       = 42530
	rapidDeployment = 42840
	evasiveManeuver = 42838

	attrMaxVelocity       = 37
	attrAgility           = 70
	attrSignatureRadius   = 552
	attrScanResolution    = 564
	attrMaxTargetRange    = 76
	attrArmorHP           = 265
	attrShieldCapacity    = 263
	attrShieldEmResonance = 271
)

func burstShip(t *testing.T, ship int, mods []burstMod) *fitengine.ComputedFit {
	t.Helper()
	ds, err := LoadBundledDataset()
	if err != nil {
		t.Fatal(err)
	}
	fit := &fitengine.Fit{ShipTypeID: ship}
	for i, m := range mods {
		fm := fitengine.FitModule{ID: "m" + strconv.Itoa(i), TypeID: m.typeID, State: m.state, Position: float64(i)}
		if m.charge != 0 {
			c := m.charge
			fm.ChargeTypeID = &c
		}
		fit.Modules = append(fit.Modules, fm)
	}
	c, err := fitengine.ComputeFit(fit, ds, &fitengine.ComputeFitOptions{SkillProfile: BuildAllVSkillProfile(ds)})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func shipAttr(t *testing.T, c *fitengine.ComputedFit, id int) float64 {
	t.Helper()
	a, ok := c.Ship.Get(id)
	if !ok {
		t.Fatalf("attributo %d assente", id)
	}
	return a.Final
}

func TestCommandBurstSelfBoost(t *testing.T) {
	act, onl, ovl := fitengine.ModuleState("ACTIVE"), fitengine.ModuleState("ONLINE"), fitengine.ModuleState("OVERLOAD")
	cases := []struct {
		name string
		ship int
		mods []burstMod
		want map[int]float64
	}{
		{"MWD senza burst", khizriel, []burstMod{{mwd50, act, 0}},
			map[int]float64{attrMaxVelocity: 1697.1095641646486}},
		{"Rapid Deployment attivo + MWD", khizriel, []burstMod{{mwd50, act, 0}, {presSkirmish, act, rapidDeployment}},
			map[int]float64{attrMaxVelocity: 2022.7092161016947}},
		{"Rapid Deployment online: nessun effetto", khizriel, []burstMod{{mwd50, act, 0}, {presSkirmish, onl, rapidDeployment}},
			map[int]float64{attrMaxVelocity: 1697.1095641646486}},
		{"Rapid Deployment surriscaldato", khizriel, []burstMod{{mwd50, act, 0}, {presSkirmish, ovl, rapidDeployment}},
			map[int]float64{attrMaxVelocity: 2022.7092161016947}},
		{"Rapid Deployment + AB", khizriel, []burstMod{{ab10, act, 0}, {presSkirmish, act, rapidDeployment}},
			map[int]float64{attrMaxVelocity: 719.2465572033899}},
		{"due Rapid Deployment: vale il piu' forte", khizriel, []burstMod{{mwd50, act, 0}, {presSkirmish, act, rapidDeployment}, {43556, act, rapidDeployment}},
			map[int]float64{attrMaxVelocity: 2022.7092161016947}},
		{"due Evasive Maneuvers: vale il piu' forte", khizriel, []burstMod{{mwd50, act, 0}, {presSkirmish, act, evasiveManeuver}, {skirmishI, act, evasiveManeuver}},
			map[int]float64{attrAgility: 0.353446875, attrSignatureRadius: 1148.203125, attrMaxVelocity: 1697.1095641646486}},
		{"due Evasive Maneuvers, il piu' debole per primo", khizriel, []burstMod{{mwd50, act, 0}, {skirmishI, act, evasiveManeuver}, {presSkirmish, act, evasiveManeuver}},
			map[int]float64{attrAgility: 0.353446875, attrSignatureRadius: 1148.203125}},
		{"Bifrost: Rapid Deployment + Evasive", 37480, []burstMod{{440, act, 0}, {43556, act, rapidDeployment}, {43556, act, evasiveManeuver}},
			map[int]float64{attrMaxVelocity: 3396.3656114913547}},
		{"Eos: due Sensor Optimization + Armor Reinforcement", 22442, []burstMod{{1952, act, 0}, {92455, act, 42835}, {43554, act, 42835}, {43552, act, 42834}},
			map[int]float64{attrScanResolution: 447.19895873642616, attrMaxTargetRange: 158084.47427776494, attrArmorHP: 7474.687499999999}},
		{"Claymore: tre Shield Command Burst", 22468, []burstMod{{2048, onl, 0}, {10858, act, 0}, {3841, onl, 0}, {2281, act, 0}, {43555, act, 42695}, {43555, act, 42694}, {43555, act, 42696}},
			map[int]float64{attrShieldCapacity: 10699.062499999998, attrShieldEmResonance: 0.10041532239122192}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := burstShip(t, tc.ship, tc.mods)
			for _, id := range []int{attrMaxVelocity, attrAgility, attrSignatureRadius, attrScanResolution, attrMaxTargetRange, attrArmorHP, attrShieldCapacity, attrShieldEmResonance} {
				want, ok := tc.want[id]
				if !ok {
					continue
				}
				got := shipAttr(t, c, id)
				if math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
					t.Errorf("attributo %d = %v, pyfa %v", id, got, want)
				}
			}
		})
	}
}
