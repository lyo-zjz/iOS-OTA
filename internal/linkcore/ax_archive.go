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
