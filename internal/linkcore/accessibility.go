package linkcore

import (
	"context"
	"math"
	"time"

	dtx "github.com/danielpaulus/go-ios/ios/dtx_codec"
)

// Index and Parent are one-based and local to this reading. Object IDs,
// process IDs and field values never cross the owner socket.
type ControlNode struct {
	Index      int        `json:"index"`
	Parent     int        `json:"parent,omitempty"`
	Role       string     `json:"role"`
	Label      string     `json:"label,omitempty"`
	Identifier string     `json:"identifier,omitempty"`
	Bounds     [4]float64 `json:"bounds"`
	Disabled   bool       `json:"disabled,omitempty"`
	Secure     bool       `json:"secure,omitempty"`
	Focused    bool       `json:"focused,omitempty"`
	Selected   bool       `json:"selected,omitempty"`
}

type ControlTree struct {
	Received time.Time     `json:"received_at"`
	Width    float64       `json:"width"`
	Height   float64       `json:"height"`
	Nodes    []ControlNode `json:"nodes"`
}

func controlRole(traits uint64) string {
	switch {
	case traits&(1<<24) != 0:
		return "secure"
	case traits&(1<<10) != 0:
		return "search"
	case traits&(1<<18) != 0:
		return "field"
	case traits&(1<<53) != 0:
		return "switch"
	case traits&(1<<5) != 0:
		return "key"
	case traits&(1<<28) != 0:
		return "tab"
	case traits&(1<<12) != 0:
		return "adjustable"
	case traits&2 != 0:
		return "link"
	case traits&1 != 0:
		return "button"
	case traits&(1<<16) != 0:
		return "header"
	case traits&4 != 0:
		return "image"
	case traits&(1<<6) != 0:
		return "text"
	}
	return "group"
}

type accessibilityInbox chan []byte

func (inbox accessibilityInbox) Dispatch(m dtx.Message) {
	if len(m.Payload) == 0 || m.Payload[0] != "processDataFromRemoteDevice:" {
		return
	}
	args := m.Auxiliary.GetArguments()
	if len(args) == 0 {
		return
	}
	data, ok := args[0].([]byte)
	if !ok || len(data) > maxAXBytes {
		return
	}
	select {
	case inbox <- data:
	default:
	}
}

func (s *Session) Tree(ctx context.Context) (*ControlTree, error) {
	device, err := s.captureDevice(ctx)
	if err != nil {
		return nil, err
	}
	var reader inspector
	defer reader.close()
	return reader.read(ctx, device)
}

const (
	elementKey    = "UIAccessibilitySnapshotKeyElement"
	attributesKey = "UIAccessibilitySnapshotKeyAttributes"
	childrenKey   = "UIAccessibilitySnapshotKeyChildren"
	countKey      = "UIAccessibilitySnapshotKeyChildrenCount"
)

func (a axArchive) numericFields(v any) map[uint64]any {
	keys := a.array(a.field(v, "NS.keys"))
	values := a.array(a.field(v, "NS.objects"))
	if len(keys) != len(values) || len(keys) > 128 {
		return nil
	}
	m := make(map[uint64]any, len(keys))
	for i, k := range keys {
		m[a.number(k)] = a.value(values[i])
	}
	return m
}

func (a axArchive) firstResponder(root any, expected axKey) (axToken, error) {
	if expected.pid == 0 || a.key(a.field(root, elementKey)) != expected {
		return axToken{}, coded("tree_root_changed", "foreground root unavailable", nil)
	}
	fields := a.field(root, attributesKey)
	keys, values := a.array(a.field(fields, "NS.keys")), a.array(a.field(fields, "NS.objects"))
	var editor axToken
	if len(keys) == len(values) && len(keys) <= 128 {
		for i, key := range keys {
			if a.number(key) != 3002 {
				continue
			}
			if editor.pid != 0 {
				return axToken{}, coded("field_changed", "conflicting first responders", nil)
			}
			editor = a.token(a.field(values[i], elementKey))
			if editor.pid != expected.pid || editor.id == 0 || editor.app || editor.axKey == expected {
				return axToken{}, coded("field_unavailable", "no current application editor", nil)
			}
		}
	}
	if editor.pid == 0 {
		return axToken{}, coded("field_unavailable", "no current application editor", nil)
	}
	return editor, nil
}

