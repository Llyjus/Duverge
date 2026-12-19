package entity

type Room struct {
	Parties    []Room            `json:"parties,omitempty"`
	ActiveRoom string            `json:"active_room_id,omitempty"`
	Swaps      map[string]string `json:"swaps,omitempty"`
	Invites    []string          `json:"invites,omitempty"`
	Kind       string            `json:"room_type,omitempty"`
	Mode       string            `json:"game_mode,omitempty"`
	Teams      map[string]int32  `json:"teams,omitempty"`
	// 5 digit unique code
	RoomID              string   `json:"roomId"`
	MaximumSize         int64    `json:"maximumSize"`
	UserIDs             []string `json:"userIds"`
	DisconnectedUserIDs []string `json:"disconnectedUserIds,omitempty"`
	HosterID            string   `json:"hosterId"`
	Prepared            []string `json:"prepared"`
	Status              string   `json:"status"`
	GameInstanceID      string   `json:"gameInstanceId,omitempty"`
}

// game can be started when all users are prepared
const (
	// status: "waiting", "in_game", "finished"
	RoomStatusWaiting  = "waiting"
	RoomStatusInGame   = "in_game"
	RoomStatusFinished = "finished"
)
