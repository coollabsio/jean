package devin

import (
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
)

func TestMapsJeanExecutionModesToDevinPermissionModes(t *testing.T) {
	for mode, want := range map[string]string{"plan": "plan", "build": "accept-edits", "yolo": "bypass", "": "accept-edits", "supervised": "plan"} {
		if got := permissionMode(mode); got != want {
			t.Errorf("%q: got %q, want %q", mode, got, want)
		}
	}
}

func TestLocalModelVariantUsesAdvertisedFamilyAndSeparateThinking(t *testing.T) {
	config := mustParse(t, `[{"id":"model","category":"model","type":"select","options":[{"value":"swe-2-high"},{"value":"other-medium"}]}]`)
	got, err := localModelSelections(config, "swe-2-medium")
	if err != nil || len(got) != 2 || got[0] != (selection{"model", "swe-2-high"}) || got[1] != (selection{"thought_level", "medium"}) {
		t.Fatalf("variant: %v %v", got, err)
	}
	got, err = localModelSelections(config, "swe-2-high")
	if err != nil || len(got) != 1 || got[0] != (selection{"model", "swe-2-high"}) {
		t.Fatalf("exact: %v %v", got, err)
	}
	if _, err := localModelSelections(config, "missing-medium"); err == nil {
		t.Fatal("accepted an unknown family")
	}
	if _, err := localModelSelections(config, "swe-2-unknown"); err == nil {
		t.Fatal("accepted an unknown level")
	}
}

func TestCloudWithoutModeControlsUsesRemoteDefaults(t *testing.T) {
	empty := mustParse(t, `{"result":{}}`)
	for _, mode := range []string{"plan", "build", "yolo"} {
		if _, _, ok, err := modeRequest(empty, model.DevinCloud, mode); ok || err != nil {
			t.Fatalf("%s: ok %v err %v", mode, ok, err)
		}
	}
	if _, _, _, err := modeRequest(empty, model.DevinLocal, "plan"); err == nil {
		t.Fatal("a local session ran without a mode control")
	}
}

func TestModeNegotiationUsesAdvertisedConfigOrLegacyModes(t *testing.T) {
	config := mustParse(t, `{"result":{"configOptions":[{"id":"permission","category":"mode","type":"select","options":[{"value":"plan"}]}]}}`)
	method, params, ok, err := modeRequest(config, model.DevinCloud, "plan")
	if err != nil || !ok || method != "session/set_config_option" {
		t.Fatalf("config: %q %v %v", method, ok, err)
	}
	assertJSON(t, params, `{"configId":"permission","value":"plan"}`)
	if _, _, _, err := modeRequest(config, model.DevinCloud, "yolo"); err == nil {
		t.Fatal("accepted a mode the selector does not offer")
	}
	legacy := mustParse(t, `{"result":{"modes":{"availableModes":[{"id":"plan"}]}}}`)
	method, params, ok, err = modeRequest(legacy, model.DevinCloud, "plan")
	if err != nil || !ok || method != "session/set_mode" {
		t.Fatalf("legacy: %q %v %v", method, ok, err)
	}
	assertJSON(t, params, `{"modeId":"plan"}`)
	if _, _, _, err := modeRequest(legacy, model.DevinCloud, "build"); err == nil {
		t.Fatal("accepted a legacy mode that is not offered")
	}
}

func TestDevinModelStripsPrefixAndDefault(t *testing.T) {
	for in, want := range map[string]string{"devin/swe-2": "swe-2", "swe-2": "swe-2", "devin/default": "", "default": "", "": "", "devin/": ""} {
		if got := devinModel(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
