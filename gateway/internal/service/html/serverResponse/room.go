package serverresponse

type GetRoomInfoResponse struct {
	ActiveRoom     string            `json:"active_room_id"`
	Users          []string          `json:"user_ids"`
	RoomType       string            `json:"room_type"`
	GameMode       string            `json:"game_mode"`
	Teams          map[string]int32  `json:"teams"`
	MaximumSize    int32             `json:"maximum_size"`
	Status         string            `json:"status"`
	HostID         string            `json:"host_id"`
	Prepared       []string          `json:"prepared"`
	Swaps          map[string]string `json:"swaps"`
	Invites        []string          `json:"invites"`
	GameInstanceID string            `json:"game_instance_id"`
	Success        bool              `json:"success"`
	RoomID         []string          `json:"roomId"`
}

type CreateRoomResponse struct {
	RoomID string `json:"roomId"`
}

type JoinRoomResponse struct {
	Result bool `json:"result"`
}

type LeaveRoomResponse struct {
	Result bool `json:"result"`
}

type SetPreparationResponse struct {
	Status bool `json:"status"`
}

type StartGameResponse struct {
	Searching      bool   `json:"searching,omitempty"`
	Result         bool   `json:"result"`
	GameInstanceID string `json:"gameInstanceId,omitempty"`
}

type LobbyActionResponse struct {
	Result bool `json:"result"`
}
