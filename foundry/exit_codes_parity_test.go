package foundry

import (
	"testing"

	"github.com/fulmenhq/crucible"
	"gopkg.in/yaml.v3"
)

type crucibleExitCodesYAML struct {
	Categories []struct {
		ID    string `yaml:"id"`
		Codes []struct {
			Code int    `yaml:"code"`
			Name string `yaml:"name"`
		} `yaml:"codes"`
	} `yaml:"categories"`
	SimplifiedModes []struct {
		ID       string `yaml:"id"`
		Mappings []struct {
			SimplifiedCode int   `yaml:"simplified_code"`
			MapsFrom       []int `yaml:"maps_from"`
		} `yaml:"mappings"`
	} `yaml:"simplified_modes"`
}

// TestSysprimsExitCodesMatchEmbeddedCrucibleYAML verifies parity between the
// sysprims/catalog static exit-code table (and simplified-mode mappings) and
// the embedded fulmenhq/crucible exit-codes.yaml asset.
func TestSysprimsExitCodesMatchEmbeddedCrucibleYAML(t *testing.T) {
	raw, err := crucible.GetConfig("library/foundry/exit-codes.yaml")
	if err != nil {
		t.Fatalf("load embedded crucible exit-codes.yaml: %v", err)
	}
	var embedded crucibleExitCodesYAML
	if err := yaml.Unmarshal(raw, &embedded); err != nil {
		t.Fatalf("parse embedded crucible exit-codes.yaml: %v", err)
	}

	wantBasic := make(map[int]int)
	wantSeverity := make(map[int]int)
	for _, m := range embedded.SimplifiedModes {
		for _, mapping := range m.Mappings {
			for _, c := range mapping.MapsFrom {
				switch m.ID {
				case "basic":
					wantBasic[c] = mapping.SimplifiedCode
				case "severity":
					wantSeverity[c] = mapping.SimplifiedCode
				}
			}
		}
	}

	checked := 0
	for _, cat := range embedded.Categories {
		for _, want := range cat.Codes {
			info, ok := GetExitCodeInfo(want.Code)
			if !ok {
				t.Errorf("sysprims/catalog missing crucible exit code %d (%s)", want.Code, want.Name)
				continue
			}
			if info.Name != want.Name {
				t.Errorf("exit code %d: name=%q, want %q", want.Code, info.Name, want.Name)
			}

			gotBasic, hasBasic := MapToSimplified(want.Code, SimplifiedModeBasic)
			expBasic, expHasBasic := wantBasic[want.Code]
			if hasBasic != expHasBasic || (hasBasic && gotBasic != expBasic) {
				t.Errorf("exit code %d basic: got (%d, %v), want (%d, %v)", want.Code, gotBasic, hasBasic, expBasic, expHasBasic)
			}

			gotSev, hasSev := MapToSimplified(want.Code, SimplifiedModeSeverity)
			expSev, expHasSev := wantSeverity[want.Code]
			if hasSev != expHasSev || (hasSev && gotSev != expSev) {
				t.Errorf("exit code %d severity: got (%d, %v), want (%d, %v)", want.Code, gotSev, hasSev, expSev, expHasSev)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("checked zero exit codes from embedded crucible catalog")
	}
}
