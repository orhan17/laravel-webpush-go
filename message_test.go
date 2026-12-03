package webpush

import (
	"encoding/json/v2"
	"strings"
	"testing"
	"time"
)

func TestThePayloadLeavesOutDeliveryOptions(t *testing.T) {
	m := Message{
		Title: "Invoice paid", Body: "Thanks!", RequireInteraction: true,
		Actions: []Action{{Title: "Open", Action: "open"}},
		Data:    map[string]string{"url": "/invoices/1"},
		TTL:     time.Hour, Urgency: UrgencyHigh, Topic: "invoices",
	}

	payload, err := m.payload()
	if err != nil {
		t.Fatal(err)
	}

	want := `{"title":"Invoice paid","body":"Thanks!","requireInteraction":true,"actions":[{"title":"Open","action":"open"}],"data":{"url":"/invoices/1"}}`
	if string(payload) != want {
		t.Errorf("the payload is\n%s\nwant\n%s", payload, want)
	}
}

func TestHeaders(t *testing.T) {
	for _, c := range []struct {
		message Message
		want    map[string]string
	}{
		{Message{}, map[string]string{"TTL": "2419200"}},
		{Message{TTL: DeliverNow}, map[string]string{"TTL": "0"}},
		{Message{TTL: 90 * time.Second, Urgency: UrgencyLow, Topic: "count"}, map[string]string{"TTL": "90", "Urgency": "low", "Topic": "count"}},
	} {
		got := c.message.headers()
		if len(got) != len(c.want) {
			t.Errorf("%+v: headers %v, want %v", c.message, got, c.want)
		}
		for name, value := range c.want {
			if got[name] != value {
				t.Errorf("%+v: %s is %q, want %q", c.message, name, got[name], value)
			}
		}
	}
}

// Queued notifications store the message as JSON, so the delivery options
// must survive the round trip.
func TestAMessageSurvivesTheQueue(t *testing.T) {
	m := Message{Title: "Hi", TTL: 90 * time.Second, Urgency: UrgencyHigh, Topic: "t"}

	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}

	var back Message
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Title != m.Title || back.TTL != m.TTL || back.Urgency != m.Urgency || back.Topic != m.Topic {
		t.Errorf("%s decodes to %+v", data, back)
	}
}

func TestValidate(t *testing.T) {
	for _, c := range []struct {
		name    string
		message Message
		want    string
	}{
		{"valid", Message{Title: "Hi", Dir: "rtl", Urgency: UrgencyVeryLow, Topic: "abc_-1", TTL: DeliverNow}, ""},
		{"too big", Message{Body: strings.Repeat("a", MaxPayload)}, "holds at most"},
		{"dir", Message{Dir: "up"}, "Dir"},
		{"urgency", Message{Urgency: "urgent"}, "Urgency"},
		{"negative TTL", Message{TTL: -time.Minute}, "TTL"},
		{"long topic", Message{Topic: strings.Repeat("a", 33)}, "Topic"},
		{"topic characters", Message{Topic: "a b"}, "Topic"},
		{"action", Message{Actions: []Action{{Title: "Open"}}}, "action"},
	} {
		err := c.message.Validate()
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want one about %q", c.name, err, c.want)
		}
	}
}
