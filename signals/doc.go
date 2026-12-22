// Package signals provides runtime signal management delegated to
// github.com/3leaps/sysprims/signal, Fulmen ecosystem default-policy helpers,
// and the Fulmen POST /admin/signal HTTP adapter.
//
// Runtime signal management (Manager, ManagerPolicy, DoubleTap, GraceMs,
// Diagnostic, Readiness, Registration, ProcessExitAdapter, Reduce, and
// lifecycle/policy errors) is re-exported directly from
// github.com/3leaps/sysprims/signal. There is no bespoke os/signal runtime in
// gofulmen.
//
// Policy choices when migrating from gofulmen v0.3.x:
//
//   - gofulmen v0.3.x had no grace deadline and double-tap was opt-in via
//     EnableDoubleTap. The closest match in v0.4.0 is
//     NewManager(DefaultManagerPolicy()) with no exit adapter (or a custom
//     policy adding "hup" on Unix if config reload is used).
//   - FulmenDefaultManager() adopts the Fulmen ecosystem standard: it adds
//     catalog double-tap (2s, exit 130), 5s INT / 30s TERM shutdown grace
//     deadlines, "hup" subscription on Unix, and ProcessExitAdapter. Shutdown
//     hooks taking longer than 5s (INT) or 30s (TERM) will be cut off by
//     os.Exit.
//   - Config reload is registered with mgr.Handle("hup", func(string) { ... })
//     on Unix platforms and keeps the manager running after reload.
package signals
