package derived

import (
	"math"
	"testing"
)

// computeSustainedDps contro la media della sequenza di pyfa Module.getCycleParameters con factorReload
// (a = attivazione, d = moduleReactivationDelay, r = reload, n = colpi per caricamento):
// (n-1) cicli (a, d) + 1 ciclo (a, r); se d >= r il reload sta nell'inattivita': ciclo (a, d) sempre.
func TestComputeSustainedDpsReactivation(t *testing.T) {
	const alpha = 1300.0
	cases := []struct {
		name                string
		a, d, r, n, average float64
	}{
		{"nessuna riattivazione (formula di prima)", 10, 0, 5, 3, (3*10 + 5) / 3.0},
		{"riattivazione < reload", 10, 2, 5, 3, (2*(10+2) + (10 + 5)) / 3.0},
		{"un colpo per caricamento: reload al posto della riattivazione", 10, 2, 5, 1, 10 + 5},
		{"riattivazione >= reload: reload durante l'inattivita' (bomb launcher)", 10, 80, 10, 2, 10 + 80},
		{"senza reload", 10, 80, 0, 2, 10 + 80},
	}
	for _, c := range cases {
		got := computeSustainedDps(alpha, c.a, c.d, c.r, c.n)
		want := alpha / c.average
		if math.Abs(got-want) > 1e-9*want {
			t.Errorf("%s: %v, atteso %v", c.name, got, want)
		}
	}
}
