package client

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// CommandName is the operation's name on the command line: its identity
// with dashes.
func (operation Operation) CommandName() string {
	return strings.ReplaceAll(operation.ID, "_", "-")
}

// Find returns the operation with the identity or the command name.
func Find(operations []Operation, name string) (Operation, bool) {
	for _, operation := range operations {
		if operation.ID == name || operation.CommandName() == name {
			return operation, true
		}
	}
	return Operation{}, false
}

// ParseArguments reads an operation's arguments from command line words:
// `--name value` or `--name=value`, with dashes for the underscores of the
// argument's name. A boolean may stand alone. Each value is read as the
// type the argument's schema gives it; an object or an array is JSON.
func ParseArguments(operation Operation, words []string) (map[string]any, error) {
	known := map[string]Argument{}
	for _, argument := range operation.Arguments() {
		known[argument.Name] = argument
	}
	arguments := map[string]any{}
	for index := 0; index < len(words); index++ {
		word := words[index]
		if !strings.HasPrefix(word, "--") {
			return nil, fmt.Errorf("%s: %q is not an argument; arguments are --name value", operation.CommandName(), word)
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(word, "--"), "=")
		name = strings.ReplaceAll(name, "-", "_")
		argument, ok := known[name]
		if !ok {
			return nil, fmt.Errorf("%s takes no --%s", operation.CommandName(), strings.ReplaceAll(name, "_", "-"))
		}
		kind, _ := argument.Schema["type"].(string)
		if !hasValue {
			switch {
			case kind == "boolean" && (index+1 == len(words) || strings.HasPrefix(words[index+1], "--")):
				value = "true"
			case index+1 == len(words):
				return nil, fmt.Errorf("--%s needs a value", strings.ReplaceAll(name, "_", "-"))
			default:
				index++
				value = words[index]
			}
		}
		parsed, err := parseValue(kind, value)
		if err != nil {
			return nil, fmt.Errorf("--%s: %w", strings.ReplaceAll(name, "_", "-"), err)
		}
		arguments[name] = parsed
	}
	return arguments, nil
}

func parseValue(kind, value string) (any, error) {
	switch kind {
	case "integer":
		return strconv.ParseInt(value, 10, 64)
	case "number":
		return strconv.ParseFloat(value, 64)
	case "boolean":
		return strconv.ParseBool(value)
	case "string":
		return value, nil
	default:
		var parsed any
		if err := json.Unmarshal([]byte(value), &parsed); err != nil {
			return nil, fmt.Errorf("%q is not JSON: %w", value, err)
		}
		return parsed, nil
	}
}

// Usage lists the operations as the command line's help.
func Usage(operations []Operation) string {
	var usage strings.Builder
	width := 0
	for _, operation := range operations {
		width = max(width, len(operation.CommandName()))
	}
	for _, operation := range operations {
		fmt.Fprintf(&usage, "  %-*s  %s\n", width, operation.CommandName(), operation.Summary)
	}
	return usage.String()
}

// OperationUsage describes one operation and its arguments.
func OperationUsage(operation Operation) string {
	var usage strings.Builder
	fmt.Fprintf(&usage, "%s: %s\n", operation.CommandName(), operation.Summary)
	if operation.Description != "" {
		fmt.Fprintf(&usage, "\n%s\n", operation.Description)
	}
	arguments := operation.Arguments()
	if len(arguments) > 0 || operation.TakesFile() {
		usage.WriteString("\nArguments:\n")
	}
	for _, argument := range arguments {
		kind, _ := argument.Schema["type"].(string)
		if kind == "" || kind == "object" || kind == "array" {
			kind = "JSON"
		}
		required := ""
		if argument.IsRequired {
			required = ", required"
		}
		fmt.Fprintf(&usage, "  --%s (%s%s)  %s\n", strings.ReplaceAll(argument.Name, "_", "-"), kind, required, argument.Description)
	}
	if operation.TakesFile() {
		usage.WriteString("  --file (path, required)  The file to send.\n")
	}
	return usage.String()
}
