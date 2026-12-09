package ticker

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/backup"
	"github.com/awaleha/stygai-status/internal/care"
	"github.com/awaleha/stygai-status/internal/docker"
	"github.com/awaleha/stygai-status/internal/healthchecks"
	"github.com/awaleha/stygai-status/internal/host"
	"github.com/awaleha/stygai-status/internal/immich"
	"github.com/awaleha/stygai-status/internal/pages"
	"github.com/awaleha/stygai-status/internal/snapshot"
	"github.com/awaleha/stygai-status/internal/system"
	"github.com/awaleha/stygai-status/internal/zfs"
)

// fullRaw is a complete base pass: all four collectors succeeded.
func fullRaw() snapshot.Raw {
	lastPing := time.Now().Add(-8 * time.Hour)
	lastScrub := time.Now().Add(-7 * 24 * time.Hour)
	installedAt := time.Now().Add(-290*24*time.Hour - time.Hour)
	freeTiB := 10.4
	free := uint64(freeTiB * float64(1<<40))
	return snapshot.Raw{
		Host: &host.Stats{
			ARCHitPct:      ptrFloat(98),
			CPUTempC:       ptrFloat(45),
			MemPressurePct: ptrFloat(1.2),
			MemAvailPct:    ptrFloat(70),
		},
		System: &system.Stats{
			Uptime:      22 * 24 * 3600,
			CPUPct:      4,
			LoadAvg:     system.Loads{Load1: 0.7},
			InstalledAt: &installedAt,
		},
		ZFS: &zfs.Pool{
			Health:    "ONLINE",
			CapPct:    12,
			FreeBytes: free,
			LastScrub: &lastScrub,
		},
		Backups: &backup.Stats{
			Checks:      []healthchecks.Check{{Status: "up", LastPing: &lastPing}},
			LastSuccess: &lastPing,
		},
		History: &backup.History{Runs: 64, Streak: 3},
		Docker: []docker.Container{
			{Name: "homepage", State: "running", Health: "healthy"},
			{Name: "healthchecks", State: "running", Health: ""},
		},
		DockerOK: true,
		Care: &care.Stats{
			GCertDays:   ptrInt(73),
			OCertDays:   ptrInt(75),
			ChecksUp:    ptrInt(9),
			ChecksTotal: ptrInt(9),
		},
		Library: &immich.Stats{Photos: ptrInt(12431)},
		Site:    &pages.Stats{Builds: ptrInt(16)},
	}
}

func storyKeys(stories []snapshot.TickerStory) []string {
	keys := make([]string, len(stories))
	for i, s := range stories {
		keys[i] = s.Key
	}
	return keys
}

