package homepage

import (
	"fmt"
	"time"

	"github.com/awaleha/stygai-status/internal/snapshot"
)

var known = []string{
	"machine_temp", "machine_pressure", "machine_load", "machine_ram", "machine_cpu",
	"hoard_pool", "hoard_free", "hoard_arc", "hoard_photos", "hoard_containers",
	"care_backup", "care_scrub", "care_g_cert", "care_o_cert", "care_checks",
	"lore_up", "lore_epoch", "lore_backups", "lore_streak", "lore_builds",
}

func View(s snapshot.Snapshot, now time.Time) map[string]string {
	out := make(map[string]string, len(known)+2)
	for _, k := range known {
		out[k] = "—"
	}
	for _, story := range s.Ticker {
		for _, item := range story.Items {
			v := item.Value
			if item.Unit != "" {
				v += " " + item.Unit
			}
			out[story.Key+"_"+item.Key] = v
		}
	}
	out["generated_at"] = s.GeneratedAt.UTC().Format(time.RFC3339)
	out["age"] = shortAge(now.Sub(s.GeneratedAt))
	return out
}

// shortAge renders a coarse age like "45s", "2m", "8h", "7d".
func shortAge(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
