package types

// Tipi del risultato di computeFit (sezione "Calc engine types" di types.ts). I campi opzionali sono
// puntatori; le collezioni a chiave (Map in TS) restano in internal/engine come omap.

type Resistances struct{ Em, Thermal, Kinetic, Explosive float64 }

// LayerEhp (derived/ehp.ts).
type LayerEhp struct {
	Hp                float64
	EhpUniform        float64
	EhpAgainstProfile float64
	Resistances       Resistances
}

type Defense struct {
	Shield, Armor, Hull    LayerEhp
	EhpTotalAgainstProfile float64
}

type SlotUse struct{ Used, Max float64 }

type Hardpoints struct{ Turret, Launcher SlotUse }

type Fitting struct {
	CpuUsed, CpuMax                       float64
	PowerUsed, PowerMax                   float64
	CalibrationUsed, CalibrationMax       float64
	DroneBandwidthUsed, DroneBandwidthMax float64
	DroneBayUsed, DroneBayMax             float64
	Slots                                 SlotTable
	Hardpoints                            Hardpoints
}

// SlotTable e' Record<SlotType, {used,max}> nell'ordine HI, MED, LO, RIG, SUBSYSTEM, SERVICE.
type SlotTable struct{ HI, MED, LO, RIG, SUBSYSTEM, SERVICE SlotUse }

type WeaponKind string

type DamageSplit struct{ Em, Thermal, Kinetic, Explosive, Total float64 }

type WeaponRange struct {
	Optimal, Falloff, Tracking, BurstRange               float64
	ExplosionRadius, ExplosionVelocity, Drf, FlightRange float64
}

type DisintegratorInfo struct{ MaxBonus, BonusPerCycle, BaseDps float64 }

// WeaponContribution (types.ts).
type WeaponContribution struct {
	SourceID         string
	TypeID           int
	Name             *string
	Kind             WeaponKind
	Alpha            float64
	Dps              float64
	SustainedDps     *float64
	ReloadSeconds    *float64
	ChargesPerLoad   *float64
	ChainDpsMax      *float64
	ChainTargetCount *float64
	CycleSeconds     float64
	Damages          DamageSplit
	Range            WeaponRange
	ChargeTypeID     *int
	Count            float64
	Disintegrator    *DisintegratorInfo
}

type Offense struct {
	WeaponDps, WeaponSustainedDps, DroneDps, FighterDps              float64
	TotalDps, TotalSustainedDps, AlphaStrike                         float64
	WeaponOptimal, WeaponFalloff                                     float64
	WeaponTracking, ExplosionVelocity, ExplosionRadius, MissileRange *float64
	Breakdown                                                        []WeaponContribution
}

type CapacitorStats struct {
	Capacity, RechargeMs, PeakRechargeRate, UsagePerSecond float64
	Stable                                                 bool
	StablePercent                                          float64
	SecondsToEmpty                                         *float64
}

type TankRates struct {
	ShieldRepairAmount, ShieldRepairDuration, ShieldRepairPerSecond, ShieldRepairPerSecondSustained float64
	ArmorRepairAmount, ArmorRepairDuration, ArmorRepairPerSecond, ArmorRepairPerSecondSustained     float64
	HullRepairAmount, HullRepairDuration, HullRepairPerSecond, HullRepairPerSecondSustained         float64
	PassiveShieldRegenPeak                                                                          float64
}

type Navigation struct{ MaxVelocity, Mass, Agility, AlignTimeSeconds, WarpSpeed float64 }

type Targeting struct {
	MaxTargetingRange, MaxLockedTargets, SignatureRadius, ScanResolution, SensorStrength float64
	SensorType                                                                           string
}

type DroneStats struct {
	BayUsed, BayMax, BandwidthUsed, BandwidthMax, Active, ControlRange float64
}

type StructureServiceModule struct {
	ModuleIndex       int
	TypeID            int
	Name              string
	State             ModuleState
	FuelBlocksPerHour float64
}

