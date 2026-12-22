// Package foundry provides standardized exit codes and metadata for Fulmen ecosystem applications.
//
// Exit code constants and catalog lookups are backed by github.com/3leaps/sysprims/catalog
// (compiled-in static tables generated from the pinned process-catalog contract).
// No runtime YAML parsing is performed.
package foundry

import (
	sysprimscat "github.com/3leaps/sysprims/catalog"
)

// ExitCode represents a standardized exit code from the Foundry catalog.
// It is an alias for int to maintain compatibility with os.Exit() and standard library.
type ExitCode = int

// Re-exported sysprims/catalog exit-code types.
type (
	ExitCodeEntry     = sysprimscat.ExitCode
	ExitCategory      = sysprimscat.ExitCategory
	ShellPresentation = sysprimscat.ShellPresentation
	ShellProjection   = sysprimscat.ShellProjection
	BsdSysexits       = sysprimscat.BsdSysexits
	BsdCode           = sysprimscat.BsdCode
	MappedCode        = sysprimscat.MappedCode
	MappingQuality    = sysprimscat.MappingQuality
	ExitProfile       = sysprimscat.ExitProfile
	ProfileComparison = sysprimscat.ProfileComparison
)

// Re-exported sysprims/catalog exit profiles and mapping qualities.
const (
	ProfileFulmen      = sysprimscat.ProfileFulmen
	ProfileBsdSysexits = sysprimscat.ProfileBsdSysexits
	QualityExact       = sysprimscat.QualityExact
	QualityPartial     = sysprimscat.QualityPartial
)

// Re-exported sysprims/catalog exit-code helpers.
var (
	CompareProfileCode          = sysprimscat.CompareProfileCode
	ShellPresentationConvention = sysprimscat.ShellPresentationConvention
	BsdSysexitsProfile          = sysprimscat.BsdSysexitsProfile
	ShellSignalExitCode         = sysprimscat.ShellSignalExitCode
	ExitCategories              = sysprimscat.ExitCategories
)

// Re-export all Fulmen exit code constants from sysprims/catalog.
const (
	// Standard Exit Codes (0-1)
	ExitSuccess = sysprimscat.ExitSuccess
	ExitFailure = sysprimscat.ExitFailure

	// Networking & Port Management (10-19)
	ExitPortInUse              = sysprimscat.ExitPortInUse
	ExitPortRangeExhausted     = sysprimscat.ExitPortRangeExhausted
	ExitInstanceAlreadyRunning = sysprimscat.ExitInstanceAlreadyRunning
	ExitNetworkUnreachable     = sysprimscat.ExitNetworkUnreachable
	ExitConnectionRefused      = sysprimscat.ExitConnectionRefused
	ExitConnectionTimeout      = sysprimscat.ExitConnectionTimeout

	// Configuration & Validation (20-29)
	ExitConfigInvalid       = sysprimscat.ExitConfigInvalid
	ExitMissingDependency   = sysprimscat.ExitMissingDependency
	ExitSsotVersionMismatch = sysprimscat.ExitSsotVersionMismatch
	ExitConfigFileNotFound  = sysprimscat.ExitConfigFileNotFound
	ExitEnvironmentInvalid  = sysprimscat.ExitEnvironmentInvalid

	// Runtime Errors (30-39)
	ExitHealthCheckFailed          = sysprimscat.ExitHealthCheckFailed
	ExitDatabaseUnavailable        = sysprimscat.ExitDatabaseUnavailable
	ExitExternalServiceUnavailable = sysprimscat.ExitExternalServiceUnavailable
	ExitResourceExhausted          = sysprimscat.ExitResourceExhausted
	ExitOperationTimeout           = sysprimscat.ExitOperationTimeout

	// Command-Line Usage Errors (40-49)
	ExitInvalidArgument         = sysprimscat.ExitInvalidArgument
	ExitMissingRequiredArgument = sysprimscat.ExitMissingRequiredArgument
	ExitUsage                   = sysprimscat.ExitUsage

	// Permissions & File Access (50-59)
	ExitPermissionDenied  = sysprimscat.ExitPermissionDenied
	ExitFileNotFound      = sysprimscat.ExitFileNotFound
	ExitDirectoryNotFound = sysprimscat.ExitDirectoryNotFound
	ExitFileReadError     = sysprimscat.ExitFileReadError
	ExitFileWriteError    = sysprimscat.ExitFileWriteError

	// Data & Processing Errors (60-69)
	ExitDataInvalid          = sysprimscat.ExitDataInvalid
	ExitParseError           = sysprimscat.ExitParseError
	ExitTransformationFailed = sysprimscat.ExitTransformationFailed
	ExitDataCorrupt          = sysprimscat.ExitDataCorrupt

	// Security & Authentication (70-79)
	ExitAuthenticationFailed = sysprimscat.ExitAuthenticationFailed
	ExitAuthorizationFailed  = sysprimscat.ExitAuthorizationFailed
	ExitSecurityViolation    = sysprimscat.ExitSecurityViolation
	ExitCertificateInvalid   = sysprimscat.ExitCertificateInvalid

	// Observability & Monitoring (80-89)
	ExitMetricsUnavailable      = sysprimscat.ExitMetricsUnavailable
	ExitTracingFailed           = sysprimscat.ExitTracingFailed
	ExitLoggingFailed           = sysprimscat.ExitLoggingFailed
	ExitAlertSystemFailed       = sysprimscat.ExitAlertSystemFailed
	ExitStructuredLoggingFailed = sysprimscat.ExitStructuredLoggingFailed

	// Testing & Validation (91-99)
	ExitTestFailure             = sysprimscat.ExitTestFailure
	ExitTestError               = sysprimscat.ExitTestError
	ExitTestInterrupted         = sysprimscat.ExitTestInterrupted
	ExitTestUsageError          = sysprimscat.ExitTestUsageError
	ExitTestNoTestsCollected    = sysprimscat.ExitTestNoTestsCollected
	ExitCoverageThresholdNotMet = sysprimscat.ExitCoverageThresholdNotMet

	// Shell & Timeout Conventions (124-127)
	ExitTimeout         = sysprimscat.ExitTimeout
	ExitTimeoutInternal = sysprimscat.ExitTimeoutInternal
	ExitCannotExecute   = sysprimscat.ExitCannotExecute
	ExitNotFound        = sysprimscat.ExitNotFound

	// Signal-Induced Exits (128-165)
	ExitSignalHup  = sysprimscat.ExitSignalHup
	ExitSignalInt  = sysprimscat.ExitSignalInt
	ExitSignalQuit = sysprimscat.ExitSignalQuit
	ExitSignalKill = sysprimscat.ExitSignalKill
	ExitSignalPipe = sysprimscat.ExitSignalPipe
	ExitSignalAlrm = sysprimscat.ExitSignalAlrm
	ExitSignalTerm = sysprimscat.ExitSignalTerm
	ExitSignalUsr1 = sysprimscat.ExitSignalUsr1
	ExitSignalUsr2 = sysprimscat.ExitSignalUsr2
)
