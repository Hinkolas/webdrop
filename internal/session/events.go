package session

import "time"

// Event is a message pushed to a connected peer over its SSE stream. Name is
// the SSE event name; Data is JSON-marshaled into the event payload.
type Event struct {
	Name string
	Data any
}

// Snapshot is the full observable state of a session. It is the payload of
// every "state" event and the first thing sent on any SSE connect, which
// makes EventSource reconnects idempotent: clients reduce from the snapshot
// and treat named events as edge triggers only.
type Snapshot struct {
	ID                string    `json:"sessionId"`
	FileName          string    `json:"fileName"`
	FileSize          int64     `json:"fileSize"`
	MimeType          string    `json:"mimeType"`
	State             State     `json:"state"`
	SenderConnected   bool      `json:"senderConnected"`
	ReceiverConnected bool      `json:"receiverConnected"`
	UploadStarted     bool      `json:"uploadStarted"`
	DownloadStarted   bool      `json:"downloadStarted"`
	BytesDelivered    int64     `json:"bytesDelivered"`
	FailReason        string    `json:"failReason,omitempty"`
	ExpiresAt         time.Time `json:"expiresAt"`
}

// ProgressData is the payload of "progress" events. Bytes counts data
// actually written to the receiver, not data accepted from the sender.
type ProgressData struct {
	Bytes int64 `json:"bytes"`
	Total int64 `json:"total"`
}

// RoleData is the payload of "peer-joined" / "peer-left" events.
type RoleData struct {
	Role Role `json:"role"`
}

// ReasonData is the payload of "failed" events.
type ReasonData struct {
	Reason string `json:"reason"`
}
