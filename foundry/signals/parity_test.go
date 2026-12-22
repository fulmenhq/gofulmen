package signals

import (
	"testing"

	"github.com/fulmenhq/gofulmen/crucible"
	"gopkg.in/yaml.v3"
)

type crucibleSignalsYAML struct {
	Signals []struct {
		ID         string `yaml:"id"`
		Name       string `yaml:"name"`
		UnixNumber int    `yaml:"unix_number"`
	} `yaml:"signals"`
}

// TestSysprimsCatalogMatchesEmbeddedCrucibleYAML verifies parity between the
// sysprims/catalog static signal table and the embedded fulmenhq/crucible
// signals.yaml asset.
func TestSysprimsCatalogMatchesEmbeddedCrucibleYAML(t *testing.T) {
	raw, err := crucible.ConfigRegistry.Library().Foundry().Signals()
	if err != nil {
		t.Fatalf("load embedded crucible signals.yaml: %v", err)
	}
	var embedded crucibleSignalsYAML
	if err := yaml.Unmarshal(raw, &embedded); err != nil {
		t.Fatalf("parse embedded crucible signals.yaml: %v", err)
	}
	if len(embedded.Signals) == 0 {
		t.Fatal("embedded crucible signals.yaml has no signals")
	}

	cat := GetDefaultCatalog()
	for _, want := range embedded.Signals {
		sig, err := cat.GetSignal(want.ID)
		if err != nil {
			t.Errorf("sysprims/catalog missing crucible signal id=%q (%s): %v", want.ID, want.Name, err)
			continue
		}
		if sig.Name != want.Name {
			t.Errorf("signal %q: name=%q, want %q", want.ID, sig.Name, want.Name)
		}
		if linuxNum, ok := sig.Number(Linux); !ok || linuxNum != want.UnixNumber {
			t.Errorf("signal %q: linux number=(%d, %v), want %d", want.ID, linuxNum, ok, want.UnixNumber)
		}
	}
}
