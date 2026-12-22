# signals — Runtime Signal Management & Admin Endpoint

Package `signals` delegates runtime signal handling and policy reduction to
`github.com/3leaps/sysprims/signal`, adds Fulmen ecosystem default-policy
helpers, and provides the Fulmen `POST /admin/signal` HTTP adapter.

## Quick Start (Fulmen Defaults)

Use `FulmenDefaultManager()` to match the Fulmen signal standard (subscribes to
`int` and `term`, plus `hup` on Unix; catalog double-tap `2s` / exit `130`;
`5s` INT and `30s` TERM shutdown grace periods; `ProcessExitAdapter` installed):

```go
mgr, err := signals.FulmenDefaultManager()
if err != nil {
    log.Fatal(err)
}

// Register a Unix config reload handler via Handle("hup", ...)
_, _ = mgr.Handle("hup", func(_ string) {
    reloadConfig()
})

// Register shutdown hooks (sysprims OnShutdown takes func())
mgr.OnShutdown(func() {
    closeConnections()
})

if _, err := mgr.Start(); err != nil {
    log.Fatal(err)
}
defer mgr.Stop()
mgr.Wait()
```

## Explicit Policy / Testing

`sysprims` defaults are explicit opt-in: `DefaultManagerPolicy()` subscribes to
`int` and `term` with **no grace period and no double-tap**, and `NewManager`
does **not** exit the process unless an exit adapter is installed via
`SetExitAdapter`.

For tests or embedded hosts that should not call `os.Exit`, build a manager with
`FulmenDefaultPolicy()` and omit `ProcessExitAdapter` (or pass a custom exit
adapter), or test state transitions directly with the pure `Reduce` function.

## Admin Signal Endpoint (`POST /admin/signal`)

`AdminSignalEndpoint` validates incoming signal tokens against the catchable
admin signal set (`HUP`, `TERM`, `INT`, `QUIT`, `USR1`, `USR2`, optionally
restricted via `AllowedSignals`), normalizes correlation IDs, emits structured
audit log events, and invokes a caller-supplied dispatcher callback with the
canonical catalog signal ID (`"hup"`, `"term"`, etc.).

Authentication, TLS, and rate limiting remain the responsibility of the caller's
HTTP server middleware.

```go
ep := signals.NewAdminSignalEndpoint(
    func(ctx context.Context, signalID string) error {
        return dispatchControlSignal(ctx, signalID)
    },
    signals.AdminSignalEndpointConfig{
        AllowedSignals: []string{"HUP", "TERM"},
        Logger: func(ev signals.SignalEndpointLogEvent) {
            auditLog(ev)
        },
    },
)
mux.Handle("/admin/signal", authMiddleware(ep))
```
