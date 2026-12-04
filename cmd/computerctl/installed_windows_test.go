//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExecutableFromIconStripsQuotesAndIndex(t *testing.T) {
	got := executableFromIcon(`"C:\Program Files\App\App.exe",0`)
	want := `C:\Program Files\App\App.exe`
	if got != want {
		t.Fatalf("executableFromIcon = %q, want %q", got, want)
	}
}

func TestFindExecutableSkipsInstallers(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"unins000.exe", "setup.exe", "app.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got := findExecutable(`"` + dir + `"`)
	want := filepath.Join(dir, "app.exe")
	if got != want {
		t.Fatalf("findExecutable = %q, want %q", got, want)
	}
}

func TestAuxiliaryAppName(t *testing.T) {
	for _, name := range []string{"卸载微信", "Uninstall Tool", "Remove App", "Setup"} {
		if !auxiliaryAppName(name) {
			t.Fatalf("auxiliaryAppName(%q) = false", name)
		}
	}
	if auxiliaryAppName("微信") {
		t.Fatal("auxiliaryAppName(微信) = true")
	}
}
