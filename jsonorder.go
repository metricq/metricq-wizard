package main

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// Go maps forget the order of a JSON object's keys, but some clients depend
// on it: the BACnet source applies its name substitutions one after another
// in the order of the configuration. keyOrder records that order per object
// so the wizard can read such objects in order and write a document back
// without reordering it.

// keyOrder maps the path of each object (keys and list indexes joined by
// keyPathSep, "" for the document) to its keys in document order.
type keyOrder map[string][]string

const keyPathSep = "\x1f"

func keyPath(parts ...string) string { return strings.Join(parts, keyPathSep) }

// keyOrderOf reads the key order of every object in raw; it returns what it
// has read so far if raw is not valid JSON.
func keyOrderOf(raw []byte) keyOrder {
	order := keyOrder{}
	if len(raw) == 0 {
		return order
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(path []string) bool
	value = func(path []string) bool {
		tok, err := d.Token()
		if err != nil {
			return false
		}
		switch tok {
		case json.Delim('{'):
			p := keyPath(path...)
			for d.More() {
				t, err := d.Token()
				if err != nil {
					return false
				}
				key, _ := t.(string)
				order[p] = append(order[p], key)
				if !value(append(path[:len(path):len(path)], key)) {
					return false
				}
			}
			_, err = d.Token() // '}'
			return err == nil
		case json.Delim('['):
			for i := 0; d.More(); i++ {
				if !value(append(path[:len(path):len(path)], strconv.Itoa(i))) {
					return false
				}
			}
			_, err = d.Token() // ']'
			return err == nil
		}
		return true
	}
	value(nil)
	return order
}

// keys returns the keys of m: first those order lists for the object at
// path, in that order, then the others sorted.
func (o keyOrder) keys(m map[string]any, path ...string) []string {
	out := make([]string, 0, len(m))
	seen := map[string]bool{}
	for _, k := range o[keyPath(path...)] {
		if _, ok := m[k]; ok && !seen[k] {
			out = append(out, k)
			seen[k] = true
		}
	}
	rest := []string{}
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// marshalOrdered encodes v like json.Marshal, but writes the keys of each
// object in the order recorded for its path; keys not recorded follow,
// sorted.
func marshalOrdered(v any, order keyOrder) ([]byte, error) {
	var b bytes.Buffer
	var write func(v any, path []string) error
	write = func(v any, path []string) error {
		switch x := v.(type) {
		case map[string]any:
			b.WriteByte('{')
			for i, k := range order.keys(x, path...) {
				if i > 0 {
					b.WriteByte(',')
				}
				name, _ := json.Marshal(k)
				b.Write(name)
				b.WriteByte(':')
				if err := write(x[k], append(path[:len(path):len(path)], k)); err != nil {
					return err
				}
			}
			b.WriteByte('}')
		case []any:
			b.WriteByte('[')
			for i, item := range x {
				if i > 0 {
					b.WriteByte(',')
				}
				if err := write(item, append(path[:len(path):len(path)], strconv.Itoa(i))); err != nil {
					return err
				}
			}
			b.WriteByte(']')
		default:
			enc, err := json.Marshal(x)
			if err != nil {
				return err
			}
			b.Write(enc)
		}
		return nil
	}
	if err := write(v, nil); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// orderedText is valueText for an object, with its keys in document order.
func orderedText(v any, order keyOrder, path ...string) string {
	if _, ok := v.(map[string]any); !ok || len(order) == 0 {
		return valueText(v)
	}
	sub := keyOrder{}
	prefix := keyPath(path...)
	for p, keys := range order {
		if p == prefix {
			sub[""] = keys
		} else if rest, ok := strings.CutPrefix(p, prefix+keyPathSep); ok {
			sub[rest] = keys
		}
	}
	enc, err := marshalOrdered(v, sub)
	if err != nil {
		return valueText(v)
	}
	var out bytes.Buffer
	if json.Indent(&out, enc, "", "  ") != nil {
		return valueText(v)
	}
	return out.String()
}
