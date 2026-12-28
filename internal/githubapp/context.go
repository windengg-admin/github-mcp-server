package githubapp

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/github/github-mcp-server/v2/pkg/inventory"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ownersKey struct{}

// ownerArguments are the tool arguments that name an account, in priority
// order. "organization" comes first so that a fork into an organization is
// authenticated for the destination.
var ownerArguments = []string{"organization", "org", "owner"}

// searchQualifier matches org:, user: and repo:owner/ in a search query. A
// leading "-" excludes an account, so such qualifiers are not matched.
var searchQualifier = regexp.MustCompile(`(?i)(?:^|[\s(])(?:org|user|owner|repo):"?([a-z0-9][a-z0-9-]*)`)

// WithOwners records the accounts a tool call names. They route requests that
// carry no owner themselves, such as GraphQL mutations.
func WithOwners(ctx context.Context, owners []string) context.Context {
	if len(owners) == 0 {
		return ctx
	}
	return context.WithValue(ctx, ownersKey{}, owners)
}

func ownersFromContext(ctx context.Context) []string {
	owners, _ := ctx.Value(ownersKey{}).([]string)
	return owners
}

func ownersFromQuery(query string) []string {
	var owners []string
	for _, match := range searchQualifier.FindAllStringSubmatch(query, -1) {
		owners = append(owners, match[1])
	}
	return owners
}

func ownersFromArguments(raw json.RawMessage) []string {
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil
	}
	var owners []string
	for _, name := range ownerArguments {
		if value, ok := args[name].(string); ok && strings.TrimSpace(value) != "" {
			owners = append(owners, strings.TrimSpace(value))
		}
	}
	for _, name := range []string{"query", "q"} {
		if value, ok := args[name].(string); ok {
			owners = append(owners, ownersFromQuery(value)...)
		}
	}
	return owners
}

// OwnerMiddleware passes the accounts named in a tool call's arguments down to
// the GitHub requests that the call makes.
func OwnerMiddleware() inventory.ToolHandlerMiddleware {
	return func(next mcp.ToolHandler) mcp.ToolHandler {
		return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if request != nil && request.Params != nil {
				ctx = WithOwners(ctx, ownersFromArguments(request.Params.Arguments))
			}
			return next(ctx, request)
		}
	}
}
