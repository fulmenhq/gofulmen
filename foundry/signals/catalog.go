// Package signals provides standardized signal catalog lookups backed by
// github.com/3leaps/sysprims/catalog (compiled-in static tables generated from
// the pinned process-catalog contract). No runtime YAML parsing is performed.
package signals

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"

	sysprimscat "github.com/3leaps/sysprims/catalog"
)

// MaxSignalGlobPattern is the maximum accepted byte length for glob patterns
// passed to MatchSignalNames. Patterns longer than this cap return an empty
// slice to bound CPU work on untrusted inputs.
const MaxSignalGlobPattern = 64

// Re-exported sysprims/catalog signal types.
type (
	Signal              = sysprimscat.Signal
	Platform            = sysprimscat.Platform
	UnixTriple          = sysprimscat.UnixTriple
	UnixSupport         = sysprimscat.UnixSupport
	WindowsSupport      = sysprimscat.WindowsSupport
	PlatformSupport     = sysprimscat.PlatformSupport
	SignalCapabilities  = sysprimscat.SignalCapabilities
	WindowsMappingKind  = sysprimscat.WindowsMappingKind
	WindowsMapping      = sysprimscat.WindowsMapping
	DoubleTapDefaults   = sysprimscat.DoubleTapDefaults
	WindowsConsoleEvent = sysprimscat.WindowsConsoleEvent
	CatalogSource       = sysprimscat.CatalogSource
)

// Re-exported sysprims/catalog platform and support constants.
const (
	Linux   = sysprimscat.Linux
	Darwin  = sysprimscat.Darwin
	FreeBSD = sysprimscat.FreeBSD
	Windows = sysprimscat.Windows

	UnixNative      = sysprimscat.UnixNative
	UnixUnsupported = sysprimscat.UnixUnsupported

	WindowsMapped      = sysprimscat.WindowsMapped
	WindowsUnsupported = sysprimscat.WindowsUnsupported

	WindowsMappingConsoleEvent     = sysprimscat.WindowsMappingConsoleEvent
	WindowsMappingTerminateProcess = sysprimscat.WindowsMappingTerminateProcess

	SignalsCatalogVersion = sysprimscat.SignalsCatalogVersion
)

// Re-exported sysprims/catalog errors and source metadata.
var (
	Source                          = sysprimscat.Source
	ErrUnknownSignal                = sysprimscat.ErrUnknownSignal
	ErrUnknownSignalNumber          = sysprimscat.ErrUnknownSignalNumber
	ErrUnknownPlatform              = sysprimscat.ErrUnknownPlatform
	ErrUnsupportedPlatformNumbering = sysprimscat.ErrUnsupportedPlatformNumbering
)

// Re-exported sysprims/catalog package-level lookup helpers.
var (
	ParsePlatform        = sysprimscat.ParsePlatform
	SignalByID           = sysprimscat.SignalByID
	SignalByName         = sysprimscat.SignalByName
	ResolveSignalName    = sysprimscat.ResolveSignalName
	ResolveSignalNumber  = sysprimscat.ResolveSignalNumber
	WindowsConsoleEvents = sysprimscat.WindowsConsoleEvents
)

// CurrentPlatform returns the sysprims catalog Platform matching runtime.GOOS,
// or ("", false) when runtime.GOOS is not one of the cataloged platforms.
func CurrentPlatform() (Platform, bool) {
	p, err := sysprimscat.ParsePlatform(runtime.GOOS)
	if err != nil {
		return "", false
	}
	return p, true
}

// Catalog provides immutable access to the process signal catalog backed by
// sysprims/catalog static tables.
type Catalog struct{}

// NewCatalog creates a new Catalog facade backed by sysprims/catalog.
func NewCatalog() *Catalog {
	return &Catalog{}
}

// GetDefaultCatalog returns a singleton Catalog instance.
func GetDefaultCatalog() *Catalog {
	defaultCatalogOnce.Do(func() {
		defaultCatalog = NewCatalog()
	})
	return defaultCatalog
}

var (
	defaultCatalog     *Catalog
	defaultCatalogOnce sync.Once
)

// Version returns the sysprims signals catalog version string.
func (c *Catalog) Version() (string, error) {
	return sysprimscat.SignalsCatalogVersion, nil
}

// GetSignal retrieves a signal definition by exact ID (e.g., "term", "int", "hup").
func (c *Catalog) GetSignal(id string) (*Signal, error) {
	sig, ok := sysprimscat.SignalByID(id)
	if !ok {
		return nil, fmt.Errorf("signal not found: %s", id)
	}
	return sig, nil
}

// GetSignalByName retrieves a signal definition by exact canonical name (e.g., "SIGTERM").
func (c *Catalog) GetSignalByName(name string) (*Signal, error) {
	sig, ok := sysprimscat.SignalByName(name)
	if !ok {
		return nil, fmt.Errorf("signal not found: %s", name)
	}
	return sig, nil
}

// ListSignals returns all signal definitions in contract order (sorted by ID ascending).
func (c *Catalog) ListSignals() ([]*Signal, error) {
	all := sysprimscat.Signals()
	out := make([]*Signal, len(all))
	for i := range all {
		s := all[i]
		out[i] = &s
	}
	return out, nil
}

// ResolveSignal resolves a user-supplied signal name or numeric string.
//
// Accepts canonical names ("SIGTERM"), aliases ("TERM"), IDs ("term"),
// case-insensitively with leading/trailing whitespace trimmed, or a positive
// native signal number on the current Unix platform (e.g., "15" -> SIGTERM).
// Returns nil if the signal cannot be resolved.
func (c *Catalog) ResolveSignal(name string) *Signal {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil
	}
	if num, err := strconv.Atoi(trimmed); err == nil && num > 0 {
		if p, ok := CurrentPlatform(); ok && p != Windows {
			if sig, err := sysprimscat.ResolveSignalNumber(p, num); err == nil {
				return sig
			}
		}
		return nil
	}
	sig, err := sysprimscat.ResolveSignalName(trimmed)
	if err != nil {
		return nil
	}
	return sig
}

// ListSignalNames returns all canonical signal names in contract order.
func (c *Catalog) ListSignalNames() ([]string, error) {
	all := sysprimscat.Signals()
	names := make([]string, len(all))
	for i := range all {
		names[i] = all[i].Name
	}
	return names, nil
}

// MatchSignalNames returns canonical signal names matching a glob pattern
// ('*' and '?', ASCII case-insensitive) in contract order.
//
// Patterns exceeding MaxSignalGlobPattern bytes after trimming return an empty slice.
func (c *Catalog) MatchSignalNames(pattern string) ([]string, error) {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" || len(trimmed) > MaxSignalGlobPattern {
		return []string{}, nil
	}
	return sysprimscat.MatchSignalNames(trimmed), nil
}

// MatchSignalNames is the package-level glob matcher with MaxSignalGlobPattern cap.
func MatchSignalNames(pattern string) []string {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" || len(trimmed) > MaxSignalGlobPattern {
		return []string{}
	}
	return sysprimscat.MatchSignalNames(trimmed)
}
