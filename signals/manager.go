package signals

import (
	syssig "github.com/3leaps/sysprims/signal"
)

// Default Fulmen shutdown grace periods matching the Fulmen signal standard.
const (
	// FulmenDefaultIntGraceMs is the default Fulmen shutdown grace period for SIGINT (5 seconds).
	FulmenDefaultIntGraceMs uint64 = 5_000

	// FulmenDefaultTermGraceMs is the default Fulmen shutdown grace period for SIGTERM (30 seconds).
	FulmenDefaultTermGraceMs uint64 = 30_000
)

// Re-exported sysprims/signal manager and reducer types.
type (
	Manager           = syssig.Manager
	ManagerPolicy     = syssig.ManagerPolicy
	DoubleTap         = syssig.DoubleTap
	GraceMs           = syssig.GraceMs
	Diagnostic        = syssig.Diagnostic
	DiagnosticKind    = syssig.DiagnosticKind
	Readiness         = syssig.Readiness
	Registration      = syssig.Registration
	ForceExitReason   = syssig.ForceExitReason
	ManagerPhase      = syssig.ManagerPhase
	ManagerPhaseKind  = syssig.ManagerPhaseKind
	ManagerState      = syssig.ManagerState
	ManagerEvent      = syssig.ManagerEvent
	ManagerEventKind  = syssig.ManagerEventKind
	ManagerEffect     = syssig.ManagerEffect
	ManagerEffectKind = syssig.ManagerEffectKind
)

// Re-exported sysprims/signal policy bounds and enum constants.
const (
	MaxNowMs             = syssig.MaxNowMs
	MinDoubleTapWindowMs = syssig.MinDoubleTapWindowMs
	MaxDoubleTapWindowMs = syssig.MaxDoubleTapWindowMs
	MinManagerExitCode   = syssig.MinManagerExitCode
	MaxManagerExitCode   = syssig.MaxManagerExitCode
	MaxGraceMs           = syssig.MaxGraceMs

	DiagnosticHandlerPanicked     = syssig.DiagnosticHandlerPanicked
	DiagnosticHookPanicked        = syssig.DiagnosticHookPanicked
	DiagnosticForceExitRequested  = syssig.DiagnosticForceExitRequested
	DiagnosticExitAdapterPanicked = syssig.DiagnosticExitAdapterPanicked
	DiagnosticReduceFailed        = syssig.DiagnosticReduceFailed

	ForceExitDoubleTap    = syssig.ForceExitDoubleTap
	ForceExitGraceExpired = syssig.ForceExitGraceExpired
	ForceExitZeroGrace    = syssig.ForceExitZeroGrace

	PhaseRunning      = syssig.PhaseRunning
	PhaseShuttingDown = syssig.PhaseShuttingDown
	PhaseStopped      = syssig.PhaseStopped

	EventSignal           = syssig.EventSignal
	EventTick             = syssig.EventTick
	EventShutdownComplete = syssig.EventShutdownComplete
	EventStop             = syssig.EventStop

	EffectDeliver            = syssig.EffectDeliver
	EffectShutdownRequested  = syssig.EffectShutdownRequested
	EffectReloadRequested    = syssig.EffectReloadRequested
	EffectForceExitRequested = syssig.EffectForceExitRequested
	EffectListenerStopped    = syssig.EffectListenerStopped
)

