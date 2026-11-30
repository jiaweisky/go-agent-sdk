package computer

import "testing"

func TestSceneCompactPrunesEmptyLeaves(t *testing.T) {
	scene := &Scene{Nodes: []Node{{
		ID: "n1", Role: "AXWindow", Name: "Main",
		Children: []Node{
			{ID: "n2", Role: "AXGroup"},
			{ID: "n3", Role: "AXButton", Name: "Save", Actions: []string{"AXPress"}},
		},
	}}}
	scene.Compact(50)
	if got := scene.Count(); got != 2 {
		t.Fatalf("Count() = %d, want 2", got)
	}
	if len(scene.Nodes[0].Children) != 1 || scene.Nodes[0].Children[0].Name != "Save" {
		t.Fatalf("unexpected children: %+v", scene.Nodes[0].Children)
	}
}

func TestSceneCompactKeepsIdentifierOnly(t *testing.T) {
	scene := &Scene{Nodes: []Node{{ID: "n1", Role: "AXTextField", Identifier: "nameField"}}}
	scene.Compact(50)

	if scene.Count() != 1 {
		t.Fatalf("Count = %d, want the identifier-only node kept", scene.Count())
	}
}

func TestSceneCompactCapsNodes(t *testing.T) {
	children := make([]Node, 0, 20)
	for i := 0; i < 20; i++ {
		children = append(children, Node{ID: "c", Role: "AXButton", Name: "b"})
	}
	scene := &Scene{Nodes: []Node{{ID: "root", Role: "AXWindow", Name: "W", Children: children}}}
	scene.Compact(5)
	if got := scene.Count(); got > 5 {
		t.Fatalf("Count() = %d, want <= 5", got)
	}
	if !scene.Truncated {
		t.Fatal("Truncated = false, want true")
	}
}

func TestSceneFind(t *testing.T) {
	scene := &Scene{Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Mail", Children: []Node{
			{ID: "n2", Role: "AXButton", Name: "Send"},
			{ID: "n3", Role: "AXTextField", Value: "draft"},
		}},
	}}
	if got := scene.Find("send"); len(got) != 1 || got[0].ID != "n2" {
		t.Fatalf("Find(send) = %+v", got)
	}
	if got := scene.Find("axtext"); len(got) != 1 || got[0].ID != "n3" {
		t.Fatalf("Find(axtext) = %+v", got)
	}
	if got := scene.Find(""); got != nil {
		t.Fatalf("Find(\"\") = %+v, want nil", got)
	}
}

func TestSceneInputMode(t *testing.T) {
	ax := &Scene{Nodes: []Node{{Role: "AXButton"}, {Role: "AXTextField"}, {Role: "AXButton"}}}
	if got := ax.detectInputMode(); got != InputAX {
		t.Fatalf("input mode = %q, want %q", got, InputAX)
	}
	vision := &Scene{Nodes: []Node{{Role: "AXGroup"}, {Role: "AXGroup"}}}
	if got := vision.detectInputMode(); got != InputVision {
		t.Fatalf("input mode = %q, want %q", got, InputVision)
	}
	hybrid := &Scene{Nodes: []Node{{Role: "AXButton"}, {Role: "AXGroup"}, {Role: "AXGroup"}, {Role: "AXGroup"}}}
	if got := hybrid.detectInputMode(); got != InputHybrid {
		t.Fatalf("input mode = %q, want %q", got, InputHybrid)
	}
}

func TestSceneFingerprintStable(t *testing.T) {
	scene := &Scene{Nodes: []Node{{Role: "AXButton", Name: "Save"}}}
	first := scene.computeFingerprint()
	if second := scene.computeFingerprint(); first != second {
		t.Fatalf("fingerprint changed: %q != %q", first, second)
	}
	scene.Nodes[0].Name = "Delete"
	if changed := scene.computeFingerprint(); changed == first {
		t.Fatal("fingerprint did not change after rename")
	}

	valueScene := &Scene{Nodes: []Node{{Role: "AXTextField", Name: "Name", Value: "old"}}}
	beforeValue := valueScene.computeFingerprint()
	valueScene.Nodes[0].Value = "new"
	if valueScene.computeFingerprint() == beforeValue {
		t.Fatal("fingerprint did not change after value update")
	}
}
