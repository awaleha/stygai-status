package snapshot

import "time"

type Snapshot struct {
	Schema      int       `json:"schema"`
	Seq         uint64    `json:"seq"`
	GeneratedAt time.Time `json:"generated_at"`
	Version     string    `json:"version"`
	System      *System   `json:"system"`
	ZFS         *ZFS      `json:"zfs"`
	Backups     *Backups  `json:"backups"`
	Docker      *Docker   `json:"docker"`
}

type System struct {
	Uptime uint64  `json:"uptime"`
	CPUPct float64 `json:"cpu_pct"`
}

type ZFS struct {
	Health    string     `json:"health"`
	NextScrub *time.Time `json:"next_scrub"`
}

type Backups struct {
	Status      string     `json:"status"`
	LastSuccess *time.Time `json:"last_success"`
}

type Docker struct {
	Total     int `json:"total"`
	Running   int `json:"running"`
	Unhealthy int `json:"unhealthy"`
}

// Empty reports whether every section is nil. M2's publisher uses it to avoid
// overwriting a good KV snapshot with an all-null one.
func (s Snapshot) Empty() bool {

	return s.System == nil && s.ZFS == nil && s.Backups == nil && s.Docker == nil
}
