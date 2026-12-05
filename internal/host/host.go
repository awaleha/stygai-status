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
	CPUTempC       *float64 `json:"cpu_temp_c,omitempty"`
	ARCHitPct      *float64 `json:"arc_hit_pct,omitempty"`
	MemAvailPct    *float64 `json:"mem_avail_pct,omitempty"`
	MemPressurePct *float64 `json:"mem_pressure_pct,omitempty"`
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

	coreTemp, err := getCPUTemp(sys)
	if err != nil {
		return Stats{}, err
	}

	arc, err := getArc(proc)
	if err != nil {
		return Stats{}, err
	}

	memAvail, err := getMemAvail(proc)
	if err != nil {
		return Stats{}, err
	}

	memPSI, err := getPSI(proc)
	if err != nil {
		return Stats{}, err
	}

	return Stats{CPUTempC: coreTemp, ARCHitPct: arc, MemAvailPct: memAvail, MemPressurePct: memPSI}, nil
}

func getPSI(proc string) (*float64, error) {
	path := filepath.Join(proc, "pressure", "memory")
	file, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	lines := strings.Split(string(file), "\n")

	var psiLine []string
	for _, l := range lines {
		fields := strings.Fields(l)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "some" {
			psiLine = fields
			break
		}
	}
	if len(psiLine) < 2 {
		return nil, fmt.Errorf("parsing %s: missing psi value", path)
	}
	value, ok := strings.CutPrefix(psiLine[1], "avg10=")
	if !ok {
		return nil, fmt.Errorf("parsing %s: missing avg10 field", path)
	}
	psi, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return nil, fmt.Errorf("parsing %s (avg10): %w", path, err)
	}
	return &psi, nil
}

func getMemAvail(proc string) (*float64, error) {
	path := filepath.Join(proc, "meminfo")
	file, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	lines := strings.Split(string(file), "\n")

	var mAvail, mTotal []string
	for _, l := range lines {
		fields := strings.Fields(l)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "MemAvailable:":
			mAvail = fields
		case "MemTotal:":
			mTotal = fields
		}
	}
	if len(mAvail) < 2 || len(mTotal) < 2 {
		return nil, fmt.Errorf("parsing %s: missing MemAvailable or MemTotal", path)
	}
	maVal, err := strconv.Atoi(mAvail[1])
	if err != nil {
		return nil, fmt.Errorf("parsing %s (MemAvailable): %w", path, err)
	}
	mtVal, err := strconv.Atoi(mTotal[1])
	if err != nil {
		return nil, fmt.Errorf("parsing %s (MemTotal): %w", path, err)
	}
	if mtVal == 0 {
		return nil, nil
	}

	pct := float64(maVal) / float64(mtVal) * 100
	return &pct, nil
}

func getArc(proc string) (*float64, error) {
	arcPath := filepath.Join(proc, "spl", "kstat", "zfs", "arcstats")
	arcFile, err := os.ReadFile(arcPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", arcPath, err)
	}
	lines := strings.Split(string(arcFile), "\n")
	var hits, misses []string

	for _, l := range lines {
		fields := strings.Fields(l)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "hits":
			hits = fields
		case "misses":
			misses = fields
		}
	}
	if len(hits) < 3 || len(misses) < 3 {
		return nil, fmt.Errorf("parsing %s: missing hits or misses", arcPath)
	}

	hitVal, err := strconv.Atoi(hits[2])
	if err != nil {
		return nil, fmt.Errorf("parsing %s (hits): %w", arcPath, err)
	}
	missesVal, err := strconv.Atoi(misses[2])
	if err != nil {
		return nil, fmt.Errorf("parsing %s (misses): %w", arcPath, err)
	}
	total := hitVal + missesVal
	if total == 0 {
		return nil, nil
	}
	pct := float64(hitVal) / float64(total) * 100
	return &pct, nil
}

func getCPUTemp(sys string) (*float64, error) {
	hw := filepath.Join(sys, "class", "hwmon")
	entries, err := os.ReadDir(hw)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("reading %s: %w", hw, err)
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
			return nil, fmt.Errorf("reading %s: %w", namePath, err)
		}
		if strings.TrimSpace(string(hName)) != "coretemp" {
			continue
		}

		cdir, err := os.ReadDir(hdir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("reading %s: %w", hdir, err)
		}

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
				return nil, fmt.Errorf("reading %s: %w", labelPath, err)
			}
			inputPath := filepath.Join(hdir, stem+"_input")
			tempValue, err := os.ReadFile(inputPath)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return nil, fmt.Errorf("reading %s: %w", inputPath, err)
			}
			s := strings.TrimSpace(string(tempValue))
			n, err := strconv.Atoi(s)
			if err != nil {
				return nil, fmt.Errorf("parsing %s: %w", inputPath, err)
			}
			if strings.TrimSpace(string(tempLabel)) == "Package id 0" {
				if n > 0 { // lets not overwrite a good reading if the package sensor returns nil
					tempC = float64(n)
					break
				}
			} else if float64(n) > tempC {
				tempC = float64(n)
			}
		}
		if tempC > 0 { // a cpu core that's on can't sit at 0, so we treat a 0 reading as nil
			tempC = tempC / 1000
			coreTemp = &tempC
		}
		break // in case the server has multiple coretemp devices
	}
	return coreTemp, nil
}
