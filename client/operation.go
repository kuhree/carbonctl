// Package client calls carbonctl's API from its OpenAPI document alone. It
// knows no operation by name: what the document lists is what a client can
// call, so MCP and the command line gain an operation the moment the API
// does.
package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

const (
	mediaTypeJSON   = "application/json"
	mediaTypeEvents = "text/event-stream"
	mediaTypeVideo  = "multipart/x-mixed-replace"
)

// Operation is one operation of the API, as the document describes it.
type Operation struct {
	ID          string
	Method      string
	Path        string
	Summary     string
	Description string
	Parameters  []Parameter
	// Body is the request body, nil when the operation takes none.
	Body *Body
	// IsStream says the answer does not end: server-sent events or video.
	IsStream bool
	// AnswersFile says the answer is a file other than a picture: it can be
	// large and is written out as it comes.
	AnswersFile bool
}

// OnlyReads says a call changes nothing: the API answers GET for reads alone.
func (operation Operation) OnlyReads() bool { return operation.Method == http.MethodGet }

// Parameter is an argument carried in the path, the query or a header.
type Parameter struct {
	Name        string
	In          string
	Description string
	IsRequired  bool
	Schema      map[string]any
}

// Body is the request body: a JSON object whose properties are arguments,
// or, for another media type, a file sent as it is.
type Body struct {
	MediaType  string
	IsRequired bool
	Schema     map[string]any
}

// TakesFile says the body is not JSON: the caller sends a file.
func (operation Operation) TakesFile() bool {
	return operation.Body != nil && operation.Body.MediaType != mediaTypeJSON
}

type document struct {
	Paths map[string]map[string]struct {
		OperationID string `json:"operationId"`
		Summary     string `json:"summary"`
		Description string `json:"description"`
		Parameters  []struct {
			Name        string         `json:"name"`
			In          string         `json:"in"`
			Description string         `json:"description"`
			Required    bool           `json:"required"`
			Schema      map[string]any `json:"schema"`
		} `json:"parameters"`
		RequestBody *struct {
			Required bool `json:"required"`
			Content  map[string]struct {
				Schema map[string]any `json:"schema"`
			} `json:"content"`
		} `json:"requestBody"`
		Responses map[string]struct {
			Content map[string]json.RawMessage `json:"content"`
		} `json:"responses"`
	} `json:"paths"`
	Components struct {
		Schemas map[string]any `json:"schemas"`
	} `json:"components"`
}

// Operations reads every operation out of an OpenAPI document, ordered by
// identity. Schema references are replaced by what they point at, so each
// operation stands alone.
func Operations(openAPI []byte) ([]Operation, error) {
	var parsed document
	if err := json.Unmarshal(openAPI, &parsed); err != nil {
		return nil, fmt.Errorf("client: the OpenAPI document: %w", err)
	}
	var operations []Operation
	for path, methods := range parsed.Paths {
		for method, described := range methods {
			if described.OperationID == "" {
				return nil, fmt.Errorf("client: %s %s has no operation identity", method, path)
			}
			operation := Operation{
				ID: described.OperationID, Method: strings.ToUpper(method), Path: path,
				Summary: described.Summary, Description: described.Description,
			}
			for _, parameter := range described.Parameters {
				schema, err := resolve(parameter.Schema, parsed.Components.Schemas, 0)
				if err != nil {
					return nil, err
				}
				operation.Parameters = append(operation.Parameters, Parameter{
					Name: parameter.Name, In: parameter.In, Description: parameter.Description,
					IsRequired: parameter.Required, Schema: schema.(map[string]any),
				})
			}
			if described.RequestBody != nil {
				for mediaType, content := range described.RequestBody.Content {
					schema, err := resolve(content.Schema, parsed.Components.Schemas, 0)
					if err != nil {
						return nil, err
					}
					operation.Body = &Body{MediaType: mediaType, IsRequired: described.RequestBody.Required, Schema: schema.(map[string]any)}
				}
			}
			for _, response := range described.Responses {
				for _, mediaType := range []string{mediaTypeEvents, mediaTypeVideo} {
					if _, streams := response.Content[mediaType]; streams {
						operation.IsStream = true
					}
				}
			}
			operation.AnswersFile = !operation.IsStream && answersFile(described.Responses["200"].Content)
			operations = append(operations, operation)
		}
	}
	sort.Slice(operations, func(first, second int) bool { return operations[first].ID < operations[second].ID })
	return operations, nil
}

