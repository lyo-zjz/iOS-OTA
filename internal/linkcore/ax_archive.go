package linkcore

import (
	"bytes"
	"math"
	"strconv"
	"strings"

	"howett.net/plist"
)

// Read just the translator fields needed for inspection. Never instantiate
// archived Objective-C classes or recursively expand an arbitrary object graph.
type axArchive []any

const maxAXBytes = 12 << 20

func openAX(data []byte) (axArchive, any, error) {
	for range 4 {
		if len(data) > maxAXBytes || !bytes.HasPrefix(data, []byte("bplist")) {
			break
		}
		var archive struct {
			Objects []any          `plist:"$objects"`
			Top     map[string]any `plist:"$top"`
		}
		if _, err := plist.Unmarshal(data, &archive); err != nil || len(archive.Objects) > 250000 {
			break
		}
		a := axArchive(archive.Objects)
		root := a.value(archive.Top["root"])
		nested, ok := root.([]byte)
		if !ok {
			nested, ok = a.field(root, "NS.data").([]byte)
		}
		if !ok && root != nil {
			return a, root, nil
		}
		data = nested
	}
	return nil, nil, coded("tree_invalid", "invalid accessibility reply", nil)
}

func (a axArchive) value(v any) any {
	if uid, ok := v.(plist.UID); ok {
		if uid == 0 || uint64(uid) >= uint64(len(a)) {
			return nil
		}
		return a[uid]
	}
	return v
}

func (a axArchive) field(v any, key string) any {
	obj, _ := a.value(v).(map[string]any)
	if raw, ok := obj[key]; ok {
		return a.value(raw)
	}
	// Dictionaries are represented as parallel arrays of archived keys
	// and values. The attribute dictionaries have numeric keys.
	keys, _ := obj["NS.keys"].([]any)
	values, _ := obj["NS.objects"].([]any)
	if len(keys) == len(values) {
		for i, k := range keys {
			if a.value(k) == key {
				return a.value(values[i])
			}
		}
	}
	return nil
}

func (a axArchive) array(v any) []any {
	if list, ok := a.value(v).([]any); ok {
		return list
	}
	list, _ := a.field(v, "NS.objects").([]any)
	return list
}

func (a axArchive) number(v any) uint64 {
	v = a.value(v)
	if n, ok := sampleInteger(v); ok {
		return n
	}
	if v == true {
		return 1
	}
	n, _ := sampleInteger(a.field(v, "NS.intval"))
	return n
}

func (a axArchive) text(v any) string {
	for range 3 {
		if s, ok := a.value(v).(string); ok {
			if len(s) > 2048 {
				return ""
			}
			return strings.TrimSpace(s)
		}
		if inner := a.field(v, "NSString"); inner != nil {
			v = inner
		} else {
			v = a.field(v, "NS.string")
		}
	}
	return ""
}

type axKey struct{ pid, id uint64 }

func (a axArchive) key(v any) axKey {
	return axKey{a.number(a.field(v, "pid")), a.number(a.field(v, "objectID"))}
}

func axRect(s string) (result [4]float64) {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == '{' || r == '}' || r == ',' || r == ' ' })
	if len(fields) != 4 {
		return result
	}
	for i, part := range fields {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > 1e6 {
			return [4]float64{}
		}
		result[i] = n
	}
	return result
}

type axRecord struct {
	label, identifier string
	role, traits      uint64
	bounds            [4]float64
	children, visible []axKey
	element           bool
}

func (a axArchive) children(v any) []axKey {
	var result []axKey
	list := a.array(v)
	if len(list) > 8192 {
		return nil
	}
	for _, item := range list {
		if key := a.key(item); key.pid > 0 {
			result = append(result, key)
		}
	}
	return result
}

func (a axArchive) attributes(v any, r *axRecord) {
	keys := a.array(a.field(v, "NS.keys"))
	values := a.array(a.field(v, "NS.objects"))
	if len(keys) != len(values) || len(keys) > 512 {
		return
	}
	for i, k := range keys {
		val := values[i]
		switch a.number(k) {
		case 3:
			if r.label == "" {
				r.label = a.text(val)
			}
		case 8:
			r.children = a.children(val)
		case 9:
			r.visible = a.children(val)
		case 21:
			r.bounds = axRect(a.text(a.field(val, "NS.rectval")))
		case 25:
			r.identifier = a.text(val)
		case 26:
			r.element = a.number(val) != 0
		case 33:
			if s := a.text(val); s != "" {
				r.label = s
			}
		case 45:
			r.role = a.number(val)
		case 77:
			r.traits = a.number(val)
		}
	}
}

type axDump struct {
	apps       []axKey
	items      map[axKey]axRecord
	additional bool
}

func decodeAX(data []byte) (*axDump, error) {
	a, root, err := openAX(data)
	if err != nil {
		return nil, err
	}
	result := a.field(root, "resultData")
	entries := a.array(a.field(result, "treeDump"))
	if entries == nil {
		return nil, nil
	} // e.g. a screen-change notification
	if len(entries) > 30000 {
		return nil, coded("tree_too_large", "too many accessibility records", nil)
	}
	kind := a.text(a.field(result, "treeDumpType"))
	if kind != "AXPTreeDumpTypeInitialDump" && kind != "AXPTreeDumpTypeAdditionalData" {
		return nil, nil
	}
	d := &axDump{items: map[axKey]axRecord{}, additional: kind == "AXPTreeDumpTypeAdditionalData"}
	for _, entry := range entries {
		payload := a.field(entry, "resultData")
		switch a.number(a.field(entry, "associatedRequestType")) {
		case 4:
			if key := a.key(payload); key.pid > 0 {
				d.apps = append(d.apps, key)
			}
		case 5:
			k := a.key(a.field(entry, "associatedTranslationObject"))
			if k.pid == 0 {
				continue
			}
			record := d.items[k]
			a.attributes(payload, &record)
			d.items[k] = record
		}
	}
	return d, nil
}
