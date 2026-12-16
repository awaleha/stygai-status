package snapshot

import "time"

type Snapshot struct {
	Schema      int           `json:"schema"`
	Seq         uint64        `json:"seq"`
	GeneratedAt time.Time     `json:"generated_at"`
	Version     string        `json:"version"`
	Ticker      []TickerStory `json:"ticker,omitempty"`
}

type TickerItem struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
	Tone  string `json:"tone,omitempty"` // ok, warn, alarm
}

type TickerStory struct {
	Key   string       `json:"key"`
	Label string       `json:"label"`
	Items []TickerItem `json:"items"`
}

func (s Snapshot) Empty() bool {
	return len(s.Ticker) == 0
}
