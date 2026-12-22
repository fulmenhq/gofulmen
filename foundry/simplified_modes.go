package foundry

// SimplifiedMode represents a simplified exit code mapping mode.
// Simplified modes collapse the full exit code space into a smaller set
// for novice users or environments with limited exit code support.
type SimplifiedMode string

const (
	// SimplifiedModeBasic provides a minimal 3-value exit code set:
	// 0 (success), 1 (general failure), 2 (usage error).
	SimplifiedModeBasic SimplifiedMode = "basic"

	// SimplifiedModeSeverity provides an 8-value category/severity exit code set (0-7).
	SimplifiedModeSeverity SimplifiedMode = "severity"
)

// Explicit pinned simplified-mode maps matching Crucible exit-codes.yaml.
var simplifiedBasicMap = map[int]int{
	0: 0,
	1: 1, 10: 1, 11: 1, 12: 1, 13: 1, 14: 1, 15: 1,
	20: 1, 21: 1, 22: 1, 23: 1, 24: 1,
	30: 1, 31: 1, 32: 1, 33: 1, 34: 1,
	40: 1, 41: 1,
	50: 1, 51: 1, 52: 1, 53: 1, 54: 1,
	60: 1, 61: 1, 62: 1, 63: 1,
	70: 1, 71: 1, 72: 1, 73: 1,
	80: 1, 81: 1, 82: 1, 83: 1, 84: 1,
	91: 1, 92: 1, 93: 1, 94: 1, 95: 1, 96: 1,
	124: 1, 125: 1, 126: 1, 127: 1,
	129: 1, 130: 1, 131: 1, 137: 1, 138: 1, 140: 1, 141: 1, 142: 1, 143: 1,
	64: 2,
}

var simplifiedSeverityMap = map[int]int{
	0:  0,
	40: 1, 41: 1, 64: 1,
	20: 2, 21: 2, 22: 2, 23: 2, 24: 2,
	30: 3, 31: 3, 32: 3, 33: 3, 34: 3, 60: 3, 61: 3, 62: 3, 63: 3, 124: 3,
	10: 4, 11: 4, 12: 4, 13: 4, 14: 4, 15: 4,
	50: 4, 51: 4, 52: 4, 53: 4, 54: 4,
	125: 4, 126: 4, 127: 4,
	129: 4, 130: 4, 131: 4, 137: 4, 138: 4, 140: 4, 141: 4, 142: 4, 143: 4,
	70: 5, 71: 5, 72: 5, 73: 5,
	91: 6, 92: 6, 93: 6, 94: 6, 95: 6, 96: 6,
	80: 7, 81: 7, 82: 7, 83: 7, 84: 7,
}

// MapToSimplified maps a Fulmen exit code to a simplified mode code.
// Returns (mappedCode, true) if a mapping exists, (0, false) if not.
func MapToSimplified(code ExitCode, mode SimplifiedMode) (int, bool) {
	info, found := GetExitCodeInfo(code)
	if !found {
		return 0, false
	}

	switch mode {
	case SimplifiedModeBasic:
		if info.SimplifiedBasic != nil {
			return *info.SimplifiedBasic, true
		}
	case SimplifiedModeSeverity:
		if info.SimplifiedSeverity != nil {
			return *info.SimplifiedSeverity, true
		}
	}

	return 0, false
}

// ListSimplifiedModes returns all available simplified mode identifiers.
func ListSimplifiedModes() []SimplifiedMode {
	return []SimplifiedMode{
		SimplifiedModeBasic,
		SimplifiedModeSeverity,
	}
}

// GetSimplifiedModeInfo returns metadata about a simplified mode.
// Returns nil if the mode is not recognized.
func GetSimplifiedModeInfo(mode SimplifiedMode) *SimplifiedModeInfo {
	switch mode {
	case SimplifiedModeBasic:
		return &SimplifiedModeInfo{
			ID:          string(SimplifiedModeBasic),
			Name:        "Basic Exit Codes",
			Description: "Minimal exit code set for simple scripts and novice-friendly tools",
			Codes: []SimplifiedCodeInfo{
				{Code: 0, Name: "SUCCESS", Description: "Operation completed successfully"},
				{Code: 1, Name: "ERROR", Description: "General error or failure"},
				{Code: 2, Name: "USAGE_ERROR", Description: "Command usage error or invalid arguments"},
			},
		}
	case SimplifiedModeSeverity:
		return &SimplifiedModeInfo{
			ID:          string(SimplifiedModeSeverity),
			Name:        "Severity-Based Exit Codes",
			Description: "Exit codes grouped by severity level for intermediate users",
			Codes: []SimplifiedCodeInfo{
				{Code: 0, Name: "SUCCESS", Description: "Operation completed successfully"},
				{Code: 1, Name: "USER_ERROR", Description: "User input or argument error"},
				{Code: 2, Name: "CONFIG_ERROR", Description: "Configuration or validation error"},
				{Code: 3, Name: "RUNTIME_ERROR", Description: "Runtime operation error"},
				{Code: 4, Name: "SYSTEM_ERROR", Description: "System resource or permission error"},
				{Code: 5, Name: "SECURITY_ERROR", Description: "Security or authentication error"},
				{Code: 6, Name: "TEST_FAILURE", Description: "Test execution failure"},
				{Code: 7, Name: "OBSERVABILITY_ERROR", Description: "Observability infrastructure error"},
			},
		}
	default:
		return nil
	}
}

func simplifiedBasicForCategory(code int, _ string) (int, bool) {
	v, ok := simplifiedBasicMap[code]
	return v, ok
}

func simplifiedSeverityForCategory(code int, _ string) (int, bool) {
	v, ok := simplifiedSeverityMap[code]
	return v, ok
}

// SimplifiedModeInfo provides metadata about a simplified mode.
type SimplifiedModeInfo struct {
	ID          string               `json:"id"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Codes       []SimplifiedCodeInfo `json:"codes"`
}

// SimplifiedCodeInfo provides metadata about a simplified exit code.
type SimplifiedCodeInfo struct {
	Code        int    `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
}
