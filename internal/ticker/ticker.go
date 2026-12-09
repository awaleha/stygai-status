package ticker

import (
	"fmt"
	"strings"
	"time"

	"github.com/awaleha/stygai-status/internal/healthchecks"
	"github.com/awaleha/stygai-status/internal/snapshot"
)

const maxItems = 5 // optional, but names the limit

func capItems(items []snapshot.TickerItem) []snapshot.TickerItem {
	if len(items) > maxItems {
		return items[:maxItems]
	}
	return items
}

func Build(raw snapshot.Raw) []snapshot.TickerStory {
	var stories []snapshot.TickerStory
	for _, s := range []snapshot.TickerStory{
		machineStory(raw),
		hoardStory(raw),
		careStory(raw),
		loreStory(raw),
	} {
		if len(s.Items) > 0 {
			stories = append(stories, s)
		}
	}
	return stories
}

func machineStory(raw snapshot.Raw) snapshot.TickerStory {
	items := make([]snapshot.TickerItem, 0, 5)

	if raw.Host != nil && raw.Host.CPUTempC != nil {
		t := *raw.Host.CPUTempC
		items = append(items, snapshot.TickerItem{
			Key:   "temp",
			Label: "temp",
			Value: fmt.Sprintf("%.0f", t),
			Unit:  "°C",
			Tone:  tempTone(t),
		})
	}

	if raw.Host != nil && raw.Host.MemPressurePct != nil {
		items = append(items, snapshot.TickerItem{
			Key:   "pressure",
			Label: "mem pressure",
			Value: fmt.Sprintf("%.1f", *raw.Host.MemPressurePct),
			Unit:  "%",
		})
	}

	if raw.System != nil {
		items = append(items, snapshot.TickerItem{
			Key:   "load",
			Label: "load",
			Value: fmt.Sprintf("%.1f", raw.System.LoadAvg.Load1),
		})
	}

	if raw.Host != nil && raw.Host.MemAvailPct != nil {
		p := *raw.Host.MemAvailPct
		items = append(items, snapshot.TickerItem{
			Key:   "ram",
			Label: "ram",
			Value: fmt.Sprintf("%.0f", p),
			Unit:  "%",
			Tone:  ramTone(p),
		})
	}

	if raw.System != nil {
		items = append(items, snapshot.TickerItem{
			Key:   "cpu",
			Label: "cpu",
			Value: fmt.Sprintf("%.0f", raw.System.CPUPct),
			Unit:  "%",
		})
	}

	return snapshot.TickerStory{Key: "machine", Label: "machine", Items: capItems(items)}
}

func hoardStory(raw snapshot.Raw) snapshot.TickerStory {
	items := make([]snapshot.TickerItem, 0, maxItems)
	if raw.ZFS != nil {
		items = append(items,
			snapshot.TickerItem{
				Key:   "pool",
				Label: "pool",
				Value: fmt.Sprintf("%d", raw.ZFS.CapPct),
				Unit:  "%",
				Tone:  poolTone(raw.ZFS.Health),
			},
			snapshot.TickerItem{
				Key:   "free",
				Label: "free",
				Value: fmt.Sprintf("%.1f", float64(raw.ZFS.FreeBytes)/(1<<40)),
				Unit:  "TB",
				Tone:  freeTone(raw.ZFS.FreeBytes),
			},
		)
	}
	if raw.Host != nil && raw.Host.ARCHitPct != nil {
		items = append(items, snapshot.TickerItem{
			Key:   "arc",
			Label: "arc",
			Value: fmt.Sprintf("%.0f", *raw.Host.ARCHitPct),
			Unit:  "%",
		})
	}
	if raw.Library != nil && raw.Library.Photos != nil {
		items = append(items, snapshot.TickerItem{
			Key:   "photos",
			Label: "photos",
			Value: formatCount(*raw.Library.Photos),
		})
	}
	if raw.DockerOK {
		running, unhealthy := 0, 0
		for _, c := range raw.Docker {
			if c.State == "running" {
				running++
			}
			if c.Health == "unhealthy" {
				unhealthy++
			}
		}
		items = append(items, snapshot.TickerItem{
			Key:   "containers",
			Label: "containers",
			Value: fmt.Sprintf("%d/%d", running, len(raw.Docker)),
			Tone:  containersTone(unhealthy),
		})
	}
	return snapshot.TickerStory{Key: "hoard", Label: "hoard", Items: capItems(items)}
}

