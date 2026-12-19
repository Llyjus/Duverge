package game

import (
	"encoding/json"

	"gateway/internal/service/tcp/connection"
	pb "gateway/proto/game/gen"
)

type viewHeader struct {
	Revision uint64 `json:"revision"`
	Viewer   string `json:"viewer_id"`
	Target   string `json:"target_id,omitempty"`
}

// The server has already filtered the fields. Reject malformed or ambiguous
// destinations before dispatching to the current authenticated socket.
func deliverView(manager *connection.ConnectionManager, b *pb.Broadcast) {
	if b.ToAllPlayers || len(b.TargetUserIds) != 1 || b.InstanceId == "" {
		return
	}
	session, ok := manager.Get(b.TargetUserIds[0])
	if !ok || !session.WantsViews(b.InstanceId) {
		return
	}
	var update struct {
		viewHeader
		View json.RawMessage `json:"view"`
	}
	if json.Unmarshal(b.Payload, &update) != nil || update.Revision == 0 || update.Viewer == "" ||
		update.Target == "" || update.Viewer != b.TargetUserIds[0] || len(update.View) == 0 || update.View[0] != '{' ||
		(b.Topic == "privateStateUpdate") != (update.Viewer == update.Target) {
		return
	}
	session.QueueView(b.InstanceId, update.Target, update.Revision, viewFrames(b, update.viewHeader))
}

func viewFrames(b *pb.Broadcast, h viewHeader) [][]byte {
	if len(b.Payload) <= connection.MaxMessageSize {
		body := frame("", output{Type: b.Topic, Instance: b.InstanceId, State: b.Payload})
		if len(body) <= connection.MaxMessageSize {
			return [][]byte{body}
		}
	}
	// 32 KiB leaves space for base64 expansion and the envelope. Split the
	// original JSON bytes, including any multibyte characters crossing a boundary.
	const chunk = 32 * 1024
	count := (len(b.Payload) + chunk - 1) / chunk
	frames := make([][]byte, 0, count)
	for n := 0; n < count; n++ {
		part := struct {
			viewHeader
			Index int    `json:"index"`
			Total int    `json:"total"`
			Data  []byte `json:"data"`
		}{h, n, count, b.Payload[n*chunk : min(len(b.Payload), (n+1)*chunk)]}
		data, _ := json.Marshal(part)
		frames = append(frames, frame("", output{Type: b.Topic + "Part", Instance: b.InstanceId, State: data}))
	}
	return frames
}

// Map messages are always addressed to exactly one viewer. They do not
// share the player's inventory revision or a foreign view target.
func deliverMap(manager *connection.ConnectionManager, b *pb.Broadcast) {
	if b.ToAllPlayers || len(b.TargetUserIds) != 1 || b.InstanceId == "" {
		return
	}
	user := b.TargetUserIds[0]
	s, ok := manager.Get(user)
	if !ok || !s.WantsViews(b.InstanceId) {
		return
	}
	var update struct {
		viewHeader
		Base   uint64            `json:"base_revision"`
		Tiles  []json.RawMessage `json:"tiles"`
		Hidden []json.RawMessage `json:"hidden"`
	}
	if json.Unmarshal(b.Payload, &update) != nil || update.Viewer != user || user == "" || update.Target != "" || update.Revision <= update.Base {
		return
	}
	if (b.Topic == "mapSnapshot") != (update.Base == 0) || (b.Topic == "fogUpdate") != (len(update.Hidden) > 0) || (len(update.Tiles) == 0 && len(update.Hidden) == 0) {
		return
	}
	s.QueueMap(b.InstanceId, update.Base, update.Revision, viewFrames(b, update.viewHeader))
}

func deliverPersonal(manager *connection.ConnectionManager, b *pb.Broadcast) {
	if b.ToAllPlayers || len(b.TargetUserIds) != 1 || b.InstanceId == "" {
		return
	}
	user := b.TargetUserIds[0]
	s, ok := manager.Get(user)
	if !ok || user == "" || !s.WantsViews(b.InstanceId) {
		return
	}
	var h viewHeader
	if json.Unmarshal(b.Payload, &h) != nil || h.Viewer != user || h.Target != "" || h.Revision == 0 {
		return
	}
	switch b.Topic {
	case "explorationUpdate":
		s.QueueExploration(b.InstanceId, h.Revision, viewFrames(b, h))
	case "resourceClaimed":
		s.QueueClaim(b.InstanceId, h.Revision, viewFrames(b, h))
	case "spectatorUpdate":
		if !s.AuthStatus || !validSpectatorUpdate(b.Payload) {
			return
		}
		s.QueueSpectator(b.InstanceId, h.Revision, viewFrames(b, h))
	case "tradeUpdate", "tradeResult":
		if !s.AuthStatus || !validTradeUpdate(b.Topic, b.Payload) {
			return
		}
		if b.Topic == "tradeUpdate" {
			s.QueueTrade(b.InstanceId, h.Revision, viewFrames(b, h))
		} else {
			s.QueueTradeResult(b.InstanceId, h.Revision, viewFrames(b, h))
		}
	case "contactUpdate":
		if !s.AuthStatus || !validContactUpdate(b.Payload, user) {
			return
		}
		s.QueueContacts(b.InstanceId, h.Revision, viewFrames(b, h))
	case "productionUpdate":
		s.QueueProduction(b.InstanceId, h.Revision, viewFrames(b, h))
	case "survivalUpdate":
		s.QueueSurvival(b.InstanceId, h.Revision, viewFrames(b, h))
	}
}

// A stop clears the spectator panel and must never carry a private snapshot.
func validSpectatorUpdate(payload []byte) bool {
	var update struct {
		Watching *string         `json:"watching_id"`
		Target   json.RawMessage `json:"target_id"`
	}
	if json.Unmarshal(payload, &update) != nil || update.Watching == nil || update.Target != nil {
		return false
	}
	if *update.Watching != "" {
		return true
	}
	var fields map[string]json.RawMessage
	return json.Unmarshal(payload, &fields) == nil && len(fields) == 3
}
