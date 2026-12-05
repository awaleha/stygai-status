package host

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sysDir(t *testing.T, device string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		writeFixture(t, filepath.Join(root, "class", "hwmon", device, name), content)
	}
	return root
}

func procDir(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(rel)), content)
	}
	return root
}

func wantFloat(t *testing.T, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("got nil, want %v", want)
	}
	if math.Abs(*got-want) > 1e-9 {
		t.Fatalf("got %v, want %v", *got, want)
	}
}

func wantNil(t *testing.T, got *float64) {
	t.Helper()
	if got != nil {
		t.Fatalf("got %v, want nil", *got)
	}
}

func TestGetCPUTempPackageWins(t *testing.T) {
	sys := sysDir(t, "hwmon0", map[string]string{
		"name":        "coretemp\n",
		"temp1_label": "Package id 0\n",
		"temp1_input": "45000\n",
		"temp2_label": "Core 0\n",
		"temp2_input": "47000\n",
	})
	got, err := getCPUTemp(sys)
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, got, 45)
}

func TestGetCPUTempMaxCore(t *testing.T) {
	sys := sysDir(t, "hwmon0", map[string]string{
		"name":        "coretemp\n",
		"temp1_label": "Core 0\n",
		"temp1_input": "42000\n",
		"temp2_label": "Core 1\n",
		"temp2_input": "48000\n",
	})
	got, err := getCPUTemp(sys)
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, got, 48)
}

func TestGetCPUTempNonCoretempIgnored(t *testing.T) {
	sys := t.TempDir()
	writeFixture(t, filepath.Join(sys, "class", "hwmon", "hwmon0", "name"), "nvme\n")
	writeFixture(t, filepath.Join(sys, "class", "hwmon", "hwmon0", "temp1_input"), "99000\n")
	writeFixture(t, filepath.Join(sys, "class", "hwmon", "hwmon1", "name"), "coretemp\n")
	writeFixture(t, filepath.Join(sys, "class", "hwmon", "hwmon1", "temp1_label"), "Core 0\n")
	writeFixture(t, filepath.Join(sys, "class", "hwmon", "hwmon1", "temp1_input"), "41000\n")

	got, err := getCPUTemp(sys)
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, got, 41)
}

func TestGetCPUTempMissingIsNil(t *testing.T) {
	got, err := getCPUTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wantNil(t, got)
}

func TestGetArcValue(t *testing.T) {
	proc := procDir(t, map[string]string{
		"spl/kstat/zfs/arcstats": "name type data\nhits 4 75\nmisses 4 25\n",
	})
	got, err := getArc(proc)
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, got, 75)
}

func TestGetArcMissingIsNil(t *testing.T) {
	got, err := getArc(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wantNil(t, got)
}

func TestGetArcZeroHitRate(t *testing.T) {
	proc := procDir(t, map[string]string{
		"spl/kstat/zfs/arcstats": "name type data\nhits 4 0\nmisses 4 100\n",
	})
	got, err := getArc(proc)
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, got, 0)
}

func TestGetMemAvailValue(t *testing.T) {
	proc := procDir(t, map[string]string{
		"meminfo": "MemTotal: 1000 kB\nMemAvailable: 250 kB\n",
	})
	got, err := getMemAvail(proc)
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, got, 25)
}

func TestGetMemAvailMissingIsNil(t *testing.T) {
	got, err := getMemAvail(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wantNil(t, got)
}

func TestGetMemAvailZeroAvailable(t *testing.T) {
	proc := procDir(t, map[string]string{
		"meminfo": "MemTotal: 1000 kB\nMemAvailable: 0 kB\n",
	})
	got, err := getMemAvail(proc)
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, got, 0)
}

func TestGetPSIValue(t *testing.T) {
	proc := procDir(t, map[string]string{
		"pressure/memory": "some avg10=0.06 avg60=0.42 avg300=0.48 total=1\n" +
			"full avg10=0.02 avg60=0.10 avg300=0.20 total=1\n",
	})
	got, err := getPSI(proc)
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, got, 0.06)
}

func TestGetPSIMissingIsNil(t *testing.T) {
	got, err := getPSI(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wantNil(t, got)
}

func TestCollectMissingSources(t *testing.T) {
	t.Setenv("HOST_SYS", t.TempDir())
	t.Setenv("HOST_PROC", t.TempDir())

	st, err := Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.CPUTempC != nil || st.ARCHitPct != nil || st.MemAvailPct != nil || st.MemPressurePct != nil {
		t.Fatalf("got %+v, want empty stats", st)
	}
}

func TestCollectFixtures(t *testing.T) {
	t.Setenv("HOST_SYS", sysDir(t, "hwmon0", map[string]string{
		"name":        "coretemp\n",
		"temp1_label": "Package id 0\n",
		"temp1_input": "50000\n",
	}))
	t.Setenv("HOST_PROC", procDir(t, map[string]string{
		"spl/kstat/zfs/arcstats": "name type data\nhits 4 75\nmisses 4 25\n",
		"meminfo":                "MemTotal: 1000 kB\nMemAvailable: 250 kB\n",
		"pressure/memory":        "some avg10=0.06 avg60=0.42 avg300=0.48 total=1\n",
	}))

	st, err := Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantFloat(t, st.CPUTempC, 50)
	wantFloat(t, st.ARCHitPct, 75)
	wantFloat(t, st.MemAvailPct, 25)
	wantFloat(t, st.MemPressurePct, 0.06)
}

func TestStatsOmitsMissingFields(t *testing.T) {
	b, err := json.Marshal(Stats{})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "{}" {
		t.Fatalf("got %s, want {}", b)
	}
}