// answersFile says an answer's content is bytes that are not a picture.
func answersFile(content map[string]json.RawMessage) bool {
	for mediaType, raw := range content {
		var described struct {
			Schema struct {
				Format string `json:"format"`
			} `json:"schema"`
		}
		if json.Unmarshal(raw, &described) == nil && described.Schema.Format == "binary" && !strings.HasPrefix(mediaType, "image/") {
			return true
		}
	}
	return false
}

// referenceDepthMaximum bounds how deep schema references may nest, which
// also ends a schema that refers to itself.
const referenceDepthMaximum = 16

const referencePrefix = "#/components/schemas/"

func resolve(schema any, schemas map[string]any, depth int) (any, error) {
	if depth > referenceDepthMaximum {
		return nil, errors.New("client: a schema's references nest too deep")
	}
	switch value := schema.(type) {
	case map[string]any:
		if reference, ok := value["$ref"].(string); ok {
			target, found := schemas[strings.TrimPrefix(reference, referencePrefix)]
			if !found || !strings.HasPrefix(reference, referencePrefix) {
				return nil, fmt.Errorf("client: the schema %s is not in the document", reference)
			}
			return resolve(target, schemas, depth+1)
		}
		resolved := make(map[string]any, len(value))
		for key, inner := range value {
			result, err := resolve(inner, schemas, depth+1)
			if err != nil {
				return nil, err
			}
			resolved[key] = result
		}
		return resolved, nil
	case []any:
		resolved := make([]any, len(value))
		for index, inner := range value {
			result, err := resolve(inner, schemas, depth+1)
			if err != nil {
				return nil, err
			}
			resolved[index] = result
		}
		return resolved, nil
	case nil:
		return map[string]any{}, nil
	default:
		return value, nil
	}
}

// Argument is one named input of an operation, wherever it travels.
type Argument struct {
	Name        string
	Description string
	IsRequired  bool
	Schema      map[string]any
}

// Arguments is the operation's inputs as one flat list: its parameters,
// then the properties of its JSON body. A file body is not among them.
func (operation Operation) Arguments() []Argument {
	var arguments []Argument
	for _, parameter := range operation.Parameters {
		if parameter.In == "header" {
			continue
		}
		arguments = append(arguments, Argument{Name: parameter.Name, Description: parameter.Description, IsRequired: parameter.IsRequired, Schema: parameter.Schema})
	}
	if operation.Body == nil || operation.TakesFile() {
		return arguments
	}
	properties, _ := operation.Body.Schema["properties"].(map[string]any)
	required := map[string]bool{}
	for _, name := range list(operation.Body.Schema["required"]) {
		required[name] = true
	}
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		schema, _ := properties[name].(map[string]any)
		description, _ := schema["description"].(string)
		arguments = append(arguments, Argument{Name: name, Description: description, IsRequired: required[name], Schema: schema})
	}
	return arguments
}

// InputSchema is the JSON schema of the operation's arguments as one object,
// which is what an MCP tool declares.
func (operation Operation) InputSchema() map[string]any {
	properties := map[string]any{}
	required := []string{}
	for _, argument := range operation.Arguments() {
		schema := map[string]any{}
		for key, value := range argument.Schema {
			schema[key] = value
		}
		if argument.Description != "" {
			schema["description"] = argument.Description
		}
		properties[argument.Name] = schema
		if argument.IsRequired {
			required = append(required, argument.Name)
		}
	}
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func list(value any) []string {
	items, _ := value.([]any)
	names := make([]string, 0, len(items))
	for _, item := range items {
		if name, ok := item.(string); ok {
			names = append(names, name)
		}
	}
	return names
}
