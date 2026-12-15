package linkcore

import (
	"context"
	"math"
	"time"

	"github.com/danielpaulus/go-ios/ios"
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
	Extended bool          `json:"extended"`
	Nodes    []ControlNode `json:"nodes"`
}

func (r axRecord) kind() string {
	switch {
	case r.traits&(1<<24) != 0:
		return "secure"
	case r.traits&(1<<10) != 0:
		return "search"
	case r.traits&(1<<18) != 0:
		return "field"
	case r.traits&(1<<53) != 0 || r.role == 3:
		return "switch"
	case r.traits&(1<<5) != 0:
		return "key"
	case r.traits&(1<<28) != 0:
		return "tab"
	case r.traits&(1<<12) != 0:
		return "adjustable"
	case r.traits&2 != 0:
		return "link"
	case r.traits&1 != 0 || r.role == 2:
		return "button"
	case r.traits&(1<<16) != 0:
		return "header"
	case r.traits&4 != 0:
		return "image"
	case r.traits&(1<<6) != 0:
		return "text"
	}
	return "group"
}

func (d *axDump) tree(extra *axDump, at time.Time) (*ControlTree, error) {
	tree := &ControlTree{Received: at, Extended: extra != nil}
	for _, app := range d.apps {
		b := d.items[app].bounds
		tree.Width = max(tree.Width, b[0]+b[2])
		tree.Height = max(tree.Height, b[1]+b[3])
	}
	if tree.Width <= 0 || tree.Height <= tree.Width || tree.Height > 16384 {
		return nil, coded("tree_geometry", "expected a portrait application frame", nil)
	}
	type step struct {
		key    axKey
		parent int
	}
	todo := make([]step, 0, len(d.apps))
	for _, app := range d.apps {
		todo = append(todo, step{app, 0})
	}
	seen := map[axKey]bool{}
	textBytes := 0
	for len(todo) > 0 {
		current := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		k, parent := current.key, current.parent
		if seen[k] {
			continue
		}
		seen[k] = true
		r, ok := d.items[k]
		if !ok {
			continue
		}
		if extra != nil && r.identifier == "" {
			r.identifier = extra.items[k].identifier
		}
		n := ControlNode{Role: r.kind(), Label: r.label, Identifier: r.identifier, Parent: parent,
			Disabled: r.traits&(1<<8) != 0, Secure: r.traits&(1<<24) != 0,
			Focused: r.traits&(1<<21) != 0, Selected: r.traits&(1<<3) != 0}
		if parent == 0 {
			n.Role = "application"
		}
		if n.Secure {
			n.Label = ""
			n.Identifier = ""
		}
		x, y, w, h := r.bounds[0], r.bounds[1], r.bounds[2], r.bounds[3]
		right, bottom := math.Min(tree.Width, x+w), math.Min(tree.Height, y+h)
		x, y = max(0, x), max(0, y)
		if x < right && y < bottom && (n.Role != "group" || r.element || n.Label != "" || n.Identifier != "") {
			n.Bounds = [4]float64{x / tree.Width, y / tree.Height, (right - x) / tree.Width, (bottom - y) / tree.Height}
			n.Index = len(tree.Nodes) + 1
			parent = n.Index
			tree.Nodes = append(tree.Nodes, n)
			textBytes += len(n.Label) + len(n.Identifier)
		}
		if n.Secure {
			continue
		}
		children := r.visible
		if len(children) == 0 {
			children = r.children
		}
		if len(tree.Nodes) > 2048 || textBytes > 256<<10 || len(todo)+len(children) > 32768 {
			return nil, coded("tree_too_large", "accessibility tree exceeds local limits", nil)
		}
		for i := len(children) - 1; i >= 0; i-- {
			todo = append(todo, step{children[i], parent})
		}
	}
	if len(tree.Nodes) == 0 {
		return nil, coded("tree_empty", "no visible controls in the current tree", nil)
	}
	return tree, nil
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

// A short subscription gives this read its own DTX response boundary. Never
// poll clientNeedsAccessibility while waiting; it restarts the quiet period.
func readControls(parent context.Context, device ios.DeviceEntry) (*ControlTree, error) {
	if device.Rsd.GetPort(accessibilityService) == 0 {
		return nil, coded("tree_unavailable", "remote accessibility is not advertised", nil)
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	inbox := make(accessibilityInbox, 4)
	conn, err := dtx.NewTunnelConnectionWithDispatcher(ctx, device, accessibilityService, inbox)
	if err != nil {
		return nil, coded("tree_unavailable", "could not open accessibility on the paired tunnel", err)
	}
	defer conn.Close()
	if err := conn.GlobalChannel().MethodCallAsync("clientNeedsAccessibility:", true); err != nil {
		return nil, coded("tree_request_failed", "could not request the current controls", err)
	}
	var initial *axDump
	var arrived time.Time
	var extra <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return nil, coded("tree_timeout", "timed out waiting for the current controls", ctx.Err())
		case <-conn.Closed():
			return nil, coded("tree_closed", "accessibility ended before the response was complete", nil)
		case <-extra:
			return initial.tree(nil, arrived)
		case data := <-inbox:
			stamp := time.Now().UTC()
			d, err := decodeAX(data)
			if err != nil {
				return nil, err
			}
			if d == nil {
				continue
			}
			if d.additional {
				if initial != nil {
					return initial.tree(d, arrived)
				}
				continue
			}
			if len(d.apps) == 0 {
				continue
			}
			initial = d
			arrived = stamp
			extra = time.After(1350 * time.Millisecond)
		}
	}
}

func (s *Session) Tree(ctx context.Context) (*ControlTree, error) {
	device, err := s.captureDevice(ctx)
	if err != nil {
		return nil, err
	}
	return readControls(ctx, device)
}
