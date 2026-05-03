package proto

import (
	"encoding/json"
	"time"
)

// EventBatch is the wire shape posted by bae64d to bae64-server's /events
// endpoint. One batch carries entries from a single app's outbox.
type EventBatch struct {
	AppID  string           `json:"app_id"`
	Events []EventBatchItem `json:"events"`
}

type EventBatchItem struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}