func (a axArchive) editorPoint(view any, editor axKey, w, h float64) ([2]float64, error) {
	if editor.pid == 0 || editor.id == 0 || a.key(a.field(view, elementKey)) != editor {
		return [2]float64{}, coded("field_changed", "editor no longer matches", nil)
	}
	fields := a.numericFields(a.field(view, attributesKey))
	bits := a.number(fields[2004])
	b := axRect(a.text(a.field(fields[2003], "NS.rectval")))
	x, y := max(0, b[0]), max(0, b[1])
	right, bottom := min(w, b[0]+b[2]), min(h, b[1]+b[3])
	if !editableTraits(bits) || !(x < right && y < bottom) {
		return [2]float64{}, coded("field_unavailable", "select a visible ordinary editor", nil)
	}
	return [2]float64{(x + right) / 2, (y + bottom) / 2}, nil
}

func (a axArchive) snapshot(root any, expected axKey, w, h float64, stamp time.Time) (*ControlTree, error) {
	if expected.pid == 0 || a.key(a.field(root, elementKey)) != expected {
		return nil, coded("tree_root_changed", "foreground root unavailable", nil)
	}
	tree := &ControlTree{Width: w, Height: h, Received: stamp}
	rootAttrs := a.numericFields(a.field(root, attributesKey))
	responder := a.key(a.field(rootAttrs[3002], elementKey))
	type step struct {
		v             any
		parent, depth int
	}
	stack := []step{{root, 0, 0}}
	seen := map[axKey]bool{}
	textBytes, visits := 0, 0
	for len(stack) > 0 {
		st := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		visits++
		if visits > 4096 || st.depth > 48 || len(stack) > 4096 {
			return nil, coded("tree_too_large", "application snapshot exceeded its limit", nil)
		}
		k := a.key(a.field(st.v, elementKey))
		if k.pid != expected.pid || seen[k] {
			continue
		}
		seen[k] = true
		attrs := a.numericFields(a.field(st.v, attributesKey))
		children := a.array(a.field(st.v, childrenKey))
		if len(children) > 512 || uint64(len(children)) != a.number(a.field(st.v, countKey)) {
			return nil, coded("tree_incomplete", "partial control hierarchy", nil)
		}
		bits := a.number(attrs[2004])
		n := ControlNode{Parent: st.parent, Role: controlRole(bits), Secure: bits&(1<<24) != 0,
			Focused: responder == k && bits&(1<<21) != 0, Disabled: bits&(1<<8) != 0, Selected: bits&(1<<3) != 0}
		if st.depth == 0 {
			n.Role = "application"
		}
		if !n.Secure {
			n.Identifier = a.text(attrs[5019])
			n.Label = a.text(attrs[2001])
		}
		b := axRect(a.text(a.field(attrs[2003], "NS.rectval")))
		x, y := max(0, b[0]), max(0, b[1])
		right, bottom := math.Min(w, b[0]+b[2]), math.Min(h, b[1]+b[3])
		if st.depth == 0 {
			x = 0
			y = 0
			right = w
			bottom = h
		}
		parent := st.parent
		if x < right && y < bottom && (n.Role != "group" || n.Label != "" || n.Identifier != "") {
			n.Index = len(tree.Nodes) + 1
			n.Bounds = [4]float64{x / w, y / h, (right - x) / w, (bottom - y) / h}
			parent = n.Index
			tree.Nodes = append(tree.Nodes, n)
			textBytes += len(n.Label) + len(n.Identifier)
			if len(tree.Nodes) > 2048 || textBytes > 220<<10 {
				return nil, coded("tree_too_large", "too many visible controls", nil)
			}
		}
		if n.Secure {
			continue
		}
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, step{children[i], parent, st.depth + 1})
		}
	}
	return tree, nil
}