func formatCount(n int) string {
	s := fmt.Sprintf("%d", n)
	if n < 1000 {
		return s
	}
	var b strings.Builder
	start := len(s) % 3
	if start == 0 {
		start = 3
	}
	b.WriteString(s[:start])
	for i := start; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func careStory(raw snapshot.Raw) snapshot.TickerStory {
	items := make([]snapshot.TickerItem, 0, maxItems)
	now := time.Now()

	if raw.Backups != nil {
		item := snapshot.TickerItem{Key: "backup", Label: "archive"}
		if raw.Backups.LastSuccess == nil {
			item.Value = "never"
		} else {
			hours := int(now.Sub(*raw.Backups.LastSuccess).Hours())
			if hours < 0 {
				hours = 0
			}
			item.Value = fmt.Sprintf("%d", hours)
			item.Unit = "h"
		}
		item.Tone = backupTone(raw.Backups.Checks)
		items = append(items, item)
	}

	if raw.ZFS != nil {
		item := snapshot.TickerItem{Key: "scrub", Label: "scrub"}
		var days int
		if raw.ZFS.LastScrub == nil {
			item.Value = "never"
		} else {
			days = int(now.Sub(*raw.ZFS.LastScrub).Hours() / 24)
			if days < 0 {
				days = 0
			}
			item.Value = fmt.Sprintf("%d", days)
			item.Unit = "d"
		}
		item.Tone = scrubTone(days, raw.ZFS.ScrubErrors, raw.ZFS.LastScrub != nil)
		items = append(items, item)
	}

	if raw.Care != nil {
		if raw.Care.GCertDays != nil {
			days := *raw.Care.GCertDays
			items = append(items, snapshot.TickerItem{
				Key:   "g_cert",
				Label: "g cert",
				Value: fmt.Sprintf("%d", days),
				Unit:  "d",
				Tone:  certTone(days),
			})
		}
		if raw.Care.OCertDays != nil {
			days := *raw.Care.OCertDays
			items = append(items, snapshot.TickerItem{
				Key:   "o_cert",
				Label: "o cert",
				Value: fmt.Sprintf("%d", days),
				Unit:  "d",
				Tone:  certTone(days),
			})
		}
		if raw.Care.ChecksUp != nil && raw.Care.ChecksTotal != nil {
			up, total := *raw.Care.ChecksUp, *raw.Care.ChecksTotal
			items = append(items, snapshot.TickerItem{
				Key:   "checks",
				Label: "checks",
				Value: fmt.Sprintf("%d/%d", up, total),
				Tone:  checksTone(up, total),
			})
		}
	}
	return snapshot.TickerStory{Key: "care", Label: "care", Items: capItems(items)}
}

func loreStory(raw snapshot.Raw) snapshot.TickerStory {
	items := make([]snapshot.TickerItem, 0, maxItems)
	now := time.Now()
	if raw.System != nil {
		items = append(items, snapshot.TickerItem{
			Key:   "up",
			Label: "up",
			Value: fmt.Sprintf("%d", raw.System.Uptime/86400),
			Unit:  "d",
		})
		if raw.System.InstalledAt != nil {
			days := int(now.Sub(*raw.System.InstalledAt).Hours() / 24)
			if days < 0 {
				days = 0
			}
			items = append(items, snapshot.TickerItem{
				Key:   "epoch",
				Label: "epoch",
				Value: fmt.Sprintf("%d", days),
				Unit:  "d",
			})
		}
	}
	if raw.History != nil {
		items = append(items,
			snapshot.TickerItem{
				Key:   "backups",
				Label: "backups",
				Value: formatCount(raw.History.Runs),
			},
			snapshot.TickerItem{
				Key:   "streak",
				Label: "streak",
				Value: fmt.Sprintf("%d", raw.History.Streak),
				Unit:  "d",
			},
		)
	}
	if raw.Site != nil && raw.Site.Builds != nil {
		items = append(items,
			snapshot.TickerItem{
				Key:   "builds",
				Label: "builds",
				Value: fmt.Sprintf("%d", *raw.Site.Builds),
			},
		)
	}
	return snapshot.TickerStory{Key: "lore", Label: "lore", Items: capItems(items)}
}

func poolTone(health string) string {
	if health != "ONLINE" {
		return "alarm"
	}
	return ""
}

func freeTone(free uint64) string {
	if free < 1<<40 {
		return "warn"
	}
	return ""
}

func backupTone(checks []healthchecks.Check) string {
	for _, c := range checks {
		if c.Status != "up" && c.Status != "grace" {
			return "alarm"
		}
	}
	return ""
}

func scrubTone(days, errors int, hasScrub bool) string {
	if errors > 0 {
		return "alarm"
	}
	if hasScrub && days > 14 {
		return "warn"
	}
	return ""
}

func certTone(days int) string {
	if days < 7 {
		return "alarm"
	}
	if days < 14 {
		return "warn"
	}
	return ""
}

func checksTone(up, total int) string {
	// up/total cannot distinguish down from new/started; any non-up alarms.
	if up < total {
		return "alarm"
	}
	return ""
}

func containersTone(unhealthy int) string {
	if unhealthy > 0 {
		return "alarm"
	}
	return ""
}

func tempTone(c float64) string {
	if c > 80 {
		return "alarm"
	}
	return ""
}

func ramTone(availPct float64) string {
	if availPct < 10 {
		return "warn"
	}
	return ""
}
