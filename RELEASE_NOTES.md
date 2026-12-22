# Release Notes

This document tracks release notes and checklists for gofulmen releases.

> **Convention**: Keep only latest 3 releases here to prevent file bloat. Older releases are archived in `docs/releases/`.

## [0.4.0] - 2026-12-22

### sysprims signal & catalog delegation

**Release Type**: Minor Release (Breaking API Changes)

#### Security Notice

**`signals.AdminSignalEndpoint` has NO built-in authentication, TLS/mTLS verification, or rate limiting.** Unlike v0.3.x `HTTPHandler`, callers must wrap `AdminSignalEndpoint` with auth, TLS/mTLS, and rate-limiting middleware before exposing it. See `docs/releases/v0.4.0.md` and `signals/example_migration_test.go`.

#### Overview

Delegates signal catalogs, exit-code catalogs, and runtime signal management to `github.com/3leaps/sysprims` (v0.7.0), removing gofulmen's bespoke `os/signal` listener runtime and runtime YAML catalog parsing.

#### Highlights

- **signals**: Re-exports `sysprims/signal` manager and reducer types; adds `FulmenDefaultPolicy()` and `FulmenDefaultManager()` (5s INT / 30s TERM grace force-exit + catalog double-tap + Unix `hup`).
- **signals HTTP**: Replaces `HTTPHandler` with `AdminSignalEndpoint` (callback dispatcher, HTTP `202 Accepted`, 8 KiB body limit, trailing-JSON rejection, structured audit logging).
- **foundry**: Backs `foundry/signals` and `foundry` exit-code/BSD lookups with `sysprims/catalog` static tables while preserving `MaxSignalGlobPattern = 64` and exact simplified-mode parity.
- **Verification**: 36/36 `sysprims` reducer conformance vectors, embedded Crucible parity tests, cross-OS builds (`linux`, `darwin`, `windows`, `freebsd`), `govulncheck` (0 vulns), `make check-all`.

#### For Library Consumers

See `docs/releases/v0.4.0.md` for full breaking changes, removed exports, behavioral differences from v0.3.x, and compiled migration examples.

---

## [0.3.7] - 2026-12-22

### Logging redaction fix and Go 1.26.12 toolchain refresh

**Release Type**: Patch Release (Security Fix + Toolchain Refresh)

#### Overview

This release fixes structured-field and `With`-bound field redaction in `logging`, raises the Go library floor to 1.26.12, updates `goneat` to v0.6.12 and the CI runner to v0.5.20 (digest-pinned), and refreshes cooled dependencies.

#### Security Notice

**gofulmen v0.3.6 and earlier wrote redacted structured fields and `With`-bound fields in plaintext.** Consumers who relied on structured-field redaction should review retained logs produced under v0.3.6 and earlier.

#### Highlights

- **logging**: Redaction middleware now replaces sensitive structured fields in place (emitting each key once) and routes `With`-bound and static fields through redaction before encoding. Preserves untouched typed zap encoding and single evaluation of stateful marshalers; protects panic diagnostics and rich-error companions (`<key>Verbose`, `<key>Causes`) with exact provenance and scoped custom-marshaler inference.
- **Go 1.26.12 & Tooling**: Raised `go.mod` and tool detection to Go 1.26.12 with `GOTOOLCHAIN=local` in CI, updated `goneat` to v0.6.12, digest-pinned `goneat-tools-runner-glibc:v0.5.20`, and pinned `go-licenses/v2` v2.0.1 and `golangci-lint/v2` v2.14.0.
- **Dependencies**: Updated cooled direct and indirect modules and removed the expired `doublestar` cooling waiver. Crucible remains at v0.4.19.

#### For Library Consumers

Consumers must use Go 1.26.12 or newer. No public API migration is required, but structured log output changes when middleware is active:

- Caller fields named `timestamp`, `severity`, `logger`, `message`, or `stacktrace` are dropped instead of emitted as duplicate keys.
- Repeated field keys keep only the last value, and structured fields are written in sorted key order.
- With built-in redaction enabled, custom-marshaler string keys ending in `Error` receive fixed text (`log field encoding failed`), and inferred `<key>Verbose`/`<key>Causes` sibling fields for protected sources are removed.

See `docs/releases/v0.3.7.md` and `logging/README.md` for details.

#### Testing

- `make check-all` and `make precommit` on Go 1.26.12
- `go test -race ./logging -count=1`
- `govulncheck ./...` (0 reachable findings)
- `goneat assess --categories dependencies` (passed)

---

## [0.3.6] - 2026-09-21

### Configuration, validation, and archive reliability

**Release Type**: Patch Release (Features + Reliability)

#### Overview

This release adds focused configuration, validation, and build identity APIs while tightening archive checksum handling. It also refreshes the project tooling and dependency floor.

#### Highlights

- **config**: Added `config.MergeMaps` and `config.DeepCopyMap`. Both validate supported value graphs, return errors for unsupported or cyclic values, and do not mutate caller-owned maps or slices.
- **schema**: Added offline file-backed instance validation with `file://` references and configurable reference directories.
- **buildinfo**: Added stamp-aware host binary identity resolution. `Resolve` uses explicit build stamps and does not use process environment fallback values.
- **fulpack**: Unsupported checksum selections now fail closed, and plain gzip creation uses compression level 6 consistently.
- **Tooling and dependencies**: Updated goneat to v0.6.0, the CI runner image to `goneat-tools-runner-glibc:v0.5.6`, Crucible to v0.4.19, and `golang.org/x/text` to v0.41.0 for GO-2026-5970. The module retains its Go 1.25 library floor.

#### For Library Consumers

`config.MergeMaps` and `config.DeepCopyMap` provide bounded, non-mutating helpers for configuration values. They return an error when a value graph contains unsupported mutable values or cycles.

No public API migration is required for v0.3.6.

#### Testing

- `make precommit`
- Pull-request CI: `Test (container)` and `External Installation Test`

---

## Archived releases

Older release notes are archived under `docs/releases/`.
