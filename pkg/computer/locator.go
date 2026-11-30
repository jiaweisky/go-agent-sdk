package computer

import "strings"

// Locator is a durable, re-resolvable element description stored in the
// interaction graph. Unlike a Node ID it survives re-observation.
type Locator struct {
	Identifier string `json:"identifier,omitempty"`
	Role       string `json:"role,omitempty"`
	Name       string `json:"name,omitempty"`
}

// GraphLabel is a value-free label for the interaction graph.
func (l Locator) GraphLabel() string {
	switch {
	case l.Name != "":
		return l.Role + ":" + l.Name
	case l.Identifier != "":
		return l.Role + "#" + l.Identifier
	default:
		return l.Role
	}
}

// LocatorFromNode captures the strongest locator a node offers.
func LocatorFromNode(n *Node) Locator {
	return Locator{Identifier: n.Identifier, Role: n.Role, Name: n.Name}
}

// Resolve finds the node matching the locator, trying the stable identifier
// first and then the exact or case-insensitive role+name. A locator that names
// an element never falls back to a bare role match, so a renamed control fails
// instead of resolving to a different one.
func (l Locator) Resolve(scene *Scene) (*Node, bool) {
	if scene == nil {
		return nil, false
	}

	if l.Identifier != "" {
		if node := findNode(scene, func(n *Node) bool { return n.Identifier == l.Identifier }); node != nil {
			return node, true
		}
	}

	if l.Role != "" && l.Name != "" {
		if node := findNode(scene, func(n *Node) bool {
			return n.Role == l.Role && n.Name == l.Name
		}); node != nil {
			return node, true
		}

		if node := findNode(scene, func(n *Node) bool {
			return n.Role == l.Role && strings.EqualFold(n.Name, l.Name)
		}); node != nil {
			return node, true
		}

		return nil, false
	}

	if l.Identifier == "" && l.Name == "" && l.Role != "" {
		if node := findNode(scene, func(n *Node) bool { return n.Role == l.Role }); node != nil {
			return node, true
		}
	}

	return nil, false
}

func findNode(scene *Scene, match func(*Node) bool) *Node {
	var found *Node
	scene.Walk(func(n *Node) {
		if found == nil && match(n) {
			found = n
		}
	})

	return found
}
