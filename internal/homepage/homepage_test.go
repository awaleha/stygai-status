package homepage

import (
	"reflect"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/snapshot"
)

func fullSnapshot() snapshot.Snapshot {
	item := func(key, value, unit string) snapshot.TickerItem {
		return snapshot.TickerItem{Key: key, Label: key, Value: value, Unit: unit}
	}
	return snapshot.Snapshot{
		Schema:      2,
		Seq:         1,
		GeneratedAt: time.Date(2026, 12, 1, 14, 32, 10, 0, time.UTC),
		Version:     "test",
		Ticker: []snapshot.TickerStory{
			{Key: "machine", Label: "machine", Items: []snapshot.TickerItem{
				item("temp", "41", "°C"),
				item("pressure", "0.1", "%"),
				item("load", "0.7", ""),
				item("ram", "39", "%"),
				item("cpu", "4", "%"),
			}},
			{Key: "hoard", Label: "hoard", Items: []snapshot.TickerItem{
				item("pool", "12", "%"),
				item("free", "10.4", "TB"),
				item("arc", "98", "%"),
				item("photos", "12,431", ""),
				item("containers", "32/32", ""),
			}},
			{Key: "care", Label: "care", Items: []snapshot.TickerItem{
				item("backup", "8", "h"),
				item("scrub", "7", "d"),
				item("g_cert", "73", "d"),
				item("o_cert", "75", "d"),
				item("checks", "9/9", ""),
			}},
			{Key: "lore", Label: "lore", Items: []snapshot.TickerItem{
				item("up", "22", "d"),
				item("epoch", "290", "d"),
				item("backups", "214", ""),
				item("streak", "34", "d"),
				item("builds", "12", ""),
			}},
		},
	}
}

func TestViewAllTwentyKeys(t *testing.T) {
	s := fullSnapshot()
	got := View(s, s.GeneratedAt.Add(2*time.Minute))

	want := map[string]string{
		"generated_at": "2026-12-01T14:32:10Z",
		"age":          "2m",

		"machine_temp":     "41 °C",
		"machine_pressure": "0.1 %",
		"machine_load":     "0.7",
		"machine_ram":      "39 %",
		"machine_cpu":      "4 %",

		"hoard_pool":       "12 %",
		"hoard_free":       "10.4 TB",
		"hoard_arc":        "98 %",
		"hoard_photos":     "12,431",
		"hoard_containers": "32/32",

		"care_backup": "8 h",
		"care_scrub":  "7 d",
		"care_g_cert": "73 d",
		"care_o_cert": "75 d",
		"care_checks": "9/9",

		"lore_up":      "22 d",
		"lore_epoch":   "290 d",
		"lore_backups": "214",
		"lore_streak":  "34 d",
		"lore_builds":  "12",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("View() mismatch\n got: %#v\nwant: %#v", got, want)
	}
	if len(got) != 22 {
		t.Errorf("len(View) = %d, want 22", len(got))
	}
}

func TestViewMissingItemsAreDash(t *testing.T) {
	s := snapshot.Snapshot{
		GeneratedAt: time.Date(2026, 12, 1, 14, 32, 10, 0, time.UTC),
		Ticker: []snapshot.TickerStory{{
			Key:   "machine",
			Label: "machine",
			Items: []snapshot.TickerItem{
				{Key: "temp", Value: "41", Unit: "°C"},
			},
		}},
	}
	got := View(s, s.GeneratedAt.Add(90*time.Second))

	if got["machine_temp"] != "41 °C" {
		t.Errorf("machine_temp = %q, want %q", got["machine_temp"], "41 °C")
	}
	for _, key := range []string{
		"machine_pressure", "machine_load", "machine_ram", "machine_cpu",
		"hoard_pool", "hoard_free", "hoard_arc", "hoard_photos", "hoard_containers",
		"care_backup", "care_scrub", "care_g_cert", "care_o_cert", "care_checks",
		"lore_up", "lore_epoch", "lore_backups", "lore_streak", "lore_builds",
	} {
		if got[key] != "—" {
			t.Errorf("%s = %q, want %q", key, got[key], "—")
		}
	}
	if len(got) != 22 {
		t.Errorf("len(View) = %d, want 22", len(got))
	}
	if got["age"] != "1m" {
		t.Errorf("age = %q, want %q", got["age"], "1m")
	}
}

func TestViewEmptyTickerStillSeeded(t *testing.T) {
	s := snapshot.Snapshot{GeneratedAt: time.Date(2026, 12, 1, 14, 32, 10, 0, time.UTC)}
	got := View(s, s.GeneratedAt)

	for _, key := range known {
		if got[key] != "—" {
			t.Errorf("%s = %q, want %q", key, got[key], "—")
		}
	}
	if len(got) != 22 {
		t.Errorf("len(View) = %d, want 22", len(got))
	}
}

func TestViewGeneratedAtIsUTC(t *testing.T) {
	zone := time.FixedZone("CET", 7200)
	s := snapshot.Snapshot{GeneratedAt: time.Date(2026, 12, 1, 16, 32, 10, 0, zone)}
	got := View(s, time.Date(2026, 12, 1, 14, 32, 10, 0, time.UTC))
	if got["generated_at"] != "2026-12-01T14:32:10Z" {
		t.Errorf("generated_at = %q, want UTC RFC3339", got["generated_at"])
	}
}

func TestShortAge(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-5 * time.Second, "0s"},
		{0, "0s"},
		{45 * time.Second, "45s"},
		{59 * time.Second, "59s"},
		{60 * time.Second, "1m"},
		{2*time.Minute + 30*time.Second, "2m"},
		{59*time.Minute + 59*time.Second, "59m"},
		{time.Hour, "1h"},
		{23*time.Hour + 59*time.Minute, "23h"},
		{24 * time.Hour, "1d"},
		{7*24*time.Hour + 12*time.Hour, "7d"},
	}
	for _, tc := range cases {
		if got := shortAge(tc.d); got != tc.want {
			t.Errorf("shortAge(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}
