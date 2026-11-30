package computer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadProfiles(t *testing.T) {
	dir := t.TempDir()
	content := `{
		"app": "Fixture",
		"aliases": ["Computer Fixture"],
		"notes": ["a note"],
		"regions": [{"name": "save", "role": "AXButton", "nameMatch": "Save"}]
	}`
	if err := os.WriteFile(filepath.Join(dir, "fixture.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	set, err := LoadProfiles(dir)
	if err != nil {
		t.Fatalf("LoadProfiles: %v", err)
	}

	if profile := set.For("computer fixture"); profile == nil || profile.App != "Fixture" {
		t.Fatalf("alias did not resolve: %+v", profile)
	}

	if profile := set.For("missing"); profile != nil {
		t.Fatalf("unexpected profile: %+v", profile)
	}
}

func TestProfileAnnotatesScene(t *testing.T) {
	set := &ProfileSet{profiles: []Profile{{
		App:   "Fake",
		Notes: []string{"hint"},
		Regions: []Region{
			{Name: "primary-action", Role: "AXButton", NameMatch: "Save"},
		},
	}}}

	controller, err := New(Options{Backend: newFakeBackend(), Profiles: set})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	scene, err := controller.Observe(context.Background())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if len(scene.Hints) != 1 || scene.Hints[0] != "hint" {
		t.Fatalf("hints = %v", scene.Hints)
	}

	if matches := scene.Find("primary"); len(matches) != 1 || matches[0].Name != "Save" {
		t.Fatalf("semantic find = %+v", matches)
	}

	if profile := controller.Profile(""); profile == nil || profile.App != "Fake" {
		t.Fatalf("Profile = %+v", profile)
	}
}

func TestCompactKeepsSemanticNodes(t *testing.T) {
	scene := &Scene{Nodes: []Node{{ID: "n1", Role: "AXGroup", Semantic: "region"}}}
	scene.Compact(50)

	if scene.Count() != 1 {
		t.Fatalf("Count = %d, want the semantic node kept", scene.Count())
	}
}

func TestLoadProfilesPrecedence(t *testing.T) {
	project := t.TempDir()
	example := t.TempDir()

	if err := os.WriteFile(filepath.Join(project, "app.json"),
		[]byte(`{"app":"X","notes":["project"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(example, "app.json"),
		[]byte(`{"app":"X","notes":["example"]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	set, err := LoadProfiles(project, example, filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatalf("LoadProfiles: %v", err)
	}

	profile := set.For("X")
	if profile == nil || len(profile.Notes) == 0 || profile.Notes[0] != "project" {
		t.Fatalf("profile = %+v, want the project profile", profile)
	}
}

func TestLoadProfilesSkipsMalformed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "good.json"), []byte(`{"app":"Good"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	set, err := LoadProfiles(dir)
	if err == nil {
		t.Fatal("LoadProfiles did not report the malformed profile")
	}
	if set.For("Good") == nil {
		t.Fatal("valid profile was dropped with the malformed one")
	}
}