func story(t *testing.T, stories []snapshot.TickerStory, key string) snapshot.TickerStory {
	t.Helper()
	for _, s := range stories {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("story %q missing from %v", key, storyKeys(stories))
	return snapshot.TickerStory{}
}

func findItem(s snapshot.TickerStory, key string) (snapshot.TickerItem, bool) {
	for _, it := range s.Items {
		if it.Key == key {
			return it, true
		}
	}
	return snapshot.TickerItem{}, false
}

func item(t *testing.T, s snapshot.TickerStory, key string) snapshot.TickerItem {
	t.Helper()
	it, ok := findItem(s, key)
	if !ok {
		t.Fatalf("item %q missing from story %q", key, s.Key)
	}
	return it
}

func ptrTime(t time.Time) *time.Time { return &t }
func ptrInt(i int) *int              { return &i }
func ptrFloat(f float64) *float64    { return &f }

func TestBuildStoriesFixedOrder(t *testing.T) {
	stories := Build(fullRaw())
	want := []string{"machine", "hoard", "care", "lore"}
	if got := storyKeys(stories); !slices.Equal(got, want) {
		t.Fatalf("stories = %v, want %v", got, want)
	}
	for _, s := range stories {
		if s.Label != s.Key {
			t.Errorf("story %q label = %q, want %q", s.Key, s.Label, s.Key)
		}
		if len(s.Items) == 0 {
			t.Errorf("story %q has no items; empty stories should be dropped", s.Key)
		}
		if len(s.Items) != maxItems {
			t.Errorf("story %q has %d items, want exactly %d", s.Key, len(s.Items), maxItems)
		}
	}
}

func TestBuildOmission(t *testing.T) {
	t.Run("zfs nil drops pool/free and only the scrub item from care", func(t *testing.T) {
		raw := fullRaw()
		raw.ZFS = nil
		stories := Build(raw)
		if got, want := storyKeys(stories), []string{"machine", "hoard", "care", "lore"}; !slices.Equal(got, want) {
			t.Fatalf("stories = %v, want %v", got, want)
		}
		hoard := story(t, stories, "hoard")
		for _, key := range []string{"pool", "free"} {
			if _, ok := findItem(hoard, key); ok {
				t.Errorf("%s item present with nil ZFS", key)
			}
		}
		if _, ok := findItem(hoard, "photos"); !ok {
			t.Error("photos item missing with nil ZFS")
		}
		if _, ok := findItem(hoard, "containers"); !ok {
			t.Error("containers item missing with nil ZFS")
		}
		care := story(t, stories, "care")
		if _, ok := findItem(care, "scrub"); ok {
			t.Error("scrub item present with nil ZFS")
		}
		if _, ok := findItem(care, "backup"); !ok {
			t.Error("backup item missing with nil ZFS")
		}
	})

	t.Run("system nil drops load/cpu and up/epoch only", func(t *testing.T) {
		raw := fullRaw()
		raw.System = nil
		stories := Build(raw)
		if got, want := storyKeys(stories), []string{"machine", "hoard", "care", "lore"}; !slices.Equal(got, want) {
			t.Fatalf("stories = %v, want %v", got, want)
		}
		machine := story(t, stories, "machine")
		for _, key := range []string{"load", "cpu"} {
			if _, ok := findItem(machine, key); ok {
				t.Errorf("%s item present with nil System", key)
			}
		}
		for _, key := range []string{"temp", "pressure", "ram"} {
			if _, ok := findItem(machine, key); !ok {
				t.Errorf("%s item missing with nil System", key)
			}
		}
		lore := story(t, stories, "lore")
		for _, key := range []string{"up", "epoch"} {
			if _, ok := findItem(lore, key); ok {
				t.Errorf("%s item present with nil System", key)
			}
		}
		for _, key := range []string{"backups", "streak"} {
			if _, ok := findItem(lore, key); !ok {
				t.Errorf("%s item missing with nil System", key)
			}
		}
	})

	t.Run("care nil omits certs and checks only", func(t *testing.T) {
		raw := fullRaw()
		raw.Care = nil
		careStory := story(t, Build(raw), "care")
		for _, key := range []string{"g_cert", "o_cert", "checks"} {
			if _, ok := findItem(careStory, key); ok {
				t.Errorf("%s item present with nil Care", key)
			}
		}
		if _, ok := findItem(careStory, "backup"); !ok {
			t.Error("backup item missing with nil Care")
		}
		if _, ok := findItem(careStory, "scrub"); !ok {
			t.Error("scrub item missing with nil Care")
		}
	})

	t.Run("library nil omits photos only", func(t *testing.T) {
		raw := fullRaw()
		raw.Library = nil
		hoard := story(t, Build(raw), "hoard")
		if _, ok := findItem(hoard, "photos"); ok {
			t.Error("photos item present with nil Library")
		}
		if _, ok := findItem(hoard, "containers"); !ok {
			t.Error("containers item missing with nil Library")
		}
	})

	t.Run("library without photos omits photos only", func(t *testing.T) {
		raw := fullRaw()
		raw.Library = &immich.Stats{}
		hoard := story(t, Build(raw), "hoard")
		if _, ok := findItem(hoard, "photos"); ok {
			t.Error("photos item present with nil Photos")
		}
		if _, ok := findItem(hoard, "containers"); !ok {
			t.Error("containers item missing with nil Photos")
		}
	})

	t.Run("site nil omits builds only", func(t *testing.T) {
		raw := fullRaw()
		raw.Site = nil
		lore := story(t, Build(raw), "lore")
		if _, ok := findItem(lore, "builds"); ok {
			t.Error("builds item present with nil Site")
		}
		for _, key := range []string{"up", "backups", "streak"} {
			if _, ok := findItem(lore, key); !ok {
				t.Errorf("%s item missing with nil Site", key)
			}
		}
	})

	t.Run("site without builds omits builds only", func(t *testing.T) {
		raw := fullRaw()
		raw.Site = &pages.Stats{}
		lore := story(t, Build(raw), "lore")
		if _, ok := findItem(lore, "builds"); ok {
			t.Error("builds item present with nil Builds")
		}
	})

	t.Run("docker failed omits containers only", func(t *testing.T) {
		raw := fullRaw()
		raw.DockerOK = false
		hoard := story(t, Build(raw), "hoard")
		if _, ok := findItem(hoard, "containers"); ok {
			t.Error("containers item present with DockerOK false")
		}
		if _, ok := findItem(hoard, "photos"); !ok {
			t.Error("photos item missing with DockerOK false")
		}
	})

	t.Run("all nil yields no stories", func(t *testing.T) {
		if stories := Build(snapshot.Raw{}); len(stories) != 0 {
			t.Fatalf("stories = %v, want none", storyKeys(stories))
		}
	})
}

func TestNeverValues(t *testing.T) {
	raw := fullRaw()
	raw.Backups.Checks[0].Status = "new"
	raw.Backups.LastSuccess = nil
	raw.ZFS.LastScrub = nil
	stories := Build(raw)

	backup := item(t, story(t, stories, "care"), "backup")
	if backup.Value != "never" || backup.Unit != "" || backup.Tone != "alarm" {
		t.Errorf("backup = %+v, want value never with no unit and an alarm tone (status new)", backup)
	}
	scrub := item(t, story(t, stories, "care"), "scrub")
	if scrub.Value != "never" || scrub.Unit != "" || scrub.Tone != "" {
		t.Errorf("scrub = %+v, want value never with no unit and no tone", scrub)
	}
}

func TestItemFormatting(t *testing.T) {
	stories := Build(fullRaw())

	machine := story(t, stories, "machine")
	load := item(t, machine, "load")
	if load.Value != "0.7" || load.Unit != "" {
		t.Errorf("load = %+v, want 0.7 with no unit", load)
	}
	cpu := item(t, machine, "cpu")
	if cpu.Value != "4" || cpu.Unit != "%" {
		t.Errorf("cpu = %+v, want 4 %%", cpu)
	}

	hoard := story(t, stories, "hoard")
	pool := item(t, hoard, "pool")
	if pool.Value != "12" || pool.Unit != "%" || pool.Label != "pool" {
		t.Errorf("pool = %+v, want 12 %% labelled pool", pool)
	}
	free := item(t, hoard, "free")
	if free.Value != "10.4" || free.Unit != "TB" {
		t.Errorf("free = %+v, want 10.4 TB", free)
	}
	photos := item(t, hoard, "photos")
	if photos.Value != "12,431" || photos.Unit != "" || photos.Tone != "" || photos.Label != "photos" {
		t.Errorf("photos = %+v, want 12,431 labelled photos with no unit or tone", photos)
	}
	containers := item(t, hoard, "containers")
	if containers.Value != "2/2" || containers.Unit != "" || containers.Tone != "" {
		t.Errorf("containers = %+v, want 2/2 with no unit or tone", containers)
	}

	careStory := story(t, stories, "care")
	gCert := item(t, careStory, "g_cert")
	if gCert.Value != "73" || gCert.Unit != "d" || gCert.Label != "g cert" || gCert.Tone != "" {
		t.Errorf("g_cert = %+v, want 73 d labelled g cert with no tone", gCert)
	}
	oCert := item(t, careStory, "o_cert")
	if oCert.Value != "75" || oCert.Unit != "d" || oCert.Label != "o cert" || oCert.Tone != "" {
		t.Errorf("o_cert = %+v, want 75 d labelled o cert with no tone", oCert)
	}
	checks := item(t, careStory, "checks")
	if checks.Value != "9/9" || checks.Unit != "" || checks.Tone != "" {
		t.Errorf("checks = %+v, want 9/9 with no unit and no tone", checks)
	}
	if _, ok := findItem(careStory, "containers"); ok {
		t.Error("containers item still in care")
	}

	lore := story(t, stories, "lore")
	up := item(t, lore, "up")
	if up.Value != "22" || up.Unit != "d" {
		t.Errorf("up = %+v, want 22 d", up)
	}
	epoch := item(t, lore, "epoch")
	if epoch.Value != "290" || epoch.Unit != "d" {
		t.Errorf("epoch = %+v, want 290 d", epoch)
	}
	backups := item(t, lore, "backups")
	if backups.Value != "64" || backups.Unit != "" {
		t.Errorf("backups = %+v, want 64 with no unit", backups)
	}
	streak := item(t, lore, "streak")
	if streak.Value != "3" || streak.Unit != "d" {
		t.Errorf("streak = %+v, want 3 d", streak)
	}
	builds := item(t, lore, "builds")
	if builds.Value != "16" || builds.Unit != "" || builds.Tone != "" || builds.Label != "builds" {
		t.Errorf("builds = %+v, want 16 labelled builds with no unit or tone", builds)
	}
}

func TestHoardItemOrder(t *testing.T) {
	hoard := story(t, Build(fullRaw()), "hoard")
	want := []string{"pool", "free", "arc", "photos", "containers"}
	got := make([]string, len(hoard.Items))
	for i, it := range hoard.Items {
		got[i] = it.Key
	}
	if !slices.Equal(got, want) {
		t.Errorf("hoard items = %v, want %v", got, want)
	}
}

func TestFormatCount(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{0, "0"},
		{999, "999"},
		{1000, "1,000"},
		{12431, "12,431"},
		{1000000, "1,000,000"},
	}
	for _, tt := range tests {
		if got := formatCount(tt.n); got != tt.want {
			t.Errorf("formatCount(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

func TestNoPoolName(t *testing.T) {
	for _, s := range Build(fullRaw()) {
		fields := []string{s.Key, s.Label}
		for _, it := range s.Items {
			fields = append(fields, it.Key, it.Label, it.Value, it.Unit, it.Tone)
		}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), "stag") {
				t.Errorf("payload carries the pool name: %q", f)
			}
		}
	}
}

func TestToneHelpers(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"pool online", poolTone("ONLINE"), ""},
		{"pool degraded", poolTone("DEGRADED"), "alarm"},
		{"free at 1 TiB", freeTone(1 << 40), ""},
		{"free under 1 TiB", freeTone(1<<40 - 1), "warn"},
		{"backup down", backupTone([]healthchecks.Check{{Status: "down"}}), "alarm"},
		{"backup new", backupTone([]healthchecks.Check{{Status: "new"}}), "alarm"},
		{"backup up", backupTone([]healthchecks.Check{{Status: "up"}}), ""},
		{"backup grace", backupTone([]healthchecks.Check{{Status: "grace"}}), ""},
		{"backup mixed", backupTone([]healthchecks.Check{{Status: "up"}, {Status: "down"}}), "alarm"},
		{"scrub fresh", scrubTone(0, 0, true), ""},
		{"scrub 15d", scrubTone(15, 0, true), "warn"},
		{"scrub errors", scrubTone(0, 3, true), "alarm"},
		{"containers healthy", containersTone(0), ""},
		{"containers unhealthy", containersTone(1), "alarm"},
		{"cert 20d", certTone(20), ""},
		{"cert 14d", certTone(14), ""},
		{"cert 13d", certTone(13), "warn"},
		{"cert 6d", certTone(6), "alarm"},
		{"cert expired", certTone(-1), "alarm"},
		{"checks all up", checksTone(9, 9), ""},
		{"checks not all up", checksTone(8, 9), "alarm"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("got %q, want %q", tc.got, tc.want)
			}
		})
	}
}

func TestCapItems(t *testing.T) {
	three := make([]snapshot.TickerItem, 3)
	if got := capItems(three); len(got) != 3 {
		t.Errorf("capItems(3) = %d items, want 3", len(got))
	}
}

func TestLoreItemOrder(t *testing.T) {
	lore := story(t, Build(fullRaw()), "lore")
	want := []string{"up", "epoch", "backups", "streak", "builds"}
	got := make([]string, len(lore.Items))
	for i, it := range lore.Items {
		got[i] = it.Key
	}
	if !slices.Equal(got, want) {
		t.Errorf("lore items = %v, want %v", got, want)
	}
}

func TestSiteOmittedLeavesNineteenItems(t *testing.T) {
	raw := fullRaw()
	raw.Site = nil
	n := 0
	for _, s := range Build(raw) {
		n += len(s.Items)
	}
	if n != 19 {
		t.Errorf("items without Site = %d, want 19", n)
	}
}
