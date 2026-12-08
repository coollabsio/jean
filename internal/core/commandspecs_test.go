package core

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

type specBase struct {
	ProjectID string `json:"projectId"`
}

type specArgs struct {
	specBase
	Path     string `json:"path,omitempty"`
	Skipped  string `json:"-"`
	Untagged string
}

func init() {
	Command("test_spec_typed", func(context.Context, *Runtime, specArgs) (any, error) { return nil, nil })
	Register("test_spec_raw", func(context.Context, *Runtime, json.RawMessage) (any, error) { return nil, nil })
}

func TestCommandSpecsReportArgumentKeys(t *testing.T) {
	specs := CommandSpecs()
	want := map[string]CommandSpec{
		"test_spec_typed": {Args: []string{"Untagged", "path", "projectId"}},
		"test_spec_raw":   {Args: nil},
		"test_echo":       {Args: []string{"name", "worktreeId"}},
		"test_local_only": {Local: true, Args: []string{}},
	}
	for name, w := range want {
		if got := specs[name]; !reflect.DeepEqual(got, w) {
			t.Errorf("%s: got %+v, want %+v", name, got, w)
		}
	}
}
