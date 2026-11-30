package computer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Region names a meaningful area of an app's window.
type Region struct {
	Name       string `json:"name"`
	Role       string `json:"role,omitempty"`
	Identifier string `json:"identifier,omitempty"`
	NameMatch  string `json:"nameMatch,omitempty"`
}

func (r Region) matches(n *Node) bool {
	if r.Identifier != "" {
		return n.Identifier == r.Identifier
	}

	if r.NameMatch != "" {
		if !strings.Contains(strings.ToLower(n.Name), strings.ToLower(r.NameMatch)) {
			return false
		}
	}

	if r.Role != "" && n.Role != r.Role {
		return false
	}

	return r.Role != "" || r.NameMatch != ""
}

// Profile is curated, per-app knowledge that annotates the scene.
type Profile struct {
	App       string            `json:"app"`
	BundleID  string            `json:"bundleId,omitempty"`
	Aliases   []string          `json:"aliases,omitempty"`
	Notes     []string          `json:"notes,omitempty"`
	Shortcuts map[string]string `json:"shortcuts,omitempty"`
	Regions   []Region          `json:"regions,omitempty"`
}

// ProfileSet holds the loaded profiles and resolves them by app name.
type ProfileSet struct {
	profiles []Profile
}

// LoadProfiles reads every *.json file in dirs as Profiles. Earlier directories
// take precedence when several define the same app; a missing directory is not
// an error.
func LoadProfiles(dirs ...string) (*ProfileSet, error) {
	set := &ProfileSet{}
	var problems []error

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}

			problems = append(problems, fmt.Errorf("computer: profiles %s: %w", dir, err))

			continue
		}

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}

			path := filepath.Join(dir, entry.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				problems = append(problems, fmt.Errorf("computer: profile %s: %w", path, err))

				continue
			}

			var profile Profile
			if err := json.Unmarshal(data, &profile); err != nil {
				problems = append(problems, fmt.Errorf("computer: profile %s: %w", path, err))

				continue
			}

			if profile.App == "" {
				profile.App = strings.TrimSuffix(entry.Name(), ".json")
			}

			set.profiles = append(set.profiles, profile)
		}
	}

	return set, errors.Join(problems...)
}

// For returns the profile whose app or alias matches app, ignoring case.
func (s *ProfileSet) For(app string) *Profile {
	if s == nil {
		return nil
	}

	for i := range s.profiles {
		profile := &s.profiles[i]
		if strings.EqualFold(profile.App, app) {
			return profile
		}

		for _, alias := range profile.Aliases {
			if strings.EqualFold(alias, app) {
				return profile
			}
		}
	}

	return nil
}

// annotateScene attaches profile hints and labels matching regions.
func annotateScene(scene *Scene, profile *Profile) {
	scene.Hints = append(scene.Hints, profile.Notes...)

	if len(profile.Shortcuts) > 0 {
		scene.Shortcuts = make(map[string]string, len(profile.Shortcuts))
		for name, key := range profile.Shortcuts {
			scene.Shortcuts[name] = key
		}
	}

	scene.Walk(func(n *Node) {
		for _, region := range profile.Regions {
			if region.matches(n) {
				n.Semantic = region.Name

				return
			}
		}
	})
}
