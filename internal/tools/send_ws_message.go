package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"time"

	gql "github.com/Khan/genqlient/graphql"
	caido "github.com/caido-community/sdk-go"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	wsReplayDefaultWait = 250
	wsReplayMaxWait     = 2000
	wsReplayPageSize    = 100
)

const createWsReplaySessionQuery = `
mutation CreateWsReplaySession($requestSourceId: ID!) {
	createReplaySession(input: {kind: WS, requestSource: {id: $requestSourceId}}) {
		session { ... on ReplaySessionWs { id } }
		error { __typename }
	}
}`

const startWsReplayTaskQuery = `
mutation StartWsReplayTask($sessionId: ID!) {
	startReplayTask(sessionId: $sessionId) {
		task { id }
		error { __typename }
	}
}`

const sendWsReplayMessageQuery = `
mutation SendWsReplayMessage($taskId: ID!, $data: Blob!) {
	sendReplayTaskMessage(task: $taskId, input: {ws: {direction: SERVER, format: TEXT, data: $data}}) {
		message { ... on StreamWsMessage { id stream { id } } }
		error { __typename }
	}
}`

type SendWsMessageInput struct {
	RequestSourceID string `json:"requestSourceId" jsonschema:"required,Recorded HTTP 101 request ID to replay"`
	Data            string `json:"data" jsonschema:"required,Text WebSocket frame body to send to the server"`
	WaitMS          int    `json:"wait_ms,omitempty" jsonschema:"Milliseconds to wait for replies (default 250, maximum 2000)"`
}

type SendWsMessageOutput struct {
	StreamID        string   `json:"streamId"`
	SentMessageID   string   `json:"sentMessageId"`
	ReplyMessageIDs []string `json:"replyMessageIds"`
	SessionID       string   `json:"sessionId"`
	TaskID          string   `json:"taskId"`
}

type wsReplayPayloadError struct {
	Typename string `json:"__typename"`
}

type createWsReplaySessionData struct {
	CreateReplaySession struct {
		Session *struct {
			ID string `json:"id"`
		} `json:"session"`
		Error *wsReplayPayloadError `json:"error"`
	} `json:"createReplaySession"`
}

type startWsReplayTaskData struct {
	StartReplayTask struct {
		Task *struct {
			ID string `json:"id"`
		} `json:"task"`
		Error *wsReplayPayloadError `json:"error"`
	} `json:"startReplayTask"`
}

type sendWsReplayMessageData struct {
	SendReplayTaskMessage struct {
		Message *struct {
			ID     string `json:"id"`
			Stream struct {
				ID string `json:"id"`
			} `json:"stream"`
		} `json:"message"`
		Error *wsReplayPayloadError `json:"error"`
	} `json:"sendReplayTaskMessage"`
}

