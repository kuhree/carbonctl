// Package mcp serves carbonctl's API as MCP tools: one tool for each
// operation of the OpenAPI document. It is a client of the API like any
// other and adds nothing to it.
package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"git.kuhree.com/kuhree.com/carbonctl/client"
)

// ToolPrefix starts every tool's name, so the tools read as carbonctl's
// among those of other servers.
const ToolPrefix = "carbonctl_"

// Offered says whether an operation is a tool. A stream, an operation that
// takes a file and one that answers with a file are not: MCP carries none of
// them well, and the command line does all three.
func Offered(operation client.Operation) bool {
	return !operation.IsStream && !operation.TakesFile() && !operation.AnswersFile
}

// NewServer makes the MCP server whose tools call the operations through
// the client.
func NewServer(version string, operations []client.Operation, caller client.Client) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: "carbonctl", Version: version}, nil)
	for _, operation := range operations {
		if !Offered(operation) {
			continue
		}
		description := operation.Summary
		if operation.Description != "" {
			description += ". " + operation.Description
		}
		server.AddTool(&sdk.Tool{
			Name: ToolPrefix + operation.ID, Description: description, InputSchema: operation.InputSchema(),
			Annotations: &sdk.ToolAnnotations{ReadOnlyHint: operation.OnlyReads()},
		}, func(ctx context.Context, request *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			arguments := map[string]any{}
			if raw := request.Params.Arguments; len(raw) > 0 && string(raw) != "null" {
				if err := json.Unmarshal(raw, &arguments); err != nil {
					return failure("the arguments are not a JSON object: " + err.Error()), nil
				}
			}
			result, err := caller.Call(ctx, operation, arguments, nil)
			if err != nil {
				return failure(err.Error()), nil
			}
			return toolResult(result), nil
		})
	}
	return server
}

// NewHandler is the server over MCP's streamable HTTP transport.
func NewHandler(server *sdk.Server) http.Handler {
	return sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{
		// The SDK would refuse the name a proxy on this machine serves
		// carbonctl under. The server checks the host of every request
		// itself, against its configured names.
		DisableLocalhostProtection: true,
	})
}

func failure(reason string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: reason}}}
}

// toolResult turns the API's answer into a tool's: an image stays an image,
// a JSON object is both the text and the structured content, and a failed
// call is an error with its reason.
func toolResult(result client.Result) *sdk.CallToolResult {
	switch {
	case result.IsError():
		return failure(result.Problem())
	case strings.HasPrefix(result.MediaType, "image/"):
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.ImageContent{Data: result.Body, MIMEType: result.MediaType}}}
	case len(result.Body) == 0:
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "done"}}}
	}
	converted := &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(result.Body)}}}
	var structured map[string]any
	if result.IsJSON() && json.Unmarshal(result.Body, &structured) == nil {
		converted.StructuredContent = structured
	}
	return converted
}
