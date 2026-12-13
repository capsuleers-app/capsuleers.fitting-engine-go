// Porting letterale di src/derived/bombing.ts: bombe necessarie per distruggere il fit, come la vista
// "Bombing" di pyfa (gui/builtinStatsViews/bombingViewFull.py, refreshPanel; codice GUI, nell'oracolo la
// formula e' copiata). EHP puro per tipo di danno = somma degli strati HP / risonanza; bombe 27920 (EM),
// 27916 (termico), 27912 (cinetico), 27918 (esplosivo) con gli attributi BASE; x (1 + 0,05 x Covert Ops)
// x smartbombDamageMultiplier dei beacon Red Giant x min(sig bomba, sig nave) / sig bomba.
package derived

import (
	"math"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/engine"
	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/types"
)

// redGiantBeacon: "Class 1..6 Red Giant Effects", i soli effetti di sistema che pyfa conta.
func redGiantBeacon(typeID int) bool {
	switch typeID {
	case 30848, 30870, 30871, 30872, 30873, 30874:
		return true
	}
	return false
}

const attrSmartbombDamageMultiplier = 1488

// typeBaseAttr: valore base dell'attributo sul type (item.attributes di pyfa); 0 se assente.
func typeBaseAttr(t *types.SdeType, id int) float64 {
	for _, a := range t.Attributes {
		if a.ID == id {
			return a.V
		}
	}
	return 0
}

// ComputeBombing: per ogni tipo di danno, bombe necessarie ai livelli di Covert Ops 0..5.
func ComputeBombing(ship *engine.ItemState, ds *types.FittingDataset, systemEffectTypeID *int) types.BombingStats {
	env := 1.0
	if systemEffectTypeID != nil && redGiantBeacon(*systemEffectTypeID) {
		if t, ok := ds.GetType(*systemEffectTypeID); ok {
			env = env * typeBaseAttr(t, attrSmartbombDamageMultiplier)
		}
	}
	at := func(id int) float64 { return attrOr(ship, ds, id) }
	sig := at(552)
	hull, armor, shield := at(9), at(265), at(263)
	ehp := func(hullRes, armorRes, shieldRes int) float64 {
		return hull/at(hullRes) + armor/at(armorRes) + shield/at(shieldRes)
	}
	rows := [4]struct {
		ehp  float64
		bomb int
	}{
		{ehp(113, 267, 271), 27920}, // EM
		{ehp(110, 270, 274), 27916}, // termico
		{ehp(109, 269, 273), 27912}, // cinetico
		{ehp(111, 268, 272), 27918}, // esplosivo
	}
	var cols [4][]float64
	for i, r := range rows {
		cols[i] = make([]float64, 6)
		t, ok := ds.GetType(r.bomb)
		if !ok {
			continue
		}
		base := typeBaseAttr(t, 114) + typeBaseAttr(t, 118) + typeBaseAttr(t, 117) + typeBaseAttr(t, 116)
		bombSig := typeBaseAttr(t, 552)
		for level := 0; level < 6; level++ {
			covert := 1 + float64(0.05*float64(level))
			applied := base * covert * env * (math.Min(bombSig, sig) / bombSig)
			cols[i][level] = r.ehp / applied
		}
	}
	return types.BombingStats{Em: cols[0], Thermal: cols[1], Kinetic: cols[2], Explosive: cols[3]}
}
