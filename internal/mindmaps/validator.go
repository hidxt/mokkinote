package mindmaps

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MaxTreeJSONBytes = 2 << 20 // 2 MiB
	MaxTreeDepth     = 32      // TC-SEC-06-MINDMAP-DEPTH
	MaxTreeNodes     = 2000
	MaxNodeTextRunes = 1000
	MaxNodeNoteRunes = 10000
)

var (
	ErrPayloadTooLarge = errors.New("mindmap tree exceeds 2 MiB limit")
	ErrInvalidTree     = errors.New("invalid mindmap tree")

	safeColorPattern = regexp.MustCompile(`^(#[0-9a-fA-F]{3,8}|var\(--[a-zA-Z0-9-]+\))$`)
	safeIconPattern  = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,64}$`)
)

// NodeStyle holds strictly whitelisted presentation attributes for a mindmap node.
type NodeStyle struct {
	Fill      string `json:"fill,omitempty"`
	Stroke    string `json:"stroke,omitempty"`
	TextColor string `json:"textColor,omitempty"`
	Shape     string `json:"shape,omitempty"`
	Icon      string `json:"icon,omitempty"`
}

// NodeV1 is a node in the authoritative MindmapDocumentV1 hierarchical tree.
type NodeV1 struct {
	NodeID        string     `json:"nodeId"`
	Text          string     `json:"text"`
	Note          string     `json:"note,omitempty"`
	Collapsed     bool       `json:"collapsed"`
	Style         *NodeStyle `json:"style,omitempty"`
	LinkedNoteIDs []string   `json:"linkedNoteIds"`
	Children      []*NodeV1  `json:"children"`
}

// NodeLinkPair binds a mindmap node to a note ID.
type NodeLinkPair struct {
	NodeID string
	NoteID string
}

// ValidatedTree contains sanitized JSON bytes, node count, flattened search text, and note links.
type ValidatedTree struct {
	TreeJSON   string
	NodeCount  int
	SearchText string
	NoteLinks  []NodeLinkPair
}

// ValidateLayout checks layoutMode against the frozen whitelist.
func ValidateLayout(layout string) (string, error) {
	l := strings.TrimSpace(layout)
	if l == "" {
		return "mindmap_balanced", nil
	}
	switch l {
	case "mindmap_balanced", "logic_right", "logic_left", "org_down":
		return l, nil
	default:
		return "", fmt.Errorf("%w: unsupported layout %q", ErrInvalidTree, layout)
	}
}

// ValidateTree enforces tree acyclicity (unique nodeId), depth <= 32, nodes <= 2000,
// byte size <= 2 MiB, and strict style whitelisting.
func ValidateTree(root *NodeV1) (*ValidatedTree, error) {
	if root == nil {
		return nil, fmt.Errorf("%w: root node is required", ErrInvalidTree)
	}

	seenIDs := make(map[string]struct{}, 64)
	var searchParts []string
	var links []NodeLinkPair
	linkDedup := make(map[string]struct{})
	nodeCount := 0

	var walk func(n *NodeV1, depth int) error
	walk = func(n *NodeV1, depth int) error {
		if n == nil {
			return fmt.Errorf("%w: nil child node", ErrInvalidTree)
		}
		if depth > MaxTreeDepth {
			return fmt.Errorf("%w: tree depth exceeds maximum of %d", ErrInvalidTree, MaxTreeDepth)
		}
		nodeCount++
		if nodeCount > MaxTreeNodes {
			return fmt.Errorf("%w: node count exceeds maximum of %d", ErrInvalidTree, MaxTreeNodes)
		}

		id := strings.TrimSpace(n.NodeID)
		if id == "" || len(id) > 128 {
			return fmt.Errorf("%w: nodeId must be 1..128 chars", ErrInvalidTree)
		}
		if _, dup := seenIDs[id]; dup {
			return fmt.Errorf("%w: duplicate nodeId %q (cycle or DAG rejected)", ErrInvalidTree, id)
		}
		seenIDs[id] = struct{}{}
		n.NodeID = id

		if utf8.RuneCountInString(n.Text) > MaxNodeTextRunes {
			return fmt.Errorf("%w: node text exceeds %d characters", ErrInvalidTree, MaxNodeTextRunes)
		}
		if utf8.RuneCountInString(n.Note) > MaxNodeNoteRunes {
			return fmt.Errorf("%w: node note exceeds %d characters", ErrInvalidTree, MaxNodeNoteRunes)
		}

		if n.Style != nil {
			if err := validateNodeStyle(n.Style); err != nil {
				return err
			}
		}

		if n.LinkedNoteIDs == nil {
			n.LinkedNoteIDs = []string{}
		}
		cleanLinked := make([]string, 0, len(n.LinkedNoteIDs))
		for _, nid := range n.LinkedNoteIDs {
			nid = strings.TrimSpace(nid)
			if nid == "" {
				continue
			}
			key := id + "|" + nid
			if _, exists := linkDedup[key]; !exists {
				linkDedup[key] = struct{}{}
				links = append(links, NodeLinkPair{NodeID: id, NoteID: nid})
				cleanLinked = append(cleanLinked, nid)
			}
		}
		n.LinkedNoteIDs = cleanLinked

		if strings.TrimSpace(n.Text) != "" {
			searchParts = append(searchParts, strings.TrimSpace(n.Text))
		}
		if strings.TrimSpace(n.Note) != "" {
			searchParts = append(searchParts, strings.TrimSpace(n.Note))
		}

		if n.Children == nil {
			n.Children = []*NodeV1{}
		}
		for _, child := range n.Children {
			if err := walk(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	if err := walk(root, 1); err != nil {
		return nil, err
	}

	raw, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal tree: %v", ErrInvalidTree, err)
	}
	if len(raw) > MaxTreeJSONBytes {
		return nil, ErrPayloadTooLarge
	}

	return &ValidatedTree{
		TreeJSON:   string(raw),
		NodeCount:  nodeCount,
		SearchText: strings.Join(searchParts, "\n"),
		NoteLinks:  links,
	}, nil
}

func validateNodeStyle(st *NodeStyle) error {
	if st.Shape != "" {
		switch st.Shape {
		case "rounded", "pill", "underline", "rect":
		default:
			return fmt.Errorf("%w: invalid style.shape %q", ErrInvalidTree, st.Shape)
		}
	}
	for name, val := range map[string]string{
		"fill":      st.Fill,
		"stroke":    st.Stroke,
		"textColor": st.TextColor,
	} {
		if val != "" && !safeColorPattern.MatchString(val) {
			return fmt.Errorf("%w: invalid style.%s color %q", ErrInvalidTree, name, val)
		}
	}
	if st.Icon != "" && !safeIconPattern.MatchString(st.Icon) {
		return fmt.Errorf("%w: invalid style.icon %q", ErrInvalidTree, st.Icon)
	}
	return nil
}

// RenderMarkdownOutline converts a MindmapNodeV1 tree into a clean indented Markdown list.
func RenderMarkdownOutline(title string, root *NodeV1) string {
	var b strings.Builder
	if strings.TrimSpace(title) != "" {
		b.WriteString("# ")
		b.WriteString(strings.TrimSpace(title))
		b.WriteString("\n\n")
	}
	var writeNode func(n *NodeV1, depth int)
	writeNode = func(n *NodeV1, depth int) {
		if n == nil {
			return
		}
		b.WriteString(strings.Repeat("  ", depth))
		b.WriteString("- ")
		b.WriteString(strings.ReplaceAll(n.Text, "\n", " "))
		b.WriteByte('\n')
		for _, child := range n.Children {
			writeNode(child, depth+1)
		}
	}
	writeNode(root, 0)
	return b.String()
}
