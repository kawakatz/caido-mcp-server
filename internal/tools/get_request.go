package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"time"

	gql "github.com/Khan/genqlient/graphql"
	"github.com/c0tton-fluff/caido-mcp-server/v4/internal/httputil"
	caido "github.com/caido-community/sdk-go"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const getRequestQuery = `
query GetRequest($id: ID!) {
	request(id: $id) {
		id method host port path query isTls raw createdAt
		stream { id }
		response { statusCode raw roundtripTime }
	}
}`

const getRequestMetadataQuery = `
query GetRequestMetadata($id: ID!) {
	request(id: $id) {
		id method host port path query isTls createdAt
		stream { id }
		response { statusCode roundtripTime }
	}
}`

type getRequestVariables struct {
	ID string `json:"id"`
}

type getRequestData struct {
	Request *getRequestRecord `json:"request"`
}

type getRequestRecord struct {
	ID        string              `json:"id"`
	Method    string              `json:"method"`
	Host      string              `json:"host"`
	Port      int                 `json:"port"`
	Path      string              `json:"path"`
	Query     string              `json:"query"`
	IsTLS     bool                `json:"isTls"`
	Raw       string              `json:"raw"`
	CreatedAt int64               `json:"createdAt"`
	Stream    *getRequestStream   `json:"stream"`
	Response  *getRequestResponse `json:"response"`
}

type getRequestStream struct {
	ID string `json:"id"`
}

type getRequestResponse struct {
	StatusCode    int    `json:"statusCode"`
	Raw           string `json:"raw"`
	RoundtripTime int    `json:"roundtripTime"`
}

func getRequest(ctx context.Context, client *caido.Client, id string, full bool) (*getRequestRecord, error) {
	name, query := "GetRequestMetadata", getRequestMetadataQuery
	if full {
		name, query = "GetRequest", getRequestQuery
	}
	var data getRequestData
	if err := client.GraphQL.MakeRequest(ctx, &gql.Request{
		OpName: name, Query: query, Variables: &getRequestVariables{ID: id},
	}, &gql.Response{Data: &data}); err != nil {
		return nil, err
	}
	return data.Request, nil
}

// GetRequestInput is the input for the get_request tool
type GetRequestInput struct {
	IDs        []string `json:"ids" jsonschema:"required,Request IDs"`
	Include    []string `json:"include,omitempty" jsonschema:"Fields to include (default: metadata only)"`
	BodyOffset int      `json:"bodyOffset,omitempty" jsonschema:"Body byte offset"`
	BodyLimit  int      `json:"bodyLimit,omitempty" jsonschema:"Body byte limit (default 2000)"`
}

// GetRequestOutput is the output for a single request
type GetRequestOutput struct {
	ID          string                  `json:"id"`
	StreamID    string                  `json:"streamId,omitempty"`
	Method      string                  `json:"method,omitempty"`
	Host        string                  `json:"host,omitempty"`
	Port        int                     `json:"port,omitempty"`
	Path        string                  `json:"path,omitempty"`
	Query       string                  `json:"query,omitempty"`
	IsTLS       bool                    `json:"isTls,omitempty"`
	StatusCode  int                     `json:"statusCode,omitempty"`
	RoundtripMs int                     `json:"roundtripMs,omitempty"`
	CreatedAt   string                  `json:"createdAt,omitempty"`
	Request     *httputil.ParsedMessage `json:"request,omitempty"`
	Raw         string                  `json:"raw,omitempty"`
	Response    *httputil.ParsedMessage `json:"response,omitempty"`
	Error       string                  `json:"error,omitempty"`
}

// GetRequestBatchOutput is the output for batch requests
type GetRequestBatchOutput struct {
	Requests []GetRequestOutput `json:"requests"`
}

func shouldInclude(include []string, field string) bool {
	if len(include) == 0 {
		return field == "metadata"
	}
	return slices.Contains(include, field)
}

func includeRequiresRaw(include []string) bool {
	return shouldInclude(include, "requestHeaders") ||
		shouldInclude(include, "requestBody") ||
		shouldInclude(include, "raw") ||
		shouldInclude(include, "responseHeaders") ||
		shouldInclude(include, "responseBody")
}

