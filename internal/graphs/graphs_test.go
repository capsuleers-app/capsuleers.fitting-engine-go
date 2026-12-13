package graphs

import "testing"

// floatUnerrVectors: Python's floatUnerr (eos.utils.float) on the same inputs; identical vectors in
// eve-fit-engine (test/parity/run-pyfa-parity.ts). Denormals included: pyfa keeps them, a decimal
// formatting path would zero them (a damage curve below 1e-308 then loses points).
var floatUnerrVectors = [][2]float64{
	{3.7e-315, 3.7e-315}, {1.387642056e-315, 1.387642e-315}, {6.407125e-311, 6.407125e-311}, {4.11e-321, 4.11e-321},
	{260.3300112393059, 260.33}, {0.30000000000000004, 0.3}, {1.3386823456e-05, 1.338682e-05}, {1e-05, 1e-05},
	{123456789.123, 123456800.0}, {-0.5359109999999996, -0.535911}, {1.5e-323, 1.5e-323}, {1.0, 1.0}, {0, 0},
}

func TestFloatUnerr(t *testing.T) {
	for _, v := range floatUnerrVectors {
		if got := FloatUnerr(v[0]); got != v[1] {
			t.Errorf("FloatUnerr(%v) = %v, pyfa %v", v[0], got, v[1])
		}
	}
}
