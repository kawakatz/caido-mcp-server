package tools_test

import (
	"encoding/base64"
	"testing"

	"github.com/c0tton-fluff/caido-mcp-server/v4/internal/testutil"
	"github.com/c0tton-fluff/caido-mcp-server/v4/internal/tools"
	caido "github.com/caido-community/sdk-go"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSendWsMessage(t *testing.T) {
	t.Run("fails on GraphQL errors", func(t *testing.T) {
		env := testutil.NewMCPTestEnv(t, func(s *mcp.Server, c *caido.Client) {
			tools.RegisterSendWsMessageTool(s, c)
		})
		result := env.CallTool(t, "caido_send_ws_message", map[string]any{
			"requestSourceId": "101", "data": "test",
		})
		if !result.IsError {
			t.Fatal("expected GraphQL error")
		}
	})

	t.Run("sends text and returns subsequent frame IDs", func(t *testing.T) {
		env := testutil.NewMCPTestEnv(t, func(s *mcp.Server, c *caido.Client) {
			tools.RegisterSendWsMessageTool(s, c)
		})
		env.Mock.ValidateAgainstSchema()
		env.Mock.On("CreateWsReplaySession", map[string]any{
			"createReplaySession": map[string]any{
				"session": map[string]any{"__typename": "ReplaySessionWs", "id": "session-1"}, "error": nil,
			},
		})
		env.Mock.On("StartWsReplayTask", map[string]any{
			"startReplayTask": map[string]any{"task": map[string]any{"id": "task-1"}, "error": nil},
		})
		env.Mock.On("SendWsReplayMessage", map[string]any{
			"sendReplayTaskMessage": map[string]any{
				"message": map[string]any{"__typename": "StreamWsMessage", "id": "8", "stream": map[string]any{"id": "4"}},
				"error":   nil,
			},
		})
		env.Mock.On("ListStreamWsMessages", map[string]any{
			"streamWsMessages": map[string]any{
				"edges": []any{
					map[string]any{"cursor": "m7", "node": map[string]any{"id": "7"}},
					map[string]any{"cursor": "m8", "node": map[string]any{"id": "8"}},
					map[string]any{"cursor": "m9", "node": map[string]any{"id": "9"}},
				},
				"pageInfo": map[string]any{"hasNextPage": false, "endCursor": "m9"},
			},
		})

		result := env.CallTool(t, "caido_send_ws_message", map[string]any{
			"requestSourceId": "101", "data": `{"op":"set"}`, "wait_ms": 1,
		})
		if result.IsError {
			t.Fatalf("tool failed: %v", result.Content)
		}
		output := testutil.UnmarshalToolResult[tools.SendWsMessageOutput](t, result)
		if output.StreamID != "4" || output.SentMessageID != "8" || output.SessionID != "session-1" || output.TaskID != "task-1" {
			t.Fatalf("unexpected output: %#v", output)
		}
		if len(output.ReplyMessageIDs) != 1 || output.ReplyMessageIDs[0] != "9" {
			t.Fatalf("reply IDs = %#v, want [9]", output.ReplyMessageIDs)
		}
		if got := env.Mock.LastVariables("SendWsReplayMessage")["data"]; got != base64.StdEncoding.EncodeToString([]byte(`{"op":"set"}`)) {
			t.Fatalf("sent frame data = %#v", got)
		}
		if got := env.Mock.LastVariables("CreateWsReplaySession")["requestSourceId"]; got != "101" {
			t.Fatalf("request source = %#v", got)
		}
	})

	t.Run("fails on task-in-progress union error", func(t *testing.T) {
		env := testutil.NewMCPTestEnv(t, func(s *mcp.Server, c *caido.Client) {
			tools.RegisterSendWsMessageTool(s, c)
		})
		env.Mock.On("CreateWsReplaySession", map[string]any{
			"createReplaySession": map[string]any{
				"session": map[string]any{"__typename": "ReplaySessionWs", "id": "session-1"}, "error": nil,
			},
		})
		env.Mock.On("StartWsReplayTask", map[string]any{
			"startReplayTask": map[string]any{
				"task": nil, "error": map[string]any{"__typename": "TaskInProgressUserError"},
			},
		})
		result := env.CallTool(t, "caido_send_ws_message", map[string]any{
			"requestSourceId": "101", "data": "test",
		})
		if !result.IsError {
			t.Fatal("expected task-in-progress error")
		}
	})

	t.Run("fails on send union error", func(t *testing.T) {
		env := testutil.NewMCPTestEnv(t, func(s *mcp.Server, c *caido.Client) {
			tools.RegisterSendWsMessageTool(s, c)
		})
		env.Mock.On("CreateWsReplaySession", map[string]any{
			"createReplaySession": map[string]any{
				"session": map[string]any{"__typename": "ReplaySessionWs", "id": "session-1"}, "error": nil,
			},
		})
		env.Mock.On("StartWsReplayTask", map[string]any{
			"startReplayTask": map[string]any{"task": map[string]any{"id": "task-1"}, "error": nil},
		})
		env.Mock.On("SendWsReplayMessage", map[string]any{
			"sendReplayTaskMessage": map[string]any{
				"message": nil, "error": map[string]any{"__typename": "UnknownIdUserError"},
			},
		})
		result := env.CallTool(t, "caido_send_ws_message", map[string]any{
			"requestSourceId": "101", "data": "test",
		})
		if !result.IsError {
			t.Fatal("expected send error")
		}
	})
}
