package tabletop

import (
	"testing"

	"github.com/google/uuid"

	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

func TestSubtreeOrder(t *testing.T) {
	scene := func(name string, parent *uuid.UUID, sort int32) db.DndVttScene {
		return db.DndVttScene{ID: uuid.New(), Name: name, ParentID: parent, SortOrder: sort}
	}
	crypt := scene("Crypt", nil, 0)
	floor2 := scene("Floor 2", &crypt.ID, 1)
	floor1 := scene("Floor 1", &crypt.ID, 0)
	vault := scene("Vault", &floor2.ID, 0)
	altar := scene("Altar", &floor1.ID, 0)
	village := scene("Village", nil, 1)
	got := subtreeOrder(crypt, []db.DndVttScene{village, vault, crypt, floor2, altar, floor1})
	var names []string
	for _, s := range got {
		names = append(names, s.Name)
	}
	want := []string{"Crypt", "Floor 1", "Floor 2", "Altar", "Vault"}
	if len(names) != len(want) {
		t.Fatalf("got %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("got %v, want %v", names, want)
		}
	}
	// parents always come before the scenes inside them
	at := map[uuid.UUID]int{}
	for i, s := range got {
		at[s.ID] = i
		if s.ParentID != nil && s.ID != crypt.ID && at[*s.ParentID] >= i {
			t.Fatalf("%s came before its parent", s.Name)
		}
	}
}

func TestSubtreeOrderEndsOnACycle(t *testing.T) {
	a := db.DndVttScene{ID: uuid.New(), Name: "A"}
	b := db.DndVttScene{ID: uuid.New(), Name: "B", ParentID: &a.ID}
	a.ParentID = &b.ID
	if got := subtreeOrder(a, []db.DndVttScene{a, b}); len(got) != 2 {
		t.Fatalf("got %d scenes, want 2", len(got))
	}
}