type StructureMeta struct {
	ServiceSlotsMax, ServiceSlotsUsed, FuelBlocksPerHour float64
	Services                                             []StructureServiceModule
}

// ProjectedEffectReport (types.ts).
type ProjectedEffectReport struct {
	TypeID    int
	Kind      string
	JamChance *float64
	PerSecond *float64
	Summary   string
	// SourceFitIndex: indice in projectedFits della sorgente (nil = un Projected singolo). Un rapporto per
	// item (droni: per drone attivo) e per copia (Amount copie = Amount rapporti uguali).
	SourceFitIndex *int `encode:"null"`
}

// CommandBonus: un buff di comando applicato al fit (Fit.commandBonuses di pyfa dopo addCommandBonus: una
// voce per warfareBuffID, vince il |valore| maggiore, a parita' il primo inserito). SourceKind: "FIT" (un
// modulo di commandFits[SourceIndex], SourceID = id del modulo nel fit del booster), "LINK"
// (commandLinks[SourceIndex], SourceID = linkType), "LOCAL" (un burst del fit, SourceIndex nil,
// SourceID = id del modulo). Ordine = ordine di inserimento di pyfa (fit comando, link, burst locali).
type CommandBonus struct {
	WarfareBuffID int
	Value         float64
	SourceKind    string
	SourceIndex   *int `encode:"null"`
	SourceID      string
}

// IncomingRemoteReps: riparazioni remote ricevute al secondo dalle sorgenti proiettate (Projected singoli e
// projectedFits), dopo i rendimenti decrescenti di pyfa (Fit._getApplied*Rr: tempo di ciclo troncato al
// secondo intero nel peso, RR_ADDITION 7000, RR_MULTIPLIER 20). Armatura Mutadaptive allo spool di default
// di pyfa (1), a 0 e a 1. Non sommate a derived.tank (pyfa le somma in fit.tank).
type IncomingRemoteReps struct {
	Shield, Armor, Hull           float64
	ArmorPreSpool, ArmorFullSpool float64
}

// RemoteRepRates: riparazione remota in uscita al secondo (HP/s; capacitore in GJ/s), RRTypes di pyfa.
type RemoteRepRates struct{ Shield, Armor, Hull, Capacitor float64 }

// OutgoingRemoteReps: Fit.getRemoteReps di pyfa (moduli + droni) allo spool corrente, piu' l'armatura a
// spool 0 e 1 (Mutadaptive), come il tooltip della vista "Remote Reps".
type OutgoingRemoteReps struct {
	Shield, Armor, Hull, Capacitor float64
	ArmorPreSpool, ArmorFullSpool  float64
}

// MiningStats: resa (yield) e consumo dell'asteroide (drain, yield + scarto) in m³/s, Fit.calculatemining
// di pyfa: moduli (miner), droni e totale. Minerale, gas e ghiaccio insieme, come pyfa.
type MiningStats struct {
	MinerYield, MinerDrain float64
	DroneYield, DroneDrain float64
	TotalYield, TotalDrain float64
}

// BombingStats: bombe necessarie per distruggere il fit (EHP puro del tipo di danno / danno applicato
// della bomba), indice = livello di Covert Ops 0..5 (vista "Bombing" di pyfa, senza il ceil a 0,1).
type BombingStats struct {
	Em, Thermal, Kinetic, Explosive []float64
}

// HeatStats: il primo modulo surriscaldato a bruciare (minimo di heatBurnoutSeconds; a parita' il primo
// in ordine di fit). nil se nessun modulo surriscaldato ha una stima.
type HeatStats struct {
	FirstBurnoutModuleID *string  `encode:"null"`
	FirstBurnoutSeconds  *float64 `encode:"null"`
}

// ReactiveHardenerState: resistenze (frazioni 0..1) con cui un hardener reattivo resta: la media del ciclo
// di adattamento, la distribuzione a mano (Manual) o, se non adatta (spento, nessun profilo), le sue.
type ReactiveHardenerState struct {
	Em, Thermal, Kinetic, Explosive float64
	Manual                          bool
}
