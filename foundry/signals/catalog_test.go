package signals

import (
	"runtime"
	"strings"
	"testing"
)

func TestCatalogLookups(t *testing.T) {
	cat := GetDefaultCatalog()
	if cat == nil {
		t.Fatal("GetDefaultCatalog returned nil")
	}

	ver, err := cat.Version()
	if err != nil || ver == "" {
		t.Fatalf("Version() = (%q, %v), want non-empty", ver, err)
	}

	term, err := cat.GetSignal("term")
	if err != nil {
		t.Fatalf("GetSignal(term): %v", err)
	}
	if term.Name != "SIGTERM" {
		t.Fatalf("term.Name=%q, want SIGTERM", term.Name)
	}
	if n, ok := term.Number(Linux); !ok || n != 15 {
		t.Fatalf("term.Number(Linux)=(%d, %v), want (15, true)", n, ok)
	}

	byName, err := cat.GetSignalByName("SIGINT")
	if err != nil {
		t.Fatalf("GetSignalByName(SIGINT): %v", err)
	}
	if byName.ID != "int" {
		t.Fatalf("SIGINT.ID=%q, want int", byName.ID)
	}
	if byName.DoubleTapDefaults == nil || byName.DoubleTapDefaults.ExitCode != 130 {
		t.Fatalf("SIGINT DoubleTapDefaults=%+v, want exit_code=130", byName.DoubleTapDefaults)
	}

	if _, err := cat.GetSignal("nonexistent"); err == nil {
		t.Fatal("expected error for nonexistent signal ID")
	}
	if _, err := cat.GetSignalByName("SIGNOPE"); err == nil {
		t.Fatal("expected error for nonexistent signal name")
	}

	all, err := cat.ListSignals()
	if err != nil || len(all) < 8 {
		t.Fatalf("ListSignals() = (%d, %v), want >= 8", len(all), err)
	}
}

func TestResolveSignalAndGlobCap(t *testing.T) {
	cat := GetDefaultCatalog()

	for _, query := range []string{"SIGTERM", "term", "TERM", "  sigterm  "} {
		sig := cat.ResolveSignal(query)
		if sig == nil || sig.Name != "SIGTERM" {
			t.Fatalf("ResolveSignal(%q) = %+v, want SIGTERM", query, sig)
		}
	}

	if runtime.GOOS != "windows" {
		sig := cat.ResolveSignal("15")
		if sig == nil || sig.Name != "SIGTERM" {
			t.Fatalf("ResolveSignal(15) = %+v, want SIGTERM", sig)
		}
	}

	for _, bad := range []string{"", "   ", "SIGFOO", "-1", "0"} {
		if sig := cat.ResolveSignal(bad); sig != nil {
			t.Fatalf("ResolveSignal(%q) = %+v, want nil", bad, sig)
		}
	}

	names, err := cat.ListSignalNames()
	if err != nil || len(names) < 8 {
		t.Fatalf("ListSignalNames() = (%d, %v), want >= 8", len(names), err)
	}

	matches, err := cat.MatchSignalNames("*USR*")
	if err != nil {
		t.Fatalf("MatchSignalNames: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("MatchSignalNames(*USR*) = %v, want 2 matches", matches)
	}

	// Enforce MaxSignalGlobPattern cap (64 bytes).
	overlong := strings.Repeat("*", MaxSignalGlobPattern+1)
	capped, err := cat.MatchSignalNames(overlong)
	if err != nil || len(capped) != 0 {
		t.Fatalf("overlong glob returned (%v, %v), want empty", capped, err)
	}
	if pkgCapped := MatchSignalNames(overlong); len(pkgCapped) != 0 {
		t.Fatalf("package MatchSignalNames overlong returned %v, want empty", pkgCapped)
	}
}
