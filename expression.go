package main

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
)

// Combinator expressions as understood by metricq-combinator and
// metricq-gombinator: a metric name (string), a number, or an object with
// "operation" and
//
//	+ - * /          "left", "right"
//	sum min max      "inputs" (at least one)
//	throttle         "input", "cooldown_period" (duration string, e.g. "10s")

var cooldownPattern = regexp.MustCompile(`^\s*[0-9]+(\.[0-9]+)?\s*(ns|us|μs|ms|s|min|h|d)?\s*$`)

func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// validateExpression checks the structure of an expression and returns its
// input metrics, sorted and without duplicates.
func validateExpression(expression any) ([]string, error) {
	set := map[string]bool{}
	var walk func(node any, path string) error
	walk = func(node any, path string) error {
		if _, ok := numberValue(node); ok {
			return nil
		}
		switch n := node.(type) {
		case string:
			if n == "" {
				return fmt.Errorf("%s: empty metric name", path)
			}
			set[n] = true
			return nil
		case map[string]any:
			op, _ := n["operation"].(string)
			switch op {
			case "+", "-", "*", "/":
				if n["left"] == nil || n["right"] == nil {
					return fmt.Errorf("%s: %q needs left and right", path, op)
				}
				if err := walk(n["left"], path+".left"); err != nil {
					return err
				}
				return walk(n["right"], path+".right")
			case "sum", "min", "max":
				inputs, ok := n["inputs"].([]any)
				if !ok || len(inputs) == 0 {
					return fmt.Errorf("%s: %q needs at least one input", path, op)
				}
				for i, input := range inputs {
					if err := walk(input, fmt.Sprintf("%s.inputs[%d]", path, i)); err != nil {
						return err
					}
				}
				return nil
			case "throttle":
				cooldown, _ := n["cooldown_period"].(string)
				if !cooldownPattern.MatchString(cooldown) {
					return fmt.Errorf("%s: throttle needs cooldown_period as a duration like \"10s\"", path)
				}
				if n["input"] == nil {
					return fmt.Errorf("%s: throttle needs an input", path)
				}
				return walk(n["input"], path+".input")
			case "":
				return fmt.Errorf("%s: operation missing", path)
			default:
				return fmt.Errorf("%s: unknown operation %q", path, op)
			}
		case nil:
			return fmt.Errorf("%s: empty expression", path)
		}
		return fmt.Errorf("%s: invalid expression %v", path, node)
	}
	if err := walk(expression, "expression"); err != nil {
		return nil, err
	}
	inputs := make([]string, 0, len(set))
	for name := range set {
		inputs = append(inputs, name)
	}
	sort.Strings(inputs)
	return inputs, nil
}

// evaluateExpression computes the expression for one value per input. NaN
// inputs are ignored by sums and aggregates, like the combinators do.
func evaluateExpression(expression any, values map[string]float64) (float64, error) {
	if number, ok := numberValue(expression); ok {
		return number, nil
	}
	switch n := expression.(type) {
	case string:
		value, ok := values[n]
		if !ok {
			return math.NaN(), fmt.Errorf("no value for %s", n)
		}
		return value, nil
	case map[string]any:
		op, _ := n["operation"].(string)
		switch op {
		case "+", "-", "*", "/":
			left, err := evaluateExpression(n["left"], values)
			if err != nil {
				return left, err
			}
			right, err := evaluateExpression(n["right"], values)
			if err != nil {
				return right, err
			}
			switch op {
			case "+":
				return left + right, nil
			case "-":
				return left - right, nil
			case "*":
				return left * right, nil
			}
			return left / right, nil
		case "sum", "min", "max":
			inputs, _ := n["inputs"].([]any)
			result, found := 0.0, false
			for _, input := range inputs {
				value, err := evaluateExpression(input, values)
				if err != nil {
					return value, err
				}
				if math.IsNaN(value) {
					continue
				}
				switch {
				case !found:
					result = value
				case op == "sum":
					result += value
				case op == "min":
					result = math.Min(result, value)
				case op == "max":
					result = math.Max(result, value)
				}
				found = true
			}
			if !found {
				return math.NaN(), nil
			}
			return result, nil
		case "throttle":
			return evaluateExpression(n["input"], values)
		}
	}
	return math.NaN(), fmt.Errorf("invalid expression")
}

// combineExpression builds the expression for "Combine…": a variadic
// operation over all inputs, or a binary one over exactly two.
func combineExpression(operation string, inputs []string) (any, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("select at least one metric")
	}
	values := make([]any, len(inputs))
	for i, input := range inputs {
		values[i] = input
	}
	switch operation {
	case "sum", "min", "max":
		return map[string]any{"operation": operation, "inputs": values}, nil
	case "+", "-", "*", "/":
		if len(inputs) != 2 {
			return nil, fmt.Errorf("%q combines exactly two metrics; %d are selected", operation, len(inputs))
		}
		return map[string]any{"operation": operation, "left": values[0], "right": values[1]}, nil
	case "avg":
		if len(inputs) < 2 {
			return nil, fmt.Errorf("an average needs at least two metrics")
		}
		return map[string]any{"operation": "/", "left": map[string]any{"operation": "sum", "inputs": values}, "right": float64(len(inputs))}, nil
	}
	return nil, fmt.Errorf("unknown operation %q", operation)
}

func formatValue(v float64) string {
	return strconv.FormatFloat(v, 'g', 6, 64)
}

// expressionInputs lists the metric names in a combinator expression.
func expressionInputs(expression any) []string {
	switch e := expression.(type) {
	case string:
		return []string{e}
	case map[string]any:
		out := []string{}
		for _, key := range []string{"inputs", "left", "right", "input"} {
			switch v := e[key].(type) {
			case []any:
				for _, input := range v {
					out = append(out, expressionInputs(input)...)
				}
			case nil:
			default:
				out = append(out, expressionInputs(v)...)
			}
		}
		return out
	}
	return nil
}
