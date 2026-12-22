package signals

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

const expectedReducerVectors = 36

type reducerVectorFile struct {
	Suite     string         `json:"suite"`
	MaxNowMs  uint64         `json:"max_now_ms"`
	ExitCodes map[string]int `json:"exit_codes"`
	Vectors   []struct {
		ID     string `json:"id"`
		Policy struct {
			Subscriptions []string `json:"subscriptions"`
			DoubleTap     *struct {
				WindowMs uint64 `json:"window_ms"`
				ExitCode int    `json:"exit_code"`
			} `json:"double_tap"`
			GraceMs struct {
				Int  *uint64 `json:"int"`
				Term *uint64 `json:"term"`
			} `json:"grace_ms"`
		} `json:"policy"`
		Steps []struct {
			Event struct {
				Type  string `json:"type"`
				ID    string `json:"id"`
				NowMs uint64 `json:"now_ms"`
			} `json:"event"`
			Effects []map[string]any `json:"effects"`
			Error   string           `json:"error"`
		} `json:"steps"`
		FinalPhase string `json:"final_phase"`
	} `json:"vectors"`
}

var reduceErrorSentinels = map[string]error{
	"time_out_of_range": ErrTimeOutOfRange,
	"missing_exit_code": ErrMissingExitCode,
	"deadline_overflow": ErrDeadlineOverflow,
}

func effectToJSON(e ManagerEffect) map[string]any {
	m := map[string]any{"effect": e.Kind.String()}
	switch e.Kind {
	case EffectDeliver, EffectShutdownRequested:
		m["signal"] = e.Signal
	case EffectForceExitRequested:
		m["code"] = float64(e.Code)
		m["reason"] = e.Reason.String()
	}
	return m
}

func TestSysprimsReducerConformanceVectors(t *testing.T) {
	path := filepath.Join("testdata", "reducer.vectors.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var doc reducerVectorFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if doc.Suite != "signal-manager-reducer" {
		t.Fatalf("unexpected suite %q", doc.Suite)
	}
	if doc.MaxNowMs != MaxNowMs {
		t.Fatalf("max_now_ms=%d, want %d", doc.MaxNowMs, MaxNowMs)
	}
	if len(doc.Vectors) != expectedReducerVectors {
		t.Fatalf("vector count=%d, want %d", len(doc.Vectors), expectedReducerVectors)
	}

	for _, v := range doc.Vectors {
		t.Run(v.ID, func(t *testing.T) {
			var dt *DoubleTap
			if v.Policy.DoubleTap != nil {
				dt = &DoubleTap{
					WindowMs: v.Policy.DoubleTap.WindowMs,
					ExitCode: v.Policy.DoubleTap.ExitCode,
				}
			}
			p, err := NewManagerPolicy(
				v.Policy.Subscriptions,
				dt,
				GraceMs{Int: v.Policy.GraceMs.Int, Term: v.Policy.GraceMs.Term},
			)
			if err != nil {
				t.Fatalf("NewManagerPolicy: %v", err)
			}

			state := NewManagerState()
			for i, step := range v.Steps {
				var ev ManagerEvent
				switch step.Event.Type {
				case "signal":
					ev = SignalEvent(step.Event.ID, step.Event.NowMs)
				case "tick":
					ev = TickEvent(step.Event.NowMs)
				case "shutdown_complete":
					ev = ShutdownCompleteEvent(step.Event.NowMs)
				case "stop":
					ev = StopEvent(step.Event.NowMs)
				default:
					t.Fatalf("step %d: unknown event type %q", i, step.Event.Type)
				}

				effects, err := Reduce(state, ev, p)
				if step.Error != "" {
					wantErr, ok := reduceErrorSentinels[step.Error]
					if !ok {
						t.Fatalf("step %d: unknown expected error %q", i, step.Error)
					}
					if !errors.Is(err, wantErr) {
						t.Fatalf("step %d: got err %v, want %v", i, err, wantErr)
					}
					continue
				}
				if err != nil {
					t.Fatalf("step %d: unexpected err: %v", i, err)
				}

				got := make([]map[string]any, len(effects))
				for j, eff := range effects {
					got[j] = effectToJSON(eff)
				}
				want := step.Effects
				if want == nil {
					want = []map[string]any{}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("step %d: effects=%v, want %v", i, got, want)
				}
			}

			if gotPhase := state.Phase().Kind.String(); gotPhase != v.FinalPhase {
				t.Fatalf("final_phase=%q, want %q", gotPhase, v.FinalPhase)
			}
		})
	}
}

