package bot

import (
	"os"
	"reflect"
	"testing"
)

func TestGroupStore(t *testing.T) {
	root := t.TempDir()
	s, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Create(CreateInput{Name: "Group", Starters: []Starter{{Name: "Peer"}, {Name: "peer"}}})
	if err != ErrNameExists || len(s.List()) != 0 {
		t.Fatal("duplicate template was published", err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal("partial homes", files, err)
	}
	g, err := s.Create(CreateInput{Name: "Group", Starters: []Starter{{Name: "Peer"}, {Name: "Editor"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err = NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	b, ok := s.Get(g.ID)
	if !ok || !reflect.DeepEqual(b.Members, g.Members) || len(b.Members) != 2 {
		t.Fatal(b)
	}
	if _, err = s.Create(CreateInput{Name: "Nested", Members: []string{g.ID}}); err == nil {
		t.Fatal("nested group")
	}
	paused := true
	if _, err = s.Update(UpdateInput{ID: b.Members[0], Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	roles := EligibleRoles(s.List(), g.HomePath)
	if len(roles) != 1 || roles[0].Name != "Editor" {
		t.Fatal(roles)
	}
	if err = s.Delete(roles[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Create(CreateInput{Name: "Editor"}); err != nil {
		t.Fatal(err)
	}
	if len(EligibleRoles(s.List(), g.HomePath)) != 0 {
		t.Fatal("replacement joined by name")
	}
}

func TestMentioned(t *testing.T) {
	views := []View{{ID: "1", Name: "Code"}, {ID: "2", Name: "Code Reviewer"}, {ID: "3", Name: "编辑", Paused: true}}
	got := Mentioned(views, "mail@Code @Code Reviewer @编辑，@编辑 @Coder")
	if !reflect.DeepEqual(got, []string{"2", "3"}) {
		t.Fatal(got)
	}
}
