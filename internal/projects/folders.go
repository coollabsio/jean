package projects

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"

	"github.com/coollabsio/jean/internal/core"
)

// "Folder Management" dispatch arms, with the bodies from
// jean-core/src/projects/commands.rs. A folder is a Project with IsFolder set.

func init() {
	core.CommandRequired("create_folder", []string{"name"}, createFolder)
	core.CommandRequired("rename_folder", []string{"folder_id", "name"}, renameFolder)
	core.CommandRequired("delete_folder", []string{"folder_id"}, deleteFolder)
	core.CommandRequired("move_item", []string{"item_id"}, moveItem)
	core.CommandRequired("reorder_items", []string{"item_ids"}, reorderItems)
}

type fldCreateArgs struct {
	Name     string  `json:"name"`
	ParentID *string `json:"parentId"`
}

func createFolder(_ context.Context, rt *core.Runtime, a fldCreateArgs) (*Project, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	parentID := deref(a.ParentID)
	if a.ParentID != nil {
		parent := data.FindProject(parentID)
		if parent == nil {
			return nil, fmt.Errorf("Parent folder not found: %s", parentID)
		}
		if !parent.IsFolder {
			return nil, errors.New("Cannot create folder inside a project")
		}
		if data.NestingLevel(parentID) >= 2 {
			return nil, errors.New("Maximum folder nesting depth (3) exceeded")
		}
	}

	// "New Folder" taken → "New Folder (2)", "New Folder (3)", ...
	name := a.Name
	for counter := 2; data.FolderNameExists(name, parentID, ""); counter++ {
		name = fmt.Sprintf("%s (%d)", a.Name, counter)
	}

	folder := Project{
		ID:       core.NewUUID(),
		Name:     name,
		AddedAt:  core.NowSecs(),
		Order:    data.NextOrder(parentID),
		ParentID: a.ParentID,
		IsFolder: true,
	}
	data.AddProject(folder)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	return &folder, nil
}

type fldRenameArgs struct {
	FolderID string `json:"folderId"`
	Name     string `json:"name"`
}

func renameFolder(_ context.Context, rt *core.Runtime, a fldRenameArgs) (*Project, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	folder := data.FindProject(a.FolderID)
	if folder == nil {
		return nil, fmt.Errorf("Folder not found: %s", a.FolderID)
	}
	if !folder.IsFolder {
		return nil, errors.New("Cannot rename: not a folder")
	}
	if data.FolderNameExists(a.Name, deref(folder.ParentID), a.FolderID) {
		return nil, fmt.Errorf("A folder named '%s' already exists at this level", a.Name)
	}
	folder.Name = a.Name
	updated := *folder
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	return &updated, nil
}

type fldFolderIDArgs struct {
	FolderID string `json:"folderId"`
}

func deleteFolder(_ context.Context, rt *core.Runtime, a fldFolderIDArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	folder := data.FindProject(a.FolderID)
	// Already gone: treat as deleted so stale entries can always be removed.
	if folder == nil {
		log.Printf("Folder not found, treating as already deleted: %s", a.FolderID)
		return nil, nil
	}
	if !folder.IsFolder {
		return nil, errors.New("Cannot delete: not a folder")
	}
	if !data.FolderIsEmpty(a.FolderID) {
		return nil, errors.New("Cannot delete folder: it is not empty. Move or remove all items first.")
	}
	data.RemoveProject(a.FolderID)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

type fldMoveArgs struct {
	ItemID      string  `json:"itemId"`
	NewParentID *string `json:"newParentId"`
	TargetIndex *uint32 `json:"targetIndex"`
}

func moveItem(_ context.Context, rt *core.Runtime, a fldMoveArgs) (*Project, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	newParentID := deref(a.NewParentID)
	if a.NewParentID != nil {
		parent := data.FindProject(newParentID)
		if parent == nil {
			return nil, fmt.Errorf("Parent not found: %s", newParentID)
		}
		if !parent.IsFolder {
			return nil, errors.New("Cannot move into a project, only into folders")
		}
	}
	if data.WouldExceedMaxDepth(a.ItemID, newParentID) {
		return nil, errors.New("Move would exceed maximum nesting depth (3)")
	}
	if a.NewParentID != nil {
		if a.ItemID == newParentID {
			return nil, errors.New("Cannot move folder into itself")
		}
		if data.IsDescendantOf(newParentID, a.ItemID) {
			return nil, errors.New("Cannot move folder into its own descendant")
		}
	}
	item := data.FindProject(a.ItemID)
	if item == nil {
		return nil, fmt.Errorf("Item not found: %s", a.ItemID)
	}

	// Siblings at the target level, folders first, then by order.
	var siblings []Project
	for _, p := range data.Children(newParentID) {
		if p.ID != a.ItemID {
			siblings = append(siblings, *p)
		}
	}
	sort.SliceStable(siblings, func(i, j int) bool {
		if siblings[i].IsFolder != siblings[j].IsFolder {
			return siblings[i].IsFolder
		}
		return siblings[i].Order < siblings[j].Order
	})
	insertAt := len(siblings)
	if a.TargetIndex != nil {
		insertAt = min(int(*a.TargetIndex), len(siblings))
	}

	item.ParentID = a.NewParentID
	ids := make([]string, 0, len(siblings)+1)
	for _, s := range siblings {
		ids = append(ids, s.ID)
	}
	ids = slices.Insert(ids, insertAt, a.ItemID)
	for order, id := range ids {
		if p := data.FindProject(id); p != nil {
			p.Order = uint32(order)
		}
	}
	updated := *data.FindProject(a.ItemID)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return &updated, nil
}

type fldReorderArgs struct {
	ItemIDs  []string `json:"itemIds"`
	ParentID *string  `json:"parentId"`
}

func reorderItems(_ context.Context, rt *core.Runtime, a fldReorderArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	for index, id := range a.ItemIDs {
		// Only items at this parent level move.
		if p := data.FindProject(id); p != nil && fldSameOption(p.ParentID, a.ParentID) {
			p.Order = uint32(index)
		}
	}
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

// fldSameOption is Rust's Option<String> equality.
func fldSameOption(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
