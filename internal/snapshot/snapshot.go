package snapshot

import "time"

type Snapshot struct {
	Schema      int           `json:"schema"`
	Seq         uint64        `json:"seq"`
	GeneratedAt time.Time     `json:"generated_at"`
	Version     string        `json:"version"`
	Footer      *Footer       `json:"footer"`
	Ticker      []TickerStory `json:"ticker,omitempty"`
}

type Footer struct {
	Uptime            *uint64    `json:"uptime"`
	PoolHealth        *string    `json:"pool_health"`
	BackupLastSuccess *time.Time `json:"backup_last_success"`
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
	return s.Footer.Empty() && len(s.Ticker) == 0
}

func (f *Footer) Empty() bool {
	if f == nil {
		return true
	}
	return f.Uptime == nil && f.PoolHealth == nil && f.BackupLastSuccess == nil
}
