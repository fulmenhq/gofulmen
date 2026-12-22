package foundry

import (
	"sort"

	sysprimscat "github.com/3leaps/sysprims/catalog"
)

// ExitCodeInfo provides metadata for an exit code backed by sysprims/catalog.
type ExitCodeInfo struct {
	Code               int    `json:"code"`
	Name               string `json:"name"`
	Description        string `json:"description"`
	Category           string `json:"category"`
	BSDEquivalent      string `json:"bsd_equivalent,omitempty"`
	SimplifiedBasic    *int   `json:"simplified_basic,omitempty"`
	SimplifiedSeverity *int   `json:"simplified_severity,omitempty"`
}

// buildExitCodeInfo converts a sysprims/catalog.ExitCode into ExitCodeInfo.
func buildExitCodeInfo(entry sysprimscat.ExitCode) ExitCodeInfo {
	info := ExitCodeInfo{
		Code:        entry.Code,
		Name:        entry.Name,
		Description: entry.Description,
		Category:    entry.Category,
	}
	if bsd := sysprimscat.MapFulmenToBsd(entry.Code); bsd != nil {
		info.BSDEquivalent = bsd.Name
	}
	if basic, ok := simplifiedBasicForCategory(entry.Code, entry.Category); ok {
		info.SimplifiedBasic = &basic
	}
	if sev, ok := simplifiedSeverityForCategory(entry.Code, entry.Category); ok {
		info.SimplifiedSeverity = &sev
	}
	return info
}

// GetExitCodeInfo returns metadata for the specified exit code from sysprims/catalog.
// Returns (info, true) if found, (zero, false) if not in catalog.
func GetExitCodeInfo(code ExitCode) (ExitCodeInfo, bool) {
	entry, err := sysprimscat.ExitCodeByCode(code)
	if err != nil {
		return ExitCodeInfo{}, false
	}
	return buildExitCodeInfo(*entry), true
}

// LookupExitCode returns metadata for the specified exit code name (e.g., "EXIT_SUCCESS").
// Returns (info, true) if found, (zero, false) if not in catalog.
func LookupExitCode(name string) (ExitCodeInfo, bool) {
	entry, err := sysprimscat.ExitCodeByName(name)
	if err != nil {
		return ExitCodeInfo{}, false
	}
	return buildExitCodeInfo(*entry), true
}

// ListExitCodes returns all exit codes from sysprims/catalog, sorted by code number.
// Use ListOptions to filter results.
func ListExitCodes(opts ...ListOption) []ExitCodeInfo {
	config := &listConfig{}
	for _, opt := range opts {
		opt(config)
	}

	all := sysprimscat.ExitCodes()
	result := make([]ExitCodeInfo, 0, len(all))
	for _, entry := range all {
		if config.excludeSignalCodes && entry.Code >= 128 && entry.Code <= 165 {
			continue
		}
		result = append(result, buildExitCodeInfo(entry))
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Code < result[j].Code
	})
	return result
}

// ListOption configures how ListExitCodes filters results.
type ListOption func(*listConfig)

type listConfig struct {
	excludeSignalCodes bool
}

// WithoutSignalCodes excludes POSIX signal exit codes (128-165) from the results.
// Useful on Windows where signal codes are not supported.
func WithoutSignalCodes() ListOption {
	return func(c *listConfig) {
		c.excludeSignalCodes = true
	}
}
