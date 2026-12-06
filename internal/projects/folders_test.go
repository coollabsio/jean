package projects

import (
	"encoding/json"
	"reflect"
	"testing"
)

func (h *harness) folder(name string, parentID string) Project {
	h.t.Helper()
	args := map[string]any{"name": name}
	if parentID != "" {
		args["parentId"] = parentID
	}
	var p Project
	json.Unmarshal([]byte(h.mustCall("create_folder", argsJSON(h.t, args))), &p)
	return p
}

func TestCreateFolderNamesAndNesting(t *testing.T) {
	h := newHarness(t)
	a := h.folder("New Folder", "")
	b := h.folder("new folder", "")
	c := h.folder("New Folder", "")
	if !a.IsFolder || a.Name != "New Folder" || b.Name != "new folder (2)" || c.Name != "New Folder (3)" || c.Order != 2 {
		t.Fatalf("%+v %+v %+v", a, b, c)
	}
	if ev := h.takeEvents(); len(ev) != 0 {
		t.Fatalf("Rust create_folder emits nothing: %v", ev)
	}

	l2 := h.folder("L2", a.ID)
	l3 := h.folder("L3", l2.ID)
	if l2.Order != 0 || deref(l3.ParentID) != l2.ID {
		t.Fatalf("%+v %+v", l2, l3)
	}
	for args, want := range map[string]string{
		argsJSON(t, map[string]string{"name": "x", "parentId": l3.ID}): "Maximum folder nesting depth (3) exceeded",
		`{"name":"x","parentId":"nope"}`:                               "Parent folder not found: nope",
	} {
		if _, err := h.call("create_folder", args); err == nil || err.Error() != want {
			t.Fatalf("%s: %v", args, err)
		}
	}
	h.save(&ProjectsData{Projects: append(h.load().Projects, Project{ID: "proj", Name: "p", Path: "/nope"})})
	if _, err := h.call("create_folder", `{"name":"x","parentId":"proj"}`); err == nil || err.Error() != "Cannot create folder inside a project" {
		t.Fatal(err)
	}
}

func TestRenameAndDeleteFolder(t *testing.T) {
	h := newHarness(t)
	a := h.folder("A", "")
	h.folder("B", "")
	if _, err := h.call("rename_folder", argsJSON(t, map[string]string{"folderId": a.ID, "name": "b"})); err == nil || err.Error() != "A folder named 'b' already exists at this level" {
		t.Fatal(err)
	}
	var renamed Project
	json.Unmarshal([]byte(h.mustCall("rename_folder", argsJSON(t, map[string]string{"folderId": a.ID, "name": "a"}))), &renamed)
	if renamed.Name != "a" || h.load().FindProject(a.ID).Name != "a" {
		t.Fatalf("%+v", renamed)
	}
	if _, err := h.call("rename_folder", `{"folderId":"nope","name":"x"}`); err == nil || err.Error() != "Folder not found: nope" {
		t.Fatal(err)
	}

	child := h.folder("child", a.ID)
	if _, err := h.call("delete_folder", argsJSON(t, map[string]string{"folderId": a.ID})); err == nil ||
		err.Error() != "Cannot delete folder: it is not empty. Move or remove all items first." {
		t.Fatal(err)
	}
	h.takeEvents()
	h.mustCall("delete_folder", argsJSON(t, map[string]string{"folderId": child.ID}))
	if h.load().FindProject(child.ID) != nil {
		t.Fatal("not deleted")
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	// A missing folder counts as deleted.
	h.mustCall("delete_folder", `{"folderId":"gone"}`)
}

func TestMoveItemOrdersFoldersFirstAndGuardsDepth(t *testing.T) {
	h := newHarness(t)
	data := &ProjectsData{Projects: []Project{
		{ID: "p1", Name: "p1", Path: "/nope", Order: 0},
		{ID: "f1", Name: "f1", IsFolder: true, Order: 1},
		{ID: "p2", Name: "p2", Path: "/nope", Order: 2},
		{ID: "f2", Name: "f2", IsFolder: true, Order: 3},
	}}
	h.save(data)

	var moved Project
	json.Unmarshal([]byte(h.mustCall("move_item", `{"itemId":"p2","targetIndex":1}`)), &moved)
	order := map[string]uint32{}
	for _, p := range h.load().Projects {
		order[p.ID] = p.Order
	}
	// Siblings sorted folders first: f1, f2, p1; p2 inserted at 1.
	if want := map[string]uint32{"f1": 0, "p2": 1, "f2": 2, "p1": 3}; !reflect.DeepEqual(order, want) || moved.Order != 1 {
		t.Fatalf("order %v moved %+v", order, moved)
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}

	json.Unmarshal([]byte(h.mustCall("move_item", `{"itemId":"p1","newParentId":"f1","targetIndex":99}`)), &moved)
	if deref(moved.ParentID) != "f1" || moved.Order != 0 {
		t.Fatalf("%+v", moved)
	}
	h.mustCall("move_item", `{"itemId":"f2","newParentId":"f1"}`)
	for args, want := range map[string]string{
		`{"itemId":"f1","newParentId":"f2"}`: "Cannot move folder into its own descendant",
		`{"itemId":"f1","newParentId":"f1"}`: "Cannot move folder into itself",
		`{"itemId":"f1","newParentId":"p2"}`: "Cannot move into a project, only into folders",
		`{"itemId":"f1","newParentId":"x"}`:  "Parent not found: x",
		`{"itemId":"nope"}`:                  "Item not found: nope",
	} {
		if _, err := h.call("move_item", args); err == nil || err.Error() != want {
			t.Fatalf("%s: %v", args, err)
		}
	}
}

func TestReorderItemsOnlyTouchesTheLevel(t *testing.T) {
	h := newHarness(t)
	parent := "f"
	h.save(&ProjectsData{Projects: []Project{
		{ID: "f", Name: "f", IsFolder: true, Order: 5},
		{ID: "a", Name: "a", Path: "/nope", Order: 5, ParentID: &parent},
		{ID: "b", Name: "b", Path: "/nope", Order: 6, ParentID: &parent},
	}})
	h.mustCall("reorder_items", `{"itemIds":["b","a","f"],"parentId":"f"}`)
	data := h.load()
	if data.FindProject("b").Order != 0 || data.FindProject("a").Order != 1 || data.FindProject("f").Order != 5 {
		t.Fatalf("%+v", data.Projects)
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
}
