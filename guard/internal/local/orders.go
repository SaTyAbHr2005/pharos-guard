package local

import (
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

// DeviceOrders is what the envelope with orders says about itself.
const DeviceOrders = "application/vnd.pharos.device-orders+json"

const (
	ordersNote    = "orders"
	ordersTime    = "2006-01-02T15:04:05.000Z"
	maxStops      = 1000
	maxWanted     = 50
	maxStopped    = 256 // characters of the name of an agent
	maxEvidence   = 72  // hours
	stopOfSession = "session"
	stopOfAgent   = "agent"
)

// Orders are what the server wants from this device (docs/contracts.md, section 14).
type Orders struct {
	IssuedAt       time.Time
	Stops          []Stop
	EvidenceHours  int
	EvidenceWanted []WantedEvidence

	envelope []byte
}

// Stop names one session or one agent that may do nothing any more. The other
// one of both is empty.
type Stop struct {
	StopID    string
	SessionID string
	Agent     string
}

// WantedEvidence asks for the full content behind one event.
type WantedEvidence struct {
	EvidenceID string `json:"evidence_id"`
	EventID    string `json:"event_id"`
}

// CheckOrders reads orders completely, or not at all. Whether they are newer than
// the last ones is for the caller, who knows those.
func (s Server) CheckOrders(data []byte) (*Orders, error) { return s.checkOrders(data, nil) }

// checkOrders also takes orders for one of the former IDs of this device.
func (s Server) checkOrders(data []byte, former []string) (*Orders, error) {
	if len(data) > maxFileSize {
		return nil, errors.New("the orders are too large")
	}
	keys, err := envelope.Keys(s.SigningKeys)
	if err != nil {
		return nil, err
	}
	payload, err := envelope.Open(DeviceOrders, data, keys)
	if err != nil {
		return nil, err
	}
	var found struct {
		TenantID string `json:"tenant_id"`
		DeviceID string `json:"device_id"`
		IssuedAt string `json:"issued_at"`
		Stops    []struct {
			StopID    string  `json:"stop_id"`
			Kind      string  `json:"kind"`
			SessionID *string `json:"session_id"`
			Agent     *string `json:"agent"`
		} `json:"stops"`
		EvidenceHours  *int             `json:"evidence_hours"`
		EvidenceWanted []WantedEvidence `json:"evidence_wanted"`
	}
	wrong := errors.New("the orders cannot be read")
	if err := json.Unmarshal(payload, &found); err != nil {
		return nil, wrong
	}
	if found.TenantID != s.TenantID || found.DeviceID != s.DeviceID && !slices.Contains(former, found.DeviceID) {
		return nil, errors.New("the orders are for another device")
	}
	at, err := time.Parse(ordersTime, found.IssuedAt)
	if err != nil || at.Format(ordersTime) != found.IssuedAt ||
		found.Stops == nil || len(found.Stops) > maxStops || found.EvidenceWanted == nil || len(found.EvidenceWanted) > maxWanted ||
		found.EvidenceHours == nil || *found.EvidenceHours < 0 || *found.EvidenceHours > maxEvidence {
		return nil, wrong
	}
	orders := &Orders{IssuedAt: at, EvidenceHours: *found.EvidenceHours, EvidenceWanted: found.EvidenceWanted, envelope: slices.Clone(data)}
	for _, one := range found.Stops {
		stop := Stop{StopID: one.StopID}
		switch {
		case !isID(one.StopID, "stp_"):
			return nil, wrong
		case one.Kind == stopOfSession && one.SessionID != nil && isID(*one.SessionID, "ses_") && one.Agent == nil:
			stop.SessionID = *one.SessionID
		case one.Kind == stopOfAgent && one.Agent != nil && isAgent(*one.Agent) && one.SessionID == nil:
			stop.Agent = *one.Agent
		default: // also a kind that is newer than this program
			return nil, errors.New("the orders hold a stop that this version of Pharos does not know")
		}
		orders.Stops = append(orders.Stops, stop)
	}
	for _, one := range found.EvidenceWanted {
		if !isID(one.EvidenceID, "evd_") || !isID(one.EventID, "evt_") {
			return nil, wrong
		}
	}
	return orders, nil
}

func isID(id, prefix string) bool { return strings.HasPrefix(id, prefix) && ids.Valid(id) }

// isAgent takes every name that the server takes. An agent chooses its own name, and
// a strange one must not make the device refuse all other stops as well.
func isAgent(name string) bool { return name != "" && utf8.RuneCountInString(name) <= maxStopped }

// SaveOrders keeps the newest orders as they came, with their signature.
func SaveOrders(folder string, orders *Orders) error {
	return SaveNote(folder, ordersNote, orders.envelope)
}

// ReadOrders checks the kept orders again. It returns nothing when there are none.
func ReadOrders(folder string, server Server) (*Orders, error) {
	data, err := ReadNote(folder, ordersNote)
	if err != nil || data == nil {
		return nil, err
	}
	orders, err := server.checkOrders(data, server.FormerDevices)
	if err != nil {
		return nil, errors.New(ordersNote + ".json: " + err.Error())
	}
	return orders, nil
}
