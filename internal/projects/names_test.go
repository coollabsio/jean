package projects

import (
	"slices"
	"strings"
	"testing"
)

func TestGenerateWorkspaceNameFormat(t *testing.T) {
	parts := strings.Split(GenerateWorkspaceName(), "-")
	if len(parts) != 2 || !slices.Contains(workspaceAdjectives, parts[0]) || !slices.Contains(workspaceAnimals, parts[1]) {
		t.Fatalf("got %v", parts)
	}
}

func TestGenerateUniqueWorkspaceNameAvoidsExisting(t *testing.T) {
	existing := []string{"swift-falcon", "calm-eagle"}
	if name := GenerateUniqueWorkspaceName(func(n string) bool { return slices.Contains(existing, n) }); slices.Contains(existing, name) {
		t.Fatalf("got taken name %s", name)
	}
}

func TestGenerateUniqueWorkspaceNameFallsBackToNumericSuffix(t *testing.T) {
	name := GenerateUniqueWorkspaceName(func(string) bool { return true })
	if parts := strings.Split(name, "-"); len(parts) < 3 || !IsGeneratedWorkspaceName(name) {
		t.Fatalf("got %s", name)
	}
}

func TestIdentifiesGeneratedWorkspaceNames(t *testing.T) {
	for name, want := range map[string]bool{
		"fuzzy-tiger": true, "fuzzy-tiger-42": true,
		"issue-42-fix-login": false, "fuzzy-tiger-feature": false, "fuzzy": false,
	} {
		if got := IsGeneratedWorkspaceName(name); got != want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
