package chat

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type presence struct {
	User       string `json:"user_id"`
	Status     string `json:"status"`
	Room       string `json:"room_id"`
	Connection string `json:"connection_status"`
}

func (p *presence) read(value any, user string) bool {
	raw, ok := value.(string)
	if !ok || json.Unmarshal([]byte(raw), p) != nil || (p.User != "" && p.User != user) || p.Connection == "disconnected" {
		return false
	}
	switch p.Status {
	case "in_lobby":
		return p.Room == ""
	case "in_room", "in_game":
		return p.Room != ""
	default:
		return false
	}
}

func privateChat(ctx context.Context, db *redis.Client, manager *connection.ConnectionManager, sender *connection.Session, msg protocol.PrivateChatMessage) error {
	// Client timestamps and IDs never determine ordering or ownership.
	msg.SentAt = time.Now().UnixMilli()
	msg.MessageID = uuid.NewString()
	if len(msg.Content) > 8192 || strings.TrimSpace(msg.Content) == "" || sender.UserID == msg.To && msg.IDKind == "" {
		return protocol.ErrInvalidMessage
	}
	if msg.Type != "text" && msg.Type != "emoji" && msg.Type != "room_invite" {
		return protocol.ErrInvalidMessage
	}
	if db == nil || sender.ConnectionID == "" {
		return protocol.ErrForbidden
	}
	from := sender.UserID
	if msg.IDKind != "" {
		if msg.IDKind != "player" || !publicID.MatchString(msg.To) {
			return protocol.ErrInvalidMessage
		}
		if manager.Identities == nil || !sender.AuthStatus {
			return protocol.ErrForbidden
		}
		to, err := manager.Identities.ResolveAccountID(ctx, msg.To)
		if err != nil || to == "" || to == sender.UserID {
			return protocol.ErrForbidden
		}
		from, err = manager.Identities.ResolvePlayerID(ctx, sender.UserID)
		if err != nil || !publicID.MatchString(from) {
			return protocol.ErrForbidden
		}
		msg.To = to
	}
	invite := isInvitation(msg.Type, msg.Content)
	if invite && (msg.Type == "emoji" || !invitationPattern.MatchString(msg.Content)) {
		return protocol.ErrInvalidMessage
	}
	// Discover only the room key here. The MGET below authorizes the
	// operation from a single snapshot, including the sender's status.
	senderKey := "user_status:" + sender.UserID
	hint, err := db.Get(ctx, senderKey).Result()
	if err == redis.Nil {
		return protocol.ErrForbidden
	}
	if err != nil {
		return err
	}
	var initial presence
	if !initial.read(hint, sender.UserID) {
		return protocol.ErrForbidden
	}
	keys := []string{"session_account:" + sender.UserID, senderKey, "user_status:" + msg.To, "session_account:" + msg.To}
	if initial.Status == "in_game" {
		keys = append(keys, "room:"+initial.Room)
	}
	values, err := db.MGet(ctx, keys...).Result()
	if err != nil {
		return err
	}
	current, ok := manager.Get(sender.UserID)
	if !ok || current != sender || values[0] != "session:"+sender.ConnectionID || values[1] != hint {
		return protocol.ErrForbidden
	}
	save := func() error {
		if manager.PersistPrivate == nil {
			return protocol.ErrForbidden
		}
		return manager.PersistPrivate(ctx, msg.MessageID, sender.UserID, msg.To, msg.Type, msg.Content, msg.SentAt)
	}
	var target presence
	if !target.read(values[2], msg.To) {
		// Offline users can collect one-to-one messages on the next history pull.
		// Never bypass an active match or a malformed presence record.
		if !invite && initial.Status != "in_game" && values[3] == nil &&
			(values[2] == nil || (target.Connection == "disconnected" && (target.User == "" || target.User == msg.To) && (target.Status == "in_lobby" || target.Status == "in_room"))) {
			return save()
		}
		return protocol.ErrForbidden
	}

	if initial.Status != "in_game" && target.Status != "in_game" {
		session, ok := manager.Get(msg.To)
		if !ok {
			if !invite {
				return save()
			}
			return protocol.ErrNotFound
		}
		if values[3] != "session:"+session.ConnectionID {
			return protocol.ErrForbidden
		}
		body, err := protocol.MarshalChatPost(protocol.ChatPost{MessageID: msg.MessageID, SentAt: msg.SentAt, SenderID: from, IDKind: msg.IDKind, Type: msg.Type, Content: msg.Content})
		if err != nil {
			return err
		}
		if invite {
			if !sender.AuthStatus || !session.AuthStatus || sender.UserID == msg.To || initial.Status != "in_room" || target.Status != "in_lobby" {
				return protocol.ErrForbidden
			}
			parts := invitationPattern.FindStringSubmatch(msg.Content)
			if initial.Room != parts[2] {
				return protocol.ErrForbidden
			}
			return sendInvitation(ctx, db, sender.UserID, session, parts[1], parts[2], keys, values, body, save)
		}
		if err := save(); err != nil {
			return err
		}
		// A disconnected socket can catch up from durable history.
		_ = session.WriteMessage(body)
		return nil
	}
	if invite || msg.IDKind != "" || initial.Status != "in_game" || target.Status != "in_game" || initial.Room != target.Room ||
		manager.ContactChat == nil || msg.To == sender.UserID {
		return protocol.ErrForbidden
	}
	var room struct {
		ID       string   `json:"roomId"`
		Status   string   `json:"status"`
		Instance string   `json:"gameInstanceId"`
		Users    []string `json:"userIds"`
		Offline  []string `json:"disconnectedUserIds"`
	}
	raw, ok := values[4].(string)
	if !ok || json.Unmarshal([]byte(raw), &room) != nil || room.ID != initial.Room || room.Status != "in_game" ||
		!sender.Joined(room.Instance) {
		return protocol.ErrForbidden
	}
	for _, user := range []string{sender.UserID, msg.To} {
		if !slices.Contains(room.Users, user) || slices.Contains(room.Offline, user) {
			return protocol.ErrForbidden
		}
	}
	return manager.ContactChat(ctx, sender, room.Instance, msg)
}

