# Release Notes

This document tracks release notes and checklists for gofulmen releases.

> **Convention**: Keep only latest 3 releases here to prevent file bloat. Older releases are archived in `docs/releases/`.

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

## [0.3.5] - 2026-05-12

### Release hygiene, appidentity precedence, and dependency refresh

**Release Type**: Patch Release (Reliability + Maintenance)

#### Overview

This release tightens the v0.3.x foundation before downstream adoption: embedded appidentity now wins over ambient checkout discovery, CI and local lint formatting are aligned, release-blocking high security findings are cleared, and the direct dependency wave is current.

No new exported config utility primitives are included in v0.3.5. That API design was deferred to v0.3.6 so the semantics can be settled against confirmed downstream needs without expanding the v0.3.5 release scope.

#### Highlights

- **appidentity**: Embedded identities now short-circuit CWD and executable-directory ancestor discovery, so packaged binaries do not self-identify as a nearby foreign repository.
- **security**: Added checked ZIP size conversions, permission-mode normalization, validated path/binary resolution, CRC byte serialization helpers, and related hardening to clear release-blocking high findings.
- **CI/tooling**: Updated the Fulmen toolbox runner, aligned `.yamlfmt`/`.yamllint` behavior with goneat, and kept the external installation test active on pull requests.
- **Git hooks**: Regenerated goneat hooks without guardian browser interception now that the repository is moving from direct-push safeguards toward merge-policy protection.
- **Lint cleanup**: Moved larger Make recipes into scripts and replaced `WriteString(fmt.Sprintf(...))` patterns with direct `fmt.Fprintf` calls.
- **Dependency updates**:
  - `go.uber.org/zap` v1.27.1 → v1.28.0
  - `github.com/mattn/go-runewidth` v0.0.20 → v0.0.23
  - `golang.org/x/mod` v0.33.0 → v0.36.0
  - `golang.org/x/text` v0.34.0 → v0.37.0
  - `golang.org/x/time` v0.14.0 → v0.15.0

#### For Library Consumers

Consumers that embed appidentity data in shipped binaries get safer default behavior: the embedded identity is preferred over ambient filesystem discovery unless an explicit path or `FULMEN_APP_IDENTITY_PATH` is provided.

No public API migration is required for v0.3.5.

#### Testing

- `make check-all`
- `make precommit`
- Pull-request CI: `Test (container)` and `External Installation Test`

---

## Archived releases

Older release notes are archived under `docs/releases/`.
