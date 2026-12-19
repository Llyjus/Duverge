package grpc

import (
	"game/internal/instance"
	"game/internal/production"
	"game/internal/technology"
	"game/internal/trade"
	pb "game/proto/gateway/gen"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *GameHandler) player(s *GatewayStream, m *pb.GatewayMessage) error {
	reply := &pb.GameMessage{RequestId: m.RequestId, ProtocolVersion: m.ProtocolVersion, SentAt: timestamppb.Now()}
	var update instance.Update
	var id string
	if resume := m.GetPlayerReconnect(); resume != nil {
		id = resume.InstanceId
		i, err := h.instances.GetInstance(id)
		if err == nil {
			update, err = i.Reconnect(s.gatewayID, resume.UserId)
		}
		r := &pb.JoinResponse{InstanceId: id, UserId: resume.UserId, Accepted: err == nil, InitialState: update.State}
		if err != nil {
			r.ErrorCode = pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION
			r.ErrorMessage = err.Error()
		}
		reply.Body = &pb.GameMessage_JoinResponse{JoinResponse: r}
	} else if j := m.GetPlayerJoin(); j != nil {
		id = j.InstanceId
		i, err := h.instances.GetInstance(id)
		if err == nil {
			if string(j.InitialData) == "mapPreview" {
				update.State, err = i.MapPreview(j.RoomId)
			} else {
				update, err = i.Join(s.gatewayID, j.RoomId, j.UserId)
			}
		}
		r := &pb.JoinResponse{InstanceId: id, UserId: j.UserId, Accepted: err == nil, InitialState: update.State}
		if err != nil {
			r.ErrorCode = pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION
			r.ErrorMessage = err.Error()
		}
		reply.Body = &pb.GameMessage_JoinResponse{JoinResponse: r}
	} else {
		a := m.GetPlayerAction()
		id = a.InstanceId
		i, err := h.instances.GetInstance(id)
		if err == nil {
			if a.ActionType == "pickHero" || a.ActionType == "confirmHero" || a.ActionType == "submitLoadout" {
				update, err = i.DraftAction(s.gatewayID, a.UserId, a.Sequence, a.ActionType, a.Payload)
			} else if a.ActionType == "contactChat" || a.ActionType == "checkContact" {
				err = h.contactChat(s, i, a)
			} else if trade.IsAction(a.ActionType) {
				var command trade.Action
				command, err = trade.ParseAction(a.ActionType, a.Payload)
				if err == nil {
					update, err = i.TradeAction(s.gatewayID, a.UserId, a.Sequence, a.ActionType, command)
				}
			} else if a.ActionType == "spectate" || a.ActionType == "stopSpectating" {
				update, err = i.Spectate(s.gatewayID, a.UserId, a.Sequence, a.ActionType, a.Payload)
			} else if a.ActionType == "attackBase" {
				update, err = i.AttackBase(s.gatewayID, a.UserId, a.Sequence, a.Payload)
			} else if a.ActionType == "deployBattle" || a.ActionType == "confirmBattle" || a.ActionType == "abandonBattle" {
				update, err = i.BattleAction(s.gatewayID, a.UserId, a.Sequence, a.ActionType, a.Payload)
			} else if a.ActionType == technology.UpgradeAction || a.ActionType == technology.MutationAction {
				var action technology.Action
				action, err = technology.ParseAction(a.ActionType, a.Payload)
				if err == nil {
					if a.ActionType == technology.MutationAction {
						update, err = i.UseManaStone(s.gatewayID, a.UserId, a.Sequence)
					} else {
						update, err = i.UpgradeWithCatalyst(s.gatewayID, a.UserId, a.Sequence, action.Level, action.Material, action.CatalystID)
					}
				}
			} else if production.IsAction(a.ActionType) {
				update, err = i.ProductionAction(s.gatewayID, a.UserId, a.Sequence, a.ActionType, a.Payload)
			} else if a.ActionType == "explore" {
				update, err = i.Explore(s.gatewayID, a.UserId, a.Sequence, a.Payload)
			} else if a.ActionType == "assignWater" {
				update, err = i.AssignWater(s.gatewayID, a.UserId, a.Sequence, a.Payload)
			} else if a.ActionType == "recruit" {
				update, err = i.Recruit(s.gatewayID, a.UserId, a.Sequence, a.Payload)
			} else {
				update, err = i.Move(s.gatewayID, a.UserId, a.Sequence, a.ActionType, a.Payload)
			}
		}
		r := &pb.ActionResponse{InstanceId: id, UserId: a.UserId, Sequence: a.Sequence, Accepted: err == nil}
		if err != nil {
			r.ErrorCode = pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION
			r.ErrorMessage = err.Error()
		}
		reply.Body = &pb.GameMessage_ActionResponse{ActionResponse: r}
	}
	sendErr := s.Send(reply)
	// A failed reply does not undo a committed move. Other gateways still need the snapshot.
	for gw, users := range update.Targets {
		h.completions.mu.Lock()
		target := h.completions.streams[gw]
		h.completions.mu.Unlock()
		if target == nil {
			continue
		}
		b := &pb.Broadcast{InstanceId: id, TargetUserIds: users, Topic: "gameStateUpdate", Payload: update.State}
		err := target.Send(&pb.GameMessage{ProtocolVersion: m.ProtocolVersion, SentAt: timestamppb.Now(), Body: &pb.GameMessage_Broadcast{Broadcast: b}})
		if err != nil && target == s {
			sendErr = err
		}
	}
	if r := reply.GetJoinResponse(); sendErr == nil && r.GetAccepted() && string(m.GetPlayerJoin().GetInitialData()) != "mapPreview" {
		if match, err := h.instances.GetInstance(id); err == nil {
			match.EnableViews(r.UserId, s.gatewayID, h.sendView)
		}
	}
	if a := m.GetPlayerAction(); a != nil && a.ActionType == "submitLoadout" && reply.GetActionResponse().GetAccepted() {
		// The initial join happened before player views existed.
		if match, err := h.instances.GetInstance(id); err == nil {
			for gw, users := range update.Targets {
				for _, u := range users {
					match.EnableViews(u, gw, h.sendView)
				}
			}
		}
	}
	return sendErr
}

func (h *GameHandler) sendView(d instance.Delivery) {
	h.completions.mu.Lock()
	target := h.completions.streams[d.Gateway]
	h.completions.mu.Unlock()
	if target == nil {
		return
	}
	b := &pb.Broadcast{InstanceId: d.Instance, TargetUserIds: []string{d.Viewer}, Topic: d.Topic, Payload: d.Payload}
	if err := target.Send(&pb.GameMessage{ProtocolVersion: 1, SentAt: timestamppb.Now(), Body: &pb.GameMessage_Broadcast{Broadcast: b}}); err != nil && h.logger != nil {
		h.logger.Warn("failed to deliver player view", "instance", d.Instance, "error", err)
	}
}
