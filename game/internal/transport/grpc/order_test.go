package grpc

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	pb "game/proto/gateway/gen"
)

type pipeline struct {
	pb.GameService_ConnectServer
	ctx context.Context
	in  []*pb.GatewayMessage
	out []*pb.GameMessage
}

func (p *pipeline) Context() context.Context { return p.ctx }
func (p *pipeline) Recv() (*pb.GatewayMessage, error) {
	if len(p.in) == 0 {
		return nil, io.EOF
	}
	m := p.in[0]
	p.in = p.in[1:]
	return m, nil
}
func (p *pipeline) Send(m *pb.GameMessage) error { p.out = append(p.out, m); return nil }

// Send without waiting for any replies. Half-close must drain all accepted work.
func TestPipelinedMatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p := &pipeline{ctx: ctx}
	const matches = 24
	const moves = 40
	for step := 0; step < moves+3; step++ {
		for n := 0; n < matches; n++ {
			id := fmt.Sprint(n)
			m := &pb.GatewayMessage{GatewayId: "gw", RequestId: id}
			switch step {
			case 0, moves + 2:
				action := pb.ControlAction_CONTROL_ACTION_START
				if step > 0 {
					action = pb.ControlAction_CONTROL_ACTION_STOP
				}
				m.Body = &pb.GatewayMessage_GameControl{GameControl: &pb.GameControl{RoomId: id, InstanceId: id, Action: action}}
			case 1:
				m.Body = &pb.GatewayMessage_PlayerJoin{PlayerJoin: &pb.PlayerJoin{RoomId: id, InstanceId: id, UserId: "u"}}
			default:
				m.Body = &pb.GatewayMessage_PlayerAction{PlayerAction: &pb.PlayerAction{InstanceId: id, UserId: "u", ActionType: "move", Sequence: uint64(step - 1), Payload: []byte(`{"dx":1}`)}}
			}
			p.in = append(p.in, m)
		}
	}
	handler := NewGameHandler(nil, nil)
	if err := handler.Connect(p); err != nil {
		t.Fatal(err)
	}
	seen := map[string]uint64{}
	broadcasts := 0
	private := 0
	for _, m := range p.out {
		if a := m.GetActionResponse(); a != nil {
			seen[m.RequestId]++
			if !a.Accepted || a.Sequence != seen[m.RequestId] {
				t.Fatalf("out of order: %v", a)
			}
		}
		if b := m.GetBroadcast(); b != nil {
			if b.Topic == "privateStateUpdate" || b.Topic == "mapSnapshot" || b.Topic == "explorationUpdate" || b.Topic == "survivalUpdate" || b.Topic == "productionUpdate" {
				if len(b.TargetUserIds) != 1 || b.TargetUserIds[0] != "u" || b.ToAllPlayers {
					t.Fatalf("bad route %v", b)
				}
				private++
				continue
			}
			broadcasts++
		}
	}
	if len(p.out)-private != matches*(4+2*moves) || broadcasts != matches*(moves+1) || handler.instances.GetInstanceCount() != 0 {
		t.Fatalf("incomplete stream: %d messages, %d broadcasts", len(p.out), broadcasts)
	}
}

type brokenSender struct{ *pipeline }

func (brokenSender) Send(*pb.GameMessage) error { return io.ErrClosedPipe }

func TestSendFailureAtHalfClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	p := brokenSender{&pipeline{ctx: ctx, in: []*pb.GatewayMessage{{
		GatewayId: "gw", Body: &pb.GatewayMessage_PlayerAction{PlayerAction: &pb.PlayerAction{InstanceId: "missing"}},
	}}}}
	if err := NewGameHandler(nil, nil).Connect(p); err != io.ErrClosedPipe {
		t.Fatalf("send error lost: %v", err)
	}
}
