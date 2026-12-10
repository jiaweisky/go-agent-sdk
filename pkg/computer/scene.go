package computer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Rect is an element's frame in global screen coordinates.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Node is one element of a window's accessibility tree.
type Node struct {
	ID         string   `json:"id"`
	Role       string   `json:"role,omitempty"`
	Name       string   `json:"name,omitempty"`
	Identifier string   `json:"identifier,omitempty"`
	Semantic   string   `json:"semantic,omitempty"`
	Value      string   `json:"value,omitempty"`
	Bounds     Rect     `json:"bounds"`
	States     []string `json:"states,omitempty"`
	Actions    []string `json:"actions,omitempty"`
	Children   []Node   `json:"children,omitempty"`
}

// Scene is the agent-facing description of the frontmost window.
type Scene struct {
	App         string            `json:"app"`
	BundleID    string            `json:"bundleId,omitempty"`
	Window      string            `json:"window,omitempty"`
	URL         string            `json:"url,omitempty"`
	InputMode   string            `json:"inputMode"`
	Fingerprint string            `json:"fingerprint,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
	Hints       []string          `json:"hints,omitempty"`
	Shortcuts   map[string]string `json:"shortcuts,omitempty"`
	Nodes       []Node            `json:"nodes"`
}

const (
	InputAX     = "ax"
	InputVision = "vision"
	InputHybrid = "hybrid"
)

// Walk visits every node depth-first, parents before children.
func (s *Scene) Walk(fn func(*Node)) {
	for i := range s.Nodes {
		walkNode(&s.Nodes[i], fn)
	}
}

func walkNode(n *Node, fn func(*Node)) {
	fn(n)

	for i := range n.Children {
		walkNode(&n.Children[i], fn)
	}
}

func reverseChildren(node *Node) {
	for i, j := 0, len(node.Children)-1; i < j; i, j = i+1, j-1 {
		node.Children[i], node.Children[j] = node.Children[j], node.Children[i]
	}

	for i := range node.Children {
		reverseChildren(&node.Children[i])
	}
}

// Count returns the number of nodes in the scene.
func (s *Scene) Count() int {
	count := 0
	s.Walk(func(*Node) { count++ })

	return count
}

// Find returns the nodes whose role, name or value contain query, ignoring case.
func (s *Scene) Find(query string) []*Node {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}

	var out []*Node
	s.Walk(func(n *Node) {
		if nodeMatches(n, q) {
			out = append(out, n)
		}
	})

	return out
}

func nodeMatches(n *Node, q string) bool {
	return strings.Contains(strings.ToLower(n.Role), q) ||
		strings.Contains(strings.ToLower(n.Name), q) ||
		strings.Contains(strings.ToLower(n.Value), q) ||
		strings.Contains(strings.ToLower(n.Semantic), q)
}

// Compact prunes unnamed, actionless leaves and caps the total node count at
// max, so a large tree stays within the model's context budget.
func (s *Scene) Compact(max int) {
	if max <= 0 {
		max = 200
	}

	kept := make([]Node, 0, len(s.Nodes))
	for _, n := range s.Nodes {
		if compacted, ok := compactNode(n); ok {
			kept = append(kept, compacted)
		}
	}

	if countNodes(kept) > max {
		budget := max
		kept = truncateNodes(kept, &budget)
		s.Truncated = true
	}

	s.Nodes = kept
}

func compactNode(n Node) (Node, bool) {
	children := make([]Node, 0, len(n.Children))
	for _, child := range n.Children {
		if compacted, ok := compactNode(child); ok {
			children = append(children, compacted)
		}
	}

	n.Children = children
	if len(children) > 0 || n.Name != "" || n.Value != "" || n.Identifier != "" ||
		n.Semantic != "" || len(n.Actions) > 0 {
		return n, true
	}

	return n, false
}

func countNodes(nodes []Node) int {
	count := 0
	for _, n := range nodes {
		count += 1 + countNodes(n.Children)
	}

	return count
}

func truncateNodes(nodes []Node, budget *int) []Node {
	out := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		if *budget <= 0 {
			break
		}

		*budget = *budget - 1
		n.Children = truncateNodes(n.Children, budget)
		out = append(out, n)
	}

	return out
}

// Fingerprint hashes the tree's roles and names, so a changed window can be
// told apart from a re-rendered one.
func (s *Scene) computeFingerprint() string {
	h := sha256.New()
	s.Walk(func(n *Node) {
		fmt.Fprintf(h, "%s|%s|%s|%s|", n.Role, n.Name, n.Value, n.Identifier)
	})

	return hex.EncodeToString(h.Sum(nil))[:16]
}

// InputMode classifies how much of the window the accessibility tree describes.
func (s *Scene) detectInputMode() string {
	total, interactive := 0, 0
	s.Walk(func(n *Node) {
		total++
		if len(n.Actions) > 0 || interactiveRole(n.Role) {
			interactive++
		}
	})

	switch {
	case total == 0 || interactive == 0:
		return InputVision
	case interactive*3 < total:
		return InputHybrid
	default:
		return InputAX
	}
}

func interactiveRole(role string) bool {
	switch role {
	case "AXButton", "AXTextField", "AXTextArea", "AXCheckBox", "AXRadioButton",
		"AXPopUpButton", "AXMenuButton", "AXSlider", "AXComboBox", "AXLink",
		"AXMenuItem", "AXRow", "AXCell", "AXTab":
		return true
	default:
		return false
	}
}

func keepValue(role string) bool {
	switch role {
	case "AXTextField", "AXTextArea", "AXComboBox", "AXStaticText",
		"AXCheckBox", "AXRadioButton", "AXSlider", "AXMenuItem":
		return true
	default:
		return false
	}
}

func selectableRole(role string) bool {
	switch role {
	case "AXRow", "AXCell", "AXTab", "AXMenuItem", "AXListItem":
		return true
	default:
		return false
	}
}

// GraphLabel is a value-free identifier stored in the interaction graph. Values
// are omitted so field contents never reach disk.
func (n *Node) GraphLabel() string {
	return LocatorFromNode(n).GraphLabel()
}

// Label is a short human-readable identifier used in diffs. Including the value
// makes setValue changes visible even when the element also has a name.
func (n *Node) Label() string {
	switch {
	case n.Name != "" && n.Value != "":
		return n.Role + ":" + n.Name + "=" + n.Value
	case n.Name != "":
		return n.Role + ":" + n.Name
	case n.Value != "":
		return n.Role + ":" + n.Value
	default:
		return n.Role
	}
}
