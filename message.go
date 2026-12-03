package webpush

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Urgency tells the push service how soon the device should get a message,
// so a phone on low battery may hold back low-urgency messages.
type Urgency string

// The urgencies RFC 8030 defines.
const (
	UrgencyVeryLow Urgency = "very-low"
	UrgencyLow     Urgency = "low"
	UrgencyNormal  Urgency = "normal"
	UrgencyHigh    Urgency = "high"
)

const (
	// DefaultTTL is how long the push service keeps a message for a device
	// that is offline when the message's TTL is zero: four weeks, as in
	// Laravel's package.
	DefaultTTL = 4 * 7 * 24 * time.Hour
	// DeliverNow as a message's TTL sends TTL: 0, so the push service drops
	// the message unless it can deliver it right away.
	DeliverNow time.Duration = -1
)

// Message is a Web Push notification. The fields up to Data are the JSON
// payload your service worker receives and passes to showNotification; TTL,
// Urgency and Topic tell the push service how to deliver it.
type Message struct {
	Title              string   `json:"title,omitzero"`
	Body               string   `json:"body,omitzero"`
	Icon               string   `json:"icon,omitzero"`
	Image              string   `json:"image,omitzero"`
	Badge              string   `json:"badge,omitzero"`
	Dir                string   `json:"dir,omitzero"`
	Lang               string   `json:"lang,omitzero"`
	Tag                string   `json:"tag,omitzero"`
	Renotify           bool     `json:"renotify,omitzero"`
	RequireInteraction bool     `json:"requireInteraction,omitzero"`
	Vibrate            []int    `json:"vibrate,omitzero"`
	Actions            []Action `json:"actions,omitzero"`
	// Data is any JSON value, such as the URL to open on click.
	Data any `json:"data,omitzero"`

	// TTL is how long the push service keeps the message for a device that
	// is offline. Zero means DefaultTTL, and DeliverNow means no time at all.
	TTL time.Duration `json:"-"`
	// Urgency is the message's urgency. Empty sends none, which push
	// services treat as normal.
	Urgency Urgency `json:"urgency,omitzero"`
	// Topic replaces a message with the same topic that the push service
	// still holds for an offline device, such as an older unread count. It
	// holds at most 32 characters from the URL-safe base64 alphabet.
	Topic string `json:"topic,omitzero"`
}

// Action is a button on the notification. The service worker's
// notificationclick event receives its Action.
type Action struct {
	Title  string `json:"title"`
	Action string `json:"action"`
	Icon   string `json:"icon,omitzero"`
}

// Validate checks the message before it is sent or queued, so a message the
// push service would refuse fails where it is built.
func (m Message) Validate() error {
	payload, err := m.payload()
	if err != nil {
		return err
	}
	if len(payload) > MaxPayload {
		return fmt.Errorf("webpush: the message's payload is %d bytes, but a push message holds at most %d", len(payload), MaxPayload)
	}

	switch m.Dir {
	case "", "auto", "ltr", "rtl":
	default:
		return fmt.Errorf("webpush: the message's Dir is %q, but it must be auto, ltr or rtl", m.Dir)
	}

	switch m.Urgency {
	case "", UrgencyVeryLow, UrgencyLow, UrgencyNormal, UrgencyHigh:
	default:
		return fmt.Errorf("webpush: the message's Urgency is %q, but it must be very-low, low, normal or high", m.Urgency)
	}

	if m.TTL < 0 && m.TTL != DeliverNow {
		return errors.New("webpush: the message's TTL is negative; use webpush.DeliverNow for a message that must not wait")
	}

	if len(m.Topic) > 32 {
		return fmt.Errorf("webpush: the message's Topic is %d characters, but it holds at most 32", len(m.Topic))
	}
	for _, c := range m.Topic {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return fmt.Errorf("webpush: the message's Topic %q may only hold letters, digits, - and _", m.Topic)
		}
	}

	for _, action := range m.Actions {
		if action.Title == "" || action.Action == "" {
			return errors.New("webpush: every action needs a Title and an Action")
		}
	}

	return nil
}

// messageFields is Message without its methods, so the JSON methods below
// can encode its fields without calling themselves.
type messageFields Message

// wireMessage is the JSON of a Message. encoding/json/v2 has no default
// representation for a time.Duration, so the TTL goes as nanoseconds.
type wireMessage struct {
	messageFields
	TTL int64 `json:"ttl,omitzero"`
}

// MarshalJSON encodes the message for a queued notification.
func (m Message) MarshalJSON() ([]byte, error) {
	return json.Marshal(wireMessage{messageFields(m), int64(m.TTL)})
}

// UnmarshalJSON decodes a message that MarshalJSON encoded.
func (m *Message) UnmarshalJSON(data []byte) error {
	var wire wireMessage
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}

	*m = Message(wire.messageFields)
	m.TTL = time.Duration(wire.TTL)

	return nil
}

// payload is the JSON the service worker receives: the message without its
// delivery options, which omitzero then leaves out.
func (m Message) payload() ([]byte, error) {
	m.TTL, m.Urgency, m.Topic = 0, "", ""

	payload, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("webpush: the message doesn't encode as JSON: %w", err)
	}

	return payload, nil
}

// headers are the delivery headers RFC 8030 defines.
func (m Message) headers() map[string]string {
	ttl := m.TTL
	switch {
	case ttl == 0:
		ttl = DefaultTTL
	case ttl == DeliverNow:
		ttl = 0
	}

	headers := map[string]string{"TTL": strconv.FormatInt(int64(ttl/time.Second), 10)}
	if m.Urgency != "" {
		headers["Urgency"] = string(m.Urgency)
	}
	if m.Topic != "" {
		headers["Topic"] = m.Topic
	}

	return headers
}
