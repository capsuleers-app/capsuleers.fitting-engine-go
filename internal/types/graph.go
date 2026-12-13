package types

// Grafici del fit tool (src/graphs/types.ts): richiesta e serie campionate. Forma JSON e unita' in
// docs/claude/graphs.md. Tutte le grandezze sono in unita' base (s, m, m/s, GJ, HP, kg, gradi): il
// client converte (km, AU, %) e disegna.

// GraphResists: resistenze del bersaglio, frazioni 0..1.
type GraphResists struct {
	Em        float64 `json:"em"`
	Thermal   float64 `json:"thermal"`
	Kinetic   float64 `json:"kinetic"`
	Explosive float64 `json:"explosive"`
}

// GraphTarget: profilo del bersaglio del grafico del danno (TargetProfile di pyfa).
// SignatureRadius / Hp nil = infinito (come pyfa); MaxVelocity e Radius assenti = 0.
type GraphTarget struct {
	SignatureRadius *float64     `json:"signatureRadius"`
	MaxVelocity     float64      `json:"maxVelocity"`
	Radius          float64      `json:"radius"`
	Hp              *float64     `json:"hp"`
	Resists         GraphResists `json:"resists"`
}

// GraphSettings: GraphSettings di pyfa (assenti = default di pyfa).
type GraphSettings struct {
	IgnoreResists   *bool  `json:"ignoreResists,omitempty"`   // default true
	ApplyProjected  *bool  `json:"applyProjected,omitempty"`  // default true
	IgnoreLockRange *bool  `json:"ignoreLockRange,omitempty"` // default true
	IgnoreDCR       *bool  `json:"ignoreDCR,omitempty"`       // default false
	MobileDroneMode string `json:"mobileDroneMode,omitempty"` // auto (default) | followAttacker | followTarget
}

// GraphParams: parametri secondari del grafico (quelli che non sono l'asse X).
type GraphParams struct {
	CapAmountT0    *float64 `json:"capAmountT0,omitempty"`    // GJ, default = capacita' piena
	UseCapsim      *bool    `json:"useCapsim,omitempty"`      // default true
	ShieldAmountT0 *float64 `json:"shieldAmountT0,omitempty"` // HP, default 0
	TgtMass        *float64 `json:"tgtMass,omitempty"`        // kg, default 1,3e9
	TgtInertia     *float64 `json:"tgtInertia,omitempty"`     // default 0,015
	Time           *float64 `json:"time,omitempty"`           // s; nil = stat correnti del fit
	Distance       *float64 `json:"distance,omitempty"`       // m superficie-superficie; nil = colpisce sempre
	TgtSpeed       *float64 `json:"tgtSpeed,omitempty"`       // m/s, default = maxVelocity del bersaglio
	TgtSigRad      *float64 `json:"tgtSigRad,omitempty"`      // non usato dai getter: l'asse X lo sostituisce
	TgtAngle       float64  `json:"tgtAngle,omitempty"`       // gradi
	AtkSpeed       float64  `json:"atkSpeed,omitempty"`       // m/s
	AtkAngle       float64  `json:"atkAngle,omitempty"`       // gradi
}

// GraphRequest: un grafico = (graph, x, y) + intervallo dell'asse X + parametri.
type GraphRequest struct {
	Graph    string        `json:"graph"`
	X        string        `json:"x" jsname:"x"`
	Y        string        `json:"y" jsname:"y"`
	Range    [2]float64    `json:"range"`
	Params   GraphParams   `json:"params"`
	Target   *GraphTarget  `json:"target,omitempty"`
	Settings GraphSettings `json:"settings"`
}

// GraphSeries: una curva. La prima e' sempre "total" (quella confrontata con pyfa); nel grafico del
// danno seguono le curve per gruppo di armi (stesso raggruppamento di derived.offense.breakdown).
// Ys: NaN = punto senza valore (null nel JSON).
type GraphSeries struct {
	Key          string    `json:"key"`
	Kind         string    `json:"kind"`
	TypeID       int       `json:"typeID"`
	ChargeTypeID *int      `json:"chargeTypeID" encode:"null"`
	Count        float64   `json:"count"`
	SourceIDs    []string  `json:"sourceIDs"`
	Xs           []float64 `json:"xs"`
	Ys           []float64 `json:"ys"`
}

// GraphMarker: linea verticale sull'asse X (optimal, falloff, allineamento, cap a vuoto...).
// Series = chiave della curva a cui si riferisce ("" = grafico).
type GraphMarker struct {
	Key    string  `json:"key"`
	Series string  `json:"series"`
	X      float64 `json:"x" jsname:"x"`
}

// GraphResult: risultato di ComputeGraph.
type GraphResult struct {
	Graph   string        `json:"graph"`
	X       string        `json:"x" jsname:"x"`
	Y       string        `json:"y" jsname:"y"`
	Series  []GraphSeries `json:"series"`
	Markers []GraphMarker `json:"markers"`
	// Unsupported: sorgenti di danno attive che il grafico non porta (fighter, breacher, bombe, doomsday,
	// vorton): NON sono nelle curve. Vuoto per gli altri grafici.
	Unsupported []string `json:"unsupported"`
	// DataGaps: dati che il dataset non porta e che la curva ha letto come 0 ("radius": raggio di nave o
	// drone, campo dei type aggiunto al bundle dopo questo dataset). Curva approssimata, non a parita'.
	DataGaps []string `json:"dataGaps"`
}
