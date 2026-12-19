package game

import (
	"context"
	"encoding/json"
	"errors"
	gameclient "gateway/internal/client/game"
	"gateway/internal/roster"
	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
	pb "gateway/proto/game/gen"
	"github.com/redis/go-redis/v9"
	"slices"
)

type input struct {
	PrivateUpdates bool            `json:"private_updates"`
	Type           string          `json:"type"`
	Room           string          `json:"room_id"`
	Instance       string          `json:"instance_id"`
	Sequence       uint64          `json:"sequence"`
	Action         string          `json:"action_type"`
	Payload        json.RawMessage `json:"payload"`
}
type output struct {
	Type     string          `json:"type"`
	Instance string          `json:"instance_id"`
	Accepted *bool           `json:"accepted,omitempty"`
	Sequence uint64          `json:"sequence,omitempty"`
	Error    string          `json:"error,omitempty"`
	State    json.RawMessage `json:"state,omitempty"`
}

func frame(request string, data output) []byte {
	raw, _ := json.Marshal(data)
	body, _ := json.Marshal(protocol.Message{Version: protocol.Version, RequestID: request, Type: "game", Data: raw})
	return body
}

// Bind installs both directions before starting the shared stream.
func Bind(manager *connection.ConnectionManager, store *redis.Client, client *gameclient.Client) {
	bindContactChat(manager, client)
	client.OnBroadcast = func(b *pb.Broadcast) {
		switch b.Topic {
		case "contactChat":
			deliverContactChat(manager, b)
			return
		case "gameSettlement":
			deliverSettlement(manager, b)
			return
		case "explorationUpdate", "survivalUpdate", "productionUpdate", "contactUpdate", "tradeUpdate", "tradeResult", "spectatorUpdate", "resourceClaimed":
			deliverPersonal(manager, b)
			return
		case "mapSnapshot", "mapUpdate", "fogUpdate":
			deliverMap(manager, b)
			return
		}
		if b.Topic == "privateStateUpdate" || b.Topic == "playerViewUpdate" {
			deliverView(manager, b)
			return
		}
		var snapshot struct {
			Revision uint64 `json:"revision"`
		}
		if b.Topic != "gameStateUpdate" || json.Unmarshal(b.Payload, &snapshot) != nil || snapshot.Revision == 0 {
			return
		}
		body := frame("", output{Type: b.Topic, Instance: b.InstanceId, State: b.Payload})
		for _, user := range b.TargetUserIds {
			if s, ok := manager.Get(user); ok {
				s.QueueGame(body, b.InstanceId, snapshot.Revision)
			}
		}
	}
	manager.Game = func(ctx context.Context, s *connection.Session, msg protocol.Message) error {
		var in input
		if json.Unmarshal(msg.Data, &in) != nil || in.Room == "" || (in.Instance == "" && in.Type != "playerJoin" && in.Type != "mapPreview") || len(in.Room) > 64 || len(in.Instance) > 128 || len(msg.RequestID) > 128 {
			return errors.New("invalid game request")
		}
		current, ok := manager.Get(s.UserID)
		if !ok || current != s {
			return errors.New("inactive connection")
		}
		var join *pb.PlayerJoin
		var action *pb.PlayerAction
		switch in.Type {
		case "mapPreview":
			join = &pb.PlayerJoin{UserId: s.UserID, RoomId: in.Room, InstanceId: in.Instance, InitialData: []byte("mapPreview")}
		case "playerJoin":
			join = &pb.PlayerJoin{UserId: s.UserID, RoomId: in.Room, InstanceId: in.Instance}
		case "playerReconnect":
		// JWT identity and current membership are checked by Gateway.
		case "playerAction":
			if in.Action == "contactChat" || in.Action == "checkContact" {
				return protocol.ErrForbidden
			}
			if !s.Joined(in.Instance) {
				return errors.New("join required")
			}
			action = &pb.PlayerAction{UserId: s.UserID, InstanceId: in.Instance, Sequence: in.Sequence, ActionType: in.Action, Payload: in.Payload}
		default:
			return errors.New("unsupported game message")
		}
		var room struct {
			Status   string   `json:"status"`
			Instance string   `json:"gameInstanceId"`
			Users    []string `json:"userIds"`
		}
		// One Redis snapshot prevents a session takeover between authorization reads.
		keys := []string{"room:" + in.Room}
		if manager.Claim != nil {
			keys = append(keys, "session_account:"+s.UserID)
		}
		values, err := store.MGet(ctx, keys...).Result()
		if err != nil {
			return errors.New("game authorization unavailable")
		}
		raw, ok := values[0].(string)
		if !ok || json.Unmarshal([]byte(raw), &room) != nil || room.Status != "in_game" || room.Instance == "" || (in.Instance != "" && room.Instance != in.Instance) || !slices.Contains(room.Users, s.UserID) {
			return errors.New("not a member of this active game")
		}
		if join != nil {
			in.Instance = room.Instance
			join.InstanceId = room.Instance
		}
		if manager.Claim != nil && (s.ConnectionID == "" || values[1] != "session:"+s.ConnectionID) {
			return errors.New("inactive connection")
		}
		if action != nil && action.ActionType == "submitLoadout" {
			payload, err := roster.ResolveLoadout(ctx, store, s.UserID, action.Payload)
			if err != nil {
				return err
			}
			action.Payload = payload
		}
		deliver := func(reply *pb.GameMessage) {
			out := output{Instance: in.Instance}
			joined := false
			if j := reply.GetJoinResponse(); j != nil {
				out.Type = "joinResponse"
				if in.Type == "playerReconnect" {
					out.Type = "reconnectResponse"
				}
				out.Accepted = &j.Accepted
				out.Error = j.ErrorMessage
				out.State = j.InitialState
				if in.Type == "mapPreview" {
					out.Type = "mapPreviewResponse"
				} else {
					joined = j.Accepted
				}
			} else {
				a := reply.GetActionResponse()
				out.Type = "actionResponse"
				out.Sequence = a.Sequence
				out.Accepted = &a.Accepted
				out.Error = a.ErrorMessage
			}
			body := frame(msg.RequestID, out)
			if joined {
				s.QueueJoin(body, in.Instance, in.PrivateUpdates)
			} else {
				s.QueueGame(body, in.Instance, 0)
			}
		}
		if in.Type == "playerReconnect" {
			err = client.Reconnect(ctx, s.UserID, in.Instance, deliver)
		} else {
			err = client.Player(ctx, join, action, deliver)
		}
		if err != nil {
			return errors.New("game stream unavailable")
		}
		return nil
	}
}
