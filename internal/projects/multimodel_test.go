package projects

import (
	"encoding/json"
	"fmt"
	"testing"
)

func mmTarget(backend, model string) PromptModelTarget {
	return PromptModelTarget{Backend: backend, Model: model}
}

func TestPromptOnModelsValidation(t *testing.T) {
	two := []PromptModelTarget{mmTarget("claude", "opus"), mmTarget("codex", "gpt-5.5")}
	if err := ValidatePromptOnModels("  \n", two, nil); err == nil || err.Error() != "Prompt is empty" {
		t.Fatal(err)
	}
	var seven []PromptModelTarget
	for i := range 7 {
		seven = append(seven, mmTarget("claude", fmt.Sprintf("m%d", i)))
	}
	if err := ValidatePromptOnModels("hi", nil, nil); err == nil || err.Error() != "Pick between 1 and 6 models (got 0)" {
		t.Fatal(err)
	}
	if err := ValidatePromptOnModels("hi", seven[:1], nil); err != nil {
		t.Fatalf("one target (Run on draft composer) is valid: %v", err)
	}
	if ValidatePromptOnModels("hi", seven, nil) == nil || ValidatePromptOnModels("hi", seven[:6], nil) != nil {
		t.Fatal("six is the maximum")
	}
	yolo := "yolo"
	if ValidatePromptOnModels("hi", seven[:2], &yolo) != nil {
		t.Fatal("yolo is valid")
	}
	dup := []PromptModelTarget{mmTarget("claude", "opus"), mmTarget("claude", "opus")}
	if err := ValidatePromptOnModels("hi", dup, nil); err == nil || err.Error() != "Duplicate model: claude:opus" {
		t.Fatal(err)
	}
	if ValidatePromptOnModels("hi", []PromptModelTarget{mmTarget("claude", "opus"), mmTarget("pi", "opus")}, nil) != nil {
		t.Fatal("same model on another backend is fine")
	}
	bad := "supervised"
	if err := ValidatePromptOnModels("hi", two, &bad); err == nil || err.Error() != "Invalid execution mode: supervised" {
		t.Fatal(err)
	}
}

func TestPromptExecutionModeFallsBackToBuild(t *testing.T) {
	plan := "plan"
	if PromptExecutionMode(&plan, "yolo") != "plan" || PromptExecutionMode(nil, "yolo") != "yolo" || PromptExecutionMode(nil, "other") != "build" {
		t.Fatal("wrong mode")
	}
}

func TestPromptModelTargetDecodesCamelCase(t *testing.T) {
	var target PromptModelTarget
	json.Unmarshal([]byte(`{"backend":"codex","model":"gpt","provider":"p","effortLevel":"high"}`), &target)
	if deref(target.EffortLevel) != "high" || deref(target.Provider) != "p" {
		t.Fatalf("%+v", target)
	}
	out, _ := json.Marshal(PromptOnModelsResult{WorktreeIDs: []string{"a"}})
	if string(out) != `{"worktreeIds":["a"]}` {
		t.Fatal(string(out))
	}
}
