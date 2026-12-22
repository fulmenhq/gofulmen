package foundry

import (
	sysprimscat "github.com/3leaps/sysprims/catalog"
)

// MapToBSD maps a Fulmen exit code to its BSD sysexits.h equivalent using sysprims/catalog.
// Returns (bsdCode, true) if a BSD mapping exists, (0, false) if not.
func MapToBSD(code ExitCode) (int, bool) {
	mapped := sysprimscat.MapFulmenToBsd(code)
	if mapped == nil {
		return 0, false
	}
	return mapped.Code, true
}

// MapFromBSD maps a BSD sysexits.h exit code to its Fulmen equivalent using sysprims/catalog.
// Returns (fulmenCode, true) if a mapping exists, (0, false) if not.
func MapFromBSD(bsdCode int) (ExitCode, bool) {
	mapped := sysprimscat.MapBsdToFulmen(bsdCode)
	if mapped == nil {
		return 0, false
	}
	return mapped.Code, true
}

// GetBSDCodeInfo returns metadata about a BSD sysexits.h exit code from sysprims/catalog.
// Returns nil if the code is not recognized.
func GetBSDCodeInfo(bsdCode int) *BSDCodeInfo {
	if bsdCode == 0 {
		return &BSDCodeInfo{
			Code:        0,
			Name:        "EX_OK",
			Description: "Successful termination",
		}
	}
	profile := sysprimscat.BsdSysexitsProfile()
	for _, entry := range profile.Codes {
		if entry.Code == bsdCode {
			return &BSDCodeInfo{
				Code:        entry.Code,
				Name:        entry.Name,
				Description: entry.Description,
			}
		}
	}
	return nil
}

// BSDCodeInfo provides metadata about a BSD exit code.
type BSDCodeInfo struct {
	Code        int    `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}
