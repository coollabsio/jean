package copilot

import (
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
)

func TestEffortLevelMapsJeanLevelsToCopilotLevels(t *testing.T) {
	for in, want := range map[model.EffortLevel]string{
		model.EffortOff: "", model.EffortAdaptive: "", model.EffortMinimal: "low",
		model.EffortMedium: "medium", model.EffortXhigh: "xhigh", model.EffortUltracode: "max",
	} {
		if got := effortLevel(&in); got != want {
			t.Errorf("effortLevel(%s) = %q, want %q", in, got, want)
		}
	}
	if effortLevel(nil) != "" {
		t.Error("nil effort must send none")
	}
}

func TestCopilotModelStripsNamespace(t *testing.T) {
	for in, want := range map[string]string{"copilot/gpt-6.1-terra": "gpt-6.1-terra", "copilot/auto": "auto", "copilot/default": "", "": ""} {
		if got := copilotModel(in); got != want {
			t.Errorf("copilotModel(%q) = %q, want %q", in, got, want)
		}
	}
}
