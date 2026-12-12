package main

import (
	"fmt"
	"strconv"
	"strings"
)

// hostlistLimit bounds expansions: a typo like node[1-99999999] must not
// exhaust memory.
const hostlistLimit = 100000

// expandHostlist expands host lists as python-hostlist does (used by the
// IPMI and Modbus sources): comma-separated parts, each with any number of
// bracket groups of numbers and ranges, e.g. "node[01-03,7].a,login1".
// Ranges keep the zero padding of their lower bound.
func expandHostlist(text string) ([]string, error) {
	out := []string{}
	for _, part := range splitOutsideBrackets(strings.TrimSpace(text)) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		expanded, err := expandHostPart(part)
		if err != nil {
			return nil, err
		}
		out = append(out, expanded...)
		if len(out) > hostlistLimit {
			return nil, fmt.Errorf("the host list has more than %d hosts", hostlistLimit)
		}
	}
	return out, nil
}

func splitOutsideBrackets(s string) []string {
	parts, depth, start := []string{}, 0, 0
	for i, r := range s {
		switch r {
		case '[':
			depth++
		case ']':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

func expandHostPart(part string) ([]string, error) {
	open := strings.IndexByte(part, '[')
	if open < 0 {
		if strings.ContainsRune(part, ']') {
			return nil, fmt.Errorf("%q has an unmatched ]", part)
		}
		return []string{part}, nil
	}
	end := strings.IndexByte(part[open:], ']')
	if end < 0 {
		return nil, fmt.Errorf("%q has an unmatched [", part)
	}
	prefix, body, rest := part[:open], part[open+1:open+end], part[open+end+1:]
	tails, err := expandHostPart(rest)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, r := range strings.Split(body, ",") {
		r = strings.TrimSpace(r)
		low, high, isRange := strings.Cut(r, "-")
		if !isRange {
			high = low
		}
		a, err1 := strconv.Atoi(low)
		b, err2 := strconv.Atoi(high)
		if err1 != nil || err2 != nil || a > b {
			return nil, fmt.Errorf("%q is not a range in %q", r, part)
		}
		if (b-a+1)*len(tails) > hostlistLimit {
			return nil, fmt.Errorf("the host list has more than %d hosts", hostlistLimit)
		}
		for n := a; n <= b; n++ {
			number := fmt.Sprintf("%0*d", len(low), n)
			for _, tail := range tails {
				out = append(out, prefix+number+tail)
			}
		}
	}
	return out, nil
}

// hostlistValue expands a host list given as a string or a JSON list of
// strings (both are accepted by the sources).
func hostlistValue(v any) ([]string, error) {
	switch x := v.(type) {
	case string:
		return expandHostlist(x)
	case []any:
		out := []string{}
		for _, item := range x {
			out = append(out, fmt.Sprint(item))
		}
		return out, nil
	case nil:
		return nil, nil
	}
	return nil, fmt.Errorf("a host list must be a string or a list")
}

// hostlistText shows a host list for a form field: lists are joined with
// commas, which the sources expand to the same hosts.
func hostlistText(v any) string {
	if list, ok := v.([]any); ok {
		parts := make([]string, 0, len(list))
		for _, item := range list {
			parts = append(parts, fmt.Sprint(item))
		}
		return strings.Join(parts, ",")
	}
	return valueText(v)
}

// checkHostsAndNames requires as many names as hosts.
func checkHostsAndNames(hosts, names any) (int, error) {
	h, err := hostlistValue(hosts)
	if err != nil {
		return 0, fmt.Errorf("hosts: %v", err)
	}
	n, err := hostlistValue(names)
	if err != nil {
		return 0, fmt.Errorf("names: %v", err)
	}
	if len(h) != len(n) {
		return 0, fmt.Errorf("%d hosts but %d names: each host needs one name", len(h), len(n))
	}
	return len(h), nil
}