// Re-exported sysprims/signal lifecycle, policy, and reducer sentinel errors.
var (
	ErrAlreadyActive               = syssig.ErrAlreadyActive
	ErrStopped                     = syssig.ErrStopped
	ErrAlreadyStarted              = syssig.ErrAlreadyStarted
	ErrNotSubscribed               = syssig.ErrNotSubscribed
	ErrUnsupportedSignal           = syssig.ErrUnsupportedSignal
	ErrEmptySubscriptions          = syssig.ErrEmptySubscriptions
	ErrUnknownSignal               = syssig.ErrUnknownSignal
	ErrUncatchableSignal           = syssig.ErrUncatchableSignal
	ErrDoubleTapWindowOutOfRange   = syssig.ErrDoubleTapWindowOutOfRange
	ErrDoubleTapExitCodeOutOfRange = syssig.ErrDoubleTapExitCodeOutOfRange
	ErrDoubleTapWithoutInt         = syssig.ErrDoubleTapWithoutInt
	ErrGraceOutOfRange             = syssig.ErrGraceOutOfRange
	ErrCatalogDoubleTapMissing     = syssig.ErrCatalogDoubleTapMissing
	ErrTimeOutOfRange              = syssig.ErrTimeOutOfRange
	ErrMissingExitCode             = syssig.ErrMissingExitCode
	ErrDeadlineOverflow            = syssig.ErrDeadlineOverflow
)

// Re-exported sysprims/signal constructors and pure reducer entry points.
var (
	NewManager            = syssig.NewManager
	NewManagerPolicy      = syssig.NewManagerPolicy
	DefaultManagerPolicy  = syssig.DefaultManagerPolicy
	DoubleTapFromCatalog  = syssig.DoubleTapFromCatalog
	ProcessExitAdapter    = syssig.ProcessExitAdapter
	Reduce                = syssig.Reduce
	NewManagerState       = syssig.NewManagerState
	SignalEvent           = syssig.SignalEvent
	TickEvent             = syssig.TickEvent
	ShutdownCompleteEvent = syssig.ShutdownCompleteEvent
	StopEvent             = syssig.StopEvent
)

// FulmenDefaultPolicy builds the standard Fulmen signal policy.
//
// Subscribes to "int" and "term" (plus "hup" on Unix), enables catalog
// double-tap defaults (DoubleTapFromCatalog), and configures shutdown grace
// periods of 5s for "int" and 30s for "term".
//
// A ManagerPolicy alone does not force-exit the process: sysprims only exits
// when an exit adapter is installed on Manager. Use FulmenDefaultManager for a
// ready-to-run manager with ProcessExitAdapter installed, or construct
// NewManager(policy) and attach a custom exit adapter (or none) for testing
// and embedding.
func FulmenDefaultPolicy() (*ManagerPolicy, error) {
	dt, err := DoubleTapFromCatalog()
	if err != nil {
		return nil, err
	}
	intGrace := FulmenDefaultIntGraceMs
	termGrace := FulmenDefaultTermGraceMs
	return NewManagerPolicy(
		fulmenDefaultSubscriptions(),
		&dt,
		GraceMs{
			Int:  &intGrace,
			Term: &termGrace,
		},
	)
}

// FulmenDefaultManager constructs a Manager configured with
// FulmenDefaultPolicy and ProcessExitAdapter installed.
//
// Unlike gofulmen v0.3.x (which had no shutdown grace deadline and opt-in
// double-tap), this helper actively enforces the Fulmen signal standard:
// SIGTERM enters shutdown with a 30s grace period before force-exiting with
// code 143; SIGINT uses a 5s grace period before force-exiting with code 130;
// catalog double-tap (2s window, exit 130) is enabled; and SIGHUP is subscribed
// on Unix for reload handlers via Handle("hup", ...). Shutdown hooks exceeding
// the grace window will be cut off by os.Exit.
//
// For behavior closer to v0.3.x (no forced exit on grace expiry), use
// NewManager(DefaultManagerPolicy()) with no exit adapter (or a custom policy
// adding "hup" on Unix). Tests and embedders that need to intercept force-exit
// should construct NewManager(policy) with FulmenDefaultPolicy or an explicit
// ManagerPolicy and custom exit adapter.
func FulmenDefaultManager() (*Manager, error) {
	policy, err := FulmenDefaultPolicy()
	if err != nil {
		return nil, err
	}
	mgr := NewManager(policy)
	mgr.SetExitAdapter(ProcessExitAdapter)
	return mgr, nil
}
