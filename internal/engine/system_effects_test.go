package engine

import (
	"testing"

	"github.com/capsuleers-app/capsuleers.fitting-engine-go/internal/gen"
)

// systemEffectRegistryBlindSpots: handler di beacon con attributo da un ciclo `for attr in (...)` o da una
// f-string, che il generatore dello stacking registra come jolly `*#gruppo` (vale per ogni attributo e
// precede le chiavi esplicite): 8114 systemPlasmaStorm (`*#postMul`), 11445 systemSensorStrengthBonus
// (`*#default`). Lì il registro non è affidabile: le righe seguono solo effects.py.
var systemEffectRegistryBlindSpots = map[int]bool{8114: true, 11445: true}

// TestSystemEffectRowsMatchStackingRegistry: il penaltyGroup di ogni riga di systemEffectRows (porto a mano
// degli handler di pyfa) coincide con il registro generato da effects.py (tools/stacking), dove il registro
// conosce la coppia (effetto, attributo, ricevente). Protegge il porto dalle sviste e dal cambio di pin.
func TestSystemEffectRowsMatchStackingRegistry(t *testing.T) {
	recv := map[sysEffRecv]gen.PenaltyReceiver{
		sysRecvShip: gen.ReceiverShip, sysRecvModules: gen.ReceiverModule, sysRecvCharges: gen.ReceiverCharge,
		sysRecvDrones: gen.ReceiverDrone, sysRecvFighters: gen.ReceiverFighter,
	}
	for i := range systemEffectRows {
		row := &systemEffectRows[i]
		if systemEffectRegistryBlindSpots[row.effectID] {
			continue
		}
		attr := row.targetAttr
		group, ok := gen.StackPenaltyGroup(row.effectID, &attr, recv[row.receiver], "module")
		switch {
		case ok && group != row.penaltyGroup:
			t.Errorf("effect %d attr %d: row penaltyGroup %q, registry %q", row.effectID, attr, row.penaltyGroup, group)
		case !ok && row.penaltyGroup != "":
			t.Errorf("effect %d attr %d: row penaltyGroup %q, registry says not penalised", row.effectID, attr, row.penaltyGroup)
		}
	}
}