// getRequestHandler creates the handler function for the get_request tool
func getRequestHandler(
	client *caido.Client,
) func(context.Context, *mcp.CallToolRequest, GetRequestInput) (*mcp.CallToolResult, any, error) {
	return func(
		ctx context.Context,
		req *mcp.CallToolRequest,
		input GetRequestInput,
	) (*mcp.CallToolResult, any, error) {
		if len(input.IDs) == 0 {
			return nil, nil, fmt.Errorf(
				"at least one request ID is required",
			)
		}
		if len(input.IDs) > 20 {
			return nil, nil, fmt.Errorf(
				"max 20 request IDs per call",
			)
		}

		include := input.Include
		bodyLimit := input.BodyLimit
		if bodyLimit == 0 {
			bodyLimit = httputil.DefaultBodyLimit
		}

		var results []GetRequestOutput
		for _, id := range input.IDs {
			var output GetRequestOutput
			if includeRequiresRaw(include) {
				output = processFullRequest(
					ctx, client, id, include,
					input.BodyOffset, bodyLimit,
				)
			} else {
				output = processMetadataRequest(
					ctx, client, id, include,
				)
			}
			results = append(results, output)
		}

		if len(input.IDs) == 1 {
			return nil, results[0], nil
		}
		return nil, GetRequestBatchOutput{Requests: results}, nil
	}
}

func processMetadataRequest(
	ctx context.Context,
	client *caido.Client,
	id string,
	include []string,
) GetRequestOutput {
	r, err := getRequest(ctx, client, id, false)
	if err != nil {
		return GetRequestOutput{
			ID:    id,
			Error: fmt.Sprintf("failed to get request: %v", err),
		}
	}

	if r == nil {
		return GetRequestOutput{
			ID:    id,
			Error: "request not found",
		}
	}

	output := GetRequestOutput{ID: r.ID}
	if r.Stream != nil {
		output.StreamID = r.Stream.ID
	}
	if shouldInclude(include, "metadata") || len(include) == 0 {
		output.Method = r.Method
		output.Host = r.Host
		output.Port = r.Port
		output.Path = r.Path
		output.Query = r.Query
		output.IsTLS = r.IsTLS
		output.CreatedAt = time.UnixMilli(r.CreatedAt).Format(
			time.RFC3339,
		)
		if r.Response != nil {
			output.StatusCode = r.Response.StatusCode
			output.RoundtripMs = r.Response.RoundtripTime
		}
	}
	return output
}

func processFullRequest(
	ctx context.Context,
	client *caido.Client,
	id string,
	include []string,
	bodyOffset, bodyLimit int,
) GetRequestOutput {
	r, err := getRequest(ctx, client, id, true)
	if err != nil {
		return GetRequestOutput{
			ID:    id,
			Error: fmt.Sprintf("failed to get request: %v", err),
		}
	}

	if r == nil {
		return GetRequestOutput{
			ID:    id,
			Error: "request not found",
		}
	}

	output := GetRequestOutput{ID: r.ID}
	if r.Stream != nil {
		output.StreamID = r.Stream.ID
	}
	if shouldInclude(include, "metadata") || len(include) == 0 {
		output.Method = r.Method
		output.Host = r.Host
		output.Port = r.Port
		output.Path = r.Path
		output.Query = r.Query
		output.IsTLS = r.IsTLS
		output.CreatedAt = time.UnixMilli(r.CreatedAt).Format(
			time.RFC3339,
		)
		if r.Response != nil {
			output.StatusCode = r.Response.StatusCode
			output.RoundtripMs = r.Response.RoundtripTime
		}
	}

	inclReqH := shouldInclude(include, "requestHeaders")
	inclReqB := shouldInclude(include, "requestBody")
	if inclReqH || inclReqB {
		output.Request = httputil.ParseBase64(
			r.Raw, inclReqH, inclReqB, bodyOffset, bodyLimit,
		)
	}

	if shouldInclude(include, "raw") {
		if decoded, err := base64.StdEncoding.DecodeString(r.Raw); err == nil {
			output.Raw = base64.StdEncoding.EncodeToString(
				[]byte(httputil.RedactRawHeaders(string(decoded))),
			)
		}
	}

	if r.Response != nil {
		inclRespH := shouldInclude(include, "responseHeaders")
		inclRespB := shouldInclude(include, "responseBody")
		if inclRespH || inclRespB {
			output.Response = httputil.ParseBase64(
				r.Response.Raw, inclRespH, inclRespB,
				bodyOffset, bodyLimit,
			)
		}
	}

	return output
}

// RegisterGetRequestTool registers the tool with the MCP server
func RegisterGetRequestTool(
	server *mcp.Server, client *caido.Client,
) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "caido_get_request",
		Title:       "Get Request",
		Description: `Get request details. Default: metadata only (saves tokens). Use include=[requestHeaders,requestBody,responseHeaders,responseBody] for more (add metadata to keep host/port/isTls); include=raw returns the exact request bytes base64-encoded in raw (no body limit; sensitive header values are redacted unless CAIDO_ALLOW_SENSITIVE_HEADERS is set). Body limit: 2KB default.`,
		Annotations: readOnlyAnn(),
	}, getRequestHandler(client))
}