func TestFulmenDefaultPolicyMatchesCatalogDefaults(t *testing.T) {
	policy, err := FulmenDefaultPolicy()
	if err != nil {
		t.Fatalf("FulmenDefaultPolicy: %v", err)
	}

	subs := policy.Subscriptions()
	hasInt, hasTerm, hasHup := false, false, false
	for _, s := range subs {
		switch s {
		case "int":
			hasInt = true
		case "term":
			hasTerm = true
		case "hup":
			hasHup = true
		}
	}
	if !hasInt || !hasTerm {
		t.Fatalf("expected int and term subscriptions, got %v", subs)
	}
	if runtime.GOOS == "windows" {
		if hasHup {
			t.Fatalf("did not expect hup subscription on windows, got %v", subs)
		}
	} else {
		if !hasHup {
			t.Fatalf("expected hup subscription on unix, got %v", subs)
		}
	}

	dt, ok := policy.DoubleTap()
	if !ok {
		t.Fatal("expected DoubleTap enabled on FulmenDefaultPolicy")
	}
	catalogDT, err := DoubleTapFromCatalog()
	if err != nil {
		t.Fatalf("DoubleTapFromCatalog: %v", err)
	}
	if dt != catalogDT {
		t.Fatalf("DoubleTap=%+v, want %+v", dt, catalogDT)
	}

	grace := policy.GraceMs()
	if grace.Int == nil || *grace.Int != FulmenDefaultIntGraceMs {
		t.Fatalf("GraceMs.Int=%v, want %d", grace.Int, FulmenDefaultIntGraceMs)
	}
	if grace.Term == nil || *grace.Term != FulmenDefaultTermGraceMs {
		t.Fatalf("GraceMs.Term=%v, want %d", grace.Term, FulmenDefaultTermGraceMs)
	}
}

func TestFulmenDefaultPolicyTermGraceExpiryForceExits143(t *testing.T) {
	policy, err := FulmenDefaultPolicy()
	if err != nil {
		t.Fatalf("FulmenDefaultPolicy: %v", err)
	}
	state := NewManagerState()

	effects, err := Reduce(state, SignalEvent("term", 1000), policy)
	if err != nil {
		t.Fatalf("Reduce term: %v", err)
	}
	if len(effects) == 0 || state.Phase().Kind != PhaseShuttingDown {
		t.Fatalf("expected shutting_down after term, got phase=%v effects=%v", state.Phase().Kind, effects)
	}

	effects, err = Reduce(state, TickEvent(1000+FulmenDefaultTermGraceMs), policy)
	if err != nil {
		t.Fatalf("Reduce tick: %v", err)
	}
	foundForceExit := false
	for _, eff := range effects {
		if eff.Kind == EffectForceExitRequested && eff.Code == 143 && eff.Reason == ForceExitGraceExpired {
			foundForceExit = true
		}
	}
	if !foundForceExit {
		t.Fatalf("expected force_exit_requested(143, grace_expired), got %+v", effects)
	}
}

func TestFulmenDefaultPolicyIntDoubleTapForceExits130(t *testing.T) {
	policy, err := FulmenDefaultPolicy()
	if err != nil {
		t.Fatalf("FulmenDefaultPolicy: %v", err)
	}
	state := NewManagerState()

	if _, err := Reduce(state, SignalEvent("int", 1000), policy); err != nil {
		t.Fatalf("Reduce first int: %v", err)
	}
	effects, err := Reduce(state, SignalEvent("int", 2000), policy)
	if err != nil {
		t.Fatalf("Reduce second int: %v", err)
	}
	foundForceExit := false
	for _, eff := range effects {
		if eff.Kind == EffectForceExitRequested && eff.Code == 130 && eff.Reason == ForceExitDoubleTap {
			foundForceExit = true
		}
	}
	if !foundForceExit {
		t.Fatalf("expected force_exit_requested(130, double_tap), got %+v", effects)
	}
}

func TestFulmenDefaultManagerConstructsCleanly(t *testing.T) {
	mgr, err := FulmenDefaultManager()
	if err != nil {
		t.Fatalf("FulmenDefaultManager: %v", err)
	}
	if mgr == nil {
		t.Fatal("expected non-nil manager")
	}
}