var publicID = regexp.MustCompile(`^[1-9][0-9]{11}$`)
var invitationPattern = regexp.MustCompile(`^Duverge:room:1:(custom|match|ranked|league):([1-9][0-9]{4})$`)

func isInvitation(kind, content string) bool {
	return kind == "room_invite" || strings.HasPrefix(strings.TrimSpace(content), "Duverge:room:")
}

func sendInvitation(ctx context.Context, db *redis.Client, sender string, target *connection.Session, kind, code string, keys []string, snapshot []any, body []byte, save func() error) error {
	const ttl = 30 * time.Second
	roomKey := "room:" + code
	key := "invite:v1:" + code + ":" + target.UserID
	sent := "invite:sent:v1:" + code + ":" + sender
	watched := append(keys, roomKey, key)
	err := db.Watch(ctx, func(tx *redis.Tx) error {
		values, err := tx.MGet(ctx, watched...).Result()
		if err != nil {
			return err
		}
		// Reject status or session changes between authorization and issuance.
		if !slices.Equal(values[:len(keys)], snapshot) || values[len(keys)+1] != nil {
			return protocol.ErrForbidden
		}
		var room struct {
			ID      string   `json:"roomId"`
			Kind    string   `json:"room_type"`
			Status  string   `json:"status"`
			Host    string   `json:"hosterId"`
			Users   []string `json:"userIds"`
			Invites []string `json:"invites"`
			Offline []string `json:"disconnectedUserIds"`
			Maximum int      `json:"maximumSize"`
		}
		raw, ok := values[len(keys)].(string)
		if !ok || json.Unmarshal([]byte(raw), &room) != nil || room.ID != code || room.Kind != kind ||
			room.Status != "waiting" || len(room.Users) >= room.Maximum || !slices.Contains(room.Users, sender) ||
			slices.Contains(room.Offline, sender) || slices.Contains(room.Users, target.UserID) ||
			kind == "league" && (room.Host != sender || !slices.Contains(room.Invites, target.UserID)) {
			return protocol.ErrForbidden
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, key, sender, ttl)
			pipe.SAdd(ctx, sent, target.UserID)
			pipe.Expire(ctx, sent, ttl)
			return nil
		})
		return err
	}, watched...)
	if err != nil {
		return err
	}
	if err = save(); err == nil {
		err = target.WriteMessage(body)
	}
	if err != nil {
		// A failed socket write must not leave an undelivered invitation usable.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		db.Eval(cleanup, `if redis.call("GET", KEYS[1]) == ARGV[1] then
    redis.call("DEL", KEYS[1])
    redis.call("SREM", KEYS[2], ARGV[2])
  end`, []string{key, sent}, sender, target.UserID)
	}
	return err
}
