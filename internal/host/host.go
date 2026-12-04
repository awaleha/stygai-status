package host

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Stats struct {
	CPUTempC    *float64 `json:"cpu_temp_c,omitempty"`
	PackageW    *float64 `json:"package_w,omitempty"`
	ARCHitPct   *float64 `json:"arc_hit_pct,omitempty"`
	MemAvailPct *float64 `json:"mem_avail_pct,omitempty"`
	NVMeTempC   *float64 `json:"nvme_temp_c,omitempty"`
}

func Collect(ctx context.Context) (Stats, error) {
	sys := os.Getenv("HOST_SYS")
	if sys == "" {
		sys = "/host/sys"
	}
	proc := os.Getenv("HOST_PROC")
	if proc == "" {
		proc = "/host/proc"
	}

	hw := filepath.Join(sys, "class", "hwmon")
	entries, err := os.ReadDir(hw)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return Stats{}, fmt.Errorf("reading %s: %w", hw, err)
		}
		// No hwmon at all: CPU temp stays nil.
	}

	var coreTemp *float64
	for _, e := range entries {
		hdir := filepath.Join(hw, e.Name())
		namePath := filepath.Join(hdir, "name")
		hName, err := os.ReadFile(namePath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue // entries without a name file are not sensors
			}
			return Stats{}, fmt.Errorf("reading %s: %w", namePath, err)
		}
		if strings.TrimSpace(string(hName)) != "coretemp" {
			continue
		}

		cdir, err := os.ReadDir(hdir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return Stats{}, fmt.Errorf("reading %s: %w", hdir, err)
		}

		found := false
		var tempC float64
		for _, ce := range cdir {
			if !strings.HasPrefix(ce.Name(), "temp") || !strings.HasSuffix(ce.Name(), "_label") {
				continue
			}
			stem := strings.TrimSuffix(ce.Name(), "_label")
			labelPath := filepath.Join(hdir, ce.Name())
			tempLabel, err := os.ReadFile(labelPath)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return Stats{}, fmt.Errorf("reading %s: %w", labelPath, err)
			}
			inputPath := filepath.Join(hdir, stem+"_input")
			b, err := os.ReadFile(inputPath)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return Stats{}, fmt.Errorf("reading %s: %w", inputPath, err)
			}
			n, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				return Stats{}, fmt.Errorf("parsing %s: %w", inputPath, err)
			}
			c := float64(n) / 1000
			if strings.TrimSpace(string(tempLabel)) == "Package id 0" {
				tempC = c
				found = true
				break
			}
			if !found || c > tempC {
				tempC = c
				found = true
			}
		}
		if found {
			coreTemp = &tempC
		}
		break
	}

	// RAPL: energy_uj read, 1s wait (ctx-aware), read, wrap, watts
	// arcstats: scan for hits/misses
	// meminfo: MemAvailable / MemTotal

	return Stats{CPUTempC: coreTemp}, nil
}
