package bundle

import (
	"math"
	"testing"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/fitengine/eft"
)

// Moduli surriscaldati (OVERLOAD): il bonus arriva SOLO dagli effetti dogma di categoria 5
// (overloadSelfSpeedBonus 3175, overloadRofBonus 3001, overloadSelfDamageBonus 3025, ...) con lo stacking
// del registro pyfa. Prima un gestore legacy lo riapplicava una seconda volta senza stacking: MWD
// surriscaldato a +50% +50% (Khizriel "Hyper" 6668 m/s invece di 4574). Valori attesi: oracolo pyfa
// b79cd90 (PYFA_REF), All-V, booster senza side effect. Gemello dei casi Overload di
// test/smoke-node.mjs di eve-fit-engine.

const khizrielHyperEft = `[Khizriel, Hyper]

Domination Gyrostabilizer
Domination Gyrostabilizer
Domination Tracking Enhancer
Domination Tracking Enhancer
Damage Control II
Nanofiber Internal Structure II

50MN Microwarpdrive II
Multispectrum Shield Hardener II
X-Large Ancillary Shield Booster, Navy Cap Booster 400
Small Capacitor Booster II, Navy Cap Booster 400
Dark Blood Warp Disruptor

220mm Vulcan AutoCannon II, Barrage M
220mm Vulcan AutoCannon II, Barrage M
220mm Vulcan AutoCannon II, Barrage M
Skirmish Command Burst II, Rapid Deployment Charge
220mm Vulcan AutoCannon II, Barrage M
220mm Vulcan AutoCannon II, Barrage M
220mm Vulcan AutoCannon II, Barrage M

Medium Processor Overclocking Unit I
Medium EM Shield Reinforcer I
Medium Polycarbon Engine Housing II


Acolyte II x5
Hornet II x5
Valkyrie II x5


Mid-grade Snake Alpha
Mid-grade Snake Beta
Mid-grade Snake Gamma
Mid-grade Snake Delta
Mid-grade Snake Epsilon
Mid-grade Snake Omega
Zor's Custom Navigation Hyper-Link

Starsi Blast! Classic
Agency 'Overclocker' SB9 Dose IV
`

const (
	vulcan220   = 2897  // 220mm Vulcan AutoCannon II
	barrageM    = 12773 // Barrage M
	msHardener2 = 2281  // Multispectrum Shield Hardener II
)

func nearPyfa(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, pyfa %v", label, got, want)
	}
}

func TestOverloadSingleModules(t *testing.T) {
	act, ovl := fitengine.ModuleState("ACTIVE"), fitengine.ModuleState("OVERLOAD")
	t.Run("MWD surriscaldato", func(t *testing.T) {
		c := burstShip(t, khizriel, []burstMod{{mwd50, ovl, 0}})
		nearPyfa(t, "maxVelocity", shipAttr(t, c, attrMaxVelocity), 2420.6643462469733)
	})
	t.Run("torrette surriscaldate", func(t *testing.T) {
		on := burstShip(t, khizriel, []burstMod{{vulcan220, act, barrageM}, {vulcan220, act, barrageM}})
		nearPyfa(t, "weaponDps attivo", on.Derived.Offense.WeaponDps, 97.41208451523745)
		oh := burstShip(t, khizriel, []burstMod{{vulcan220, ovl, barrageM}, {vulcan220, ovl, barrageM}})
		nearPyfa(t, "weaponDps surriscaldato", oh.Derived.Offense.WeaponDps, 112.02389719252307)
	})
	t.Run("hardener surriscaldato", func(t *testing.T) {
		on := burstShip(t, khizriel, []burstMod{{msHardener2, act, 0}})
		nearPyfa(t, "shield EM resist attivo", (1-shipAttr(t, on, attrShieldEmResonance))*100, 32.49999999999999)
		oh := burstShip(t, khizriel, []burstMod{{msHardener2, ovl, 0}})
		nearPyfa(t, "shield EM resist surriscaldato", (1-shipAttr(t, oh, attrShieldEmResonance))*100, 39.0)
	})
}

func TestOverloadKhizrielHyper(t *testing.T) {
	ds, err := LoadBundledDataset()
	if err != nil {
		t.Fatal(err)
	}
	active := map[string]bool{"Skirmish Command Burst II": true, "Multispectrum Shield Hardener II": true,
		"Damage Control II": true, "220mm Vulcan AutoCannon II": true}
	for _, tc := range []struct {
		mwd  fitengine.ModuleState
		want float64
	}{{"ACTIVE", 3246.1039838852425}, {"OVERLOAD", 4573.782877007512}} {
		parsed, err := eft.ParseEft(khizrielHyperEft, ds)
		if err != nil {
			t.Fatal(err)
		}
		fit := parsed.Fit
		if len(fit.Implants) != 7 || len(fit.Boosters) != 2 {
			t.Fatalf("impianti %d, booster %d", len(fit.Implants), len(fit.Boosters))
		}
		for i := range fit.Modules {
			m := &fit.Modules[i]
			ty, _ := ds.GetType(m.TypeID)
			switch {
			case m.TypeID == mwd50:
				m.State = tc.mwd
			case active[ty.Name]:
				m.State = "ACTIVE"
			default:
				m.State = "ONLINE"
			}
		}
		c, err := fitengine.ComputeFit(fit, ds, &fitengine.ComputeFitOptions{SkillProfile: BuildAllVSkillProfile(ds)})
		if err != nil {
			t.Fatal(err)
		}
		nearPyfa(t, "maxVelocity MWD "+string(tc.mwd), c.Derived.Navigation.MaxVelocity, tc.want)
	}
}