func sendWsMessageHandler(
	client *caido.Client,
) func(context.Context, *mcp.CallToolRequest, SendWsMessageInput) (*mcp.CallToolResult, SendWsMessageOutput, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input SendWsMessageInput) (*mcp.CallToolResult, SendWsMessageOutput, error) {
		if input.RequestSourceID == "" || input.Data == "" {
			return nil, SendWsMessageOutput{}, fmt.Errorf("requestSourceId and data are required")
		}
		if input.WaitMS < 0 {
			return nil, SendWsMessageOutput{}, fmt.Errorf("wait_ms must not be negative")
		}
		wait := input.WaitMS
		if wait == 0 {
			wait = wsReplayDefaultWait
		}
		if wait > wsReplayMaxWait {
			wait = wsReplayMaxWait
		}

		var created createWsReplaySessionData
		if err := client.GraphQL.MakeRequest(ctx, &gql.Request{
			OpName: "CreateWsReplaySession", Query: createWsReplaySessionQuery,
			Variables: &struct {
				RequestSourceID string `json:"requestSourceId"`
			}{input.RequestSourceID},
		}, &gql.Response{Data: &created}); err != nil {
			return nil, SendWsMessageOutput{}, fmt.Errorf("create WebSocket replay session: %w", err)
		}
		if err := replayPayloadError("create WebSocket replay session", created.CreateReplaySession.Error); err != nil {
			return nil, SendWsMessageOutput{}, err
		}
		if created.CreateReplaySession.Session == nil || created.CreateReplaySession.Session.ID == "" {
			return nil, SendWsMessageOutput{}, fmt.Errorf("create WebSocket replay session returned no session")
		}
		sessionID := created.CreateReplaySession.Session.ID

		var started startWsReplayTaskData
		if err := client.GraphQL.MakeRequest(ctx, &gql.Request{
			OpName: "StartWsReplayTask", Query: startWsReplayTaskQuery,
			Variables: &struct {
				SessionID string `json:"sessionId"`
			}{sessionID},
		}, &gql.Response{Data: &started}); err != nil {
			return nil, SendWsMessageOutput{}, fmt.Errorf("start WebSocket replay task: %w", err)
		}
		if err := replayPayloadError("start WebSocket replay task", started.StartReplayTask.Error); err != nil {
			return nil, SendWsMessageOutput{}, err
		}
		if started.StartReplayTask.Task == nil || started.StartReplayTask.Task.ID == "" {
			return nil, SendWsMessageOutput{}, fmt.Errorf("start WebSocket replay task returned no task")
		}
		taskID := started.StartReplayTask.Task.ID

		var sent sendWsReplayMessageData
		if err := client.GraphQL.MakeRequest(ctx, &gql.Request{
			OpName: "SendWsReplayMessage", Query: sendWsReplayMessageQuery,
			Variables: &struct {
				TaskID string `json:"taskId"`
				Data   string `json:"data"`
			}{taskID, base64.StdEncoding.EncodeToString([]byte(input.Data))},
		}, &gql.Response{Data: &sent}); err != nil {
			return nil, SendWsMessageOutput{}, fmt.Errorf("send WebSocket message: %w", err)
		}
		if err := replayPayloadError("send WebSocket message", sent.SendReplayTaskMessage.Error); err != nil {
			return nil, SendWsMessageOutput{}, err
		}
		if sent.SendReplayTaskMessage.Message == nil || sent.SendReplayTaskMessage.Message.ID == "" || sent.SendReplayTaskMessage.Message.Stream.ID == "" {
			return nil, SendWsMessageOutput{}, fmt.Errorf("send WebSocket message returned no stream message")
		}
		message := sent.SendReplayTaskMessage.Message

		timer := time.NewTimer(time.Duration(wait) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, SendWsMessageOutput{}, ctx.Err()
		}

		replies, err := wsReplayReplies(ctx, client, message.Stream.ID, message.ID)
		if err != nil {
			return nil, SendWsMessageOutput{}, err
		}
		return nil, SendWsMessageOutput{
			StreamID: message.Stream.ID, SentMessageID: message.ID,
			ReplyMessageIDs: replies, SessionID: sessionID, TaskID: taskID,
		}, nil
	}
}

func replayPayloadError(operation string, payload *wsReplayPayloadError) error {
	if payload != nil {
		return fmt.Errorf("%s: %s", operation, payload.Typename)
	}
	return nil
}

func wsReplayReplies(ctx context.Context, client *caido.Client, streamID, sentID string) ([]string, error) {
	limit := wsReplayPageSize
	var after *string
	replies, found := []string{}, false
	for {
		page, err := client.Streams.ListWsMessages(ctx, streamID, &caido.ListWsMessagesOptions{First: &limit, After: after})
		if err != nil {
			return nil, fmt.Errorf("read WebSocket replay stream: %w", err)
		}
		for _, edge := range page.StreamWsMessages.Edges {
			if found {
				replies = append(replies, edge.Node.Id)
			} else if edge.Node.Id == sentID {
				found = true
			}
		}
		if !page.StreamWsMessages.PageInfo.HasNextPage {
			break
		}
		cursor := page.StreamWsMessages.PageInfo.EndCursor
		if cursor == nil || *cursor == "" {
			return nil, fmt.Errorf("read WebSocket replay stream: missing next cursor")
		}
		after = cursor
	}
	if !found {
		return nil, fmt.Errorf("sent WebSocket message %s was not found in stream %s", sentID, streamID)
	}
	return replies, nil
}

func RegisterSendWsMessageTool(server *mcp.Server, client *caido.Client) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "caido_send_ws_message", Title: "Send WebSocket Message",
		Description: `Replay a recorded HTTP 101 handshake, send one TEXT frame to the server, then return the sent frame ID and reply frame IDs. The original handshake headers and cookies are replayed. The frame body is not returned.`,
		Annotations: writeAnn(false, false, false),
	}, sendWsMessageHandler(client))
}
