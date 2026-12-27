package config

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultDrivesReadEvery = 24 * time.Hour
	MinDrivesReadEvery     = time.Hour
)

var (
	drivesDeviceType = regexp.MustCompile(`^[a-z0-9][a-z0-9,+_-]*$`)
	drivesCurrency   = regexp.MustCompile(`^[A-Z]{3}$`)
)

type DrivesBlock struct {
	Devices    []DriveDevice `yaml:"devices,omitempty"`
	ReadEvery  *Duration     `yaml:"read_every,omitempty"`
	ReportFile string        `yaml:"report_file,omitempty"`
	Smartctl   string        `yaml:"smartctl,omitempty"`
}

type DriveDevice struct {
	Path             string   `yaml:"path"`
	Type             string   `yaml:"type,omitempty"`
	RatedTBW         *float64 `yaml:"rated_tbw,omitempty"`
	Price            *float64 `yaml:"price,omitempty"`
	ReplacementPrice *float64 `yaml:"replacement_price,omitempty"`
	Currency         string   `yaml:"currency,omitempty"`
	Bought           string   `yaml:"bought,omitempty"`
	LifeLimitMonths  *int     `yaml:"life_limit_months,omitempty"`
	Watts            *float64 `yaml:"watts,omitempty"`
}

type Drives struct {
	Enabled    bool
	ReadEvery  time.Duration
	ReportFile string
	Smartctl   string
	Devices    []DriveDevice
}

func (c *Config) resolveDrives(v *validator) {
	if c.DrivesBlock == nil {
		c.Drives = Drives{ReadEvery: DefaultDrivesReadEvery}
		return
	}
	b := *c.DrivesBlock
	out := Drives{Enabled: true, ReadEvery: DefaultDrivesReadEvery, ReportFile: b.ReportFile, Smartctl: b.Smartctl}
	const p = "drives"

	if b.ReadEvery != nil {
		if d := b.ReadEvery.Duration(); d < MinDrivesReadEvery {
			v.addf("%s.read_every: %s is below the %s floor", p, d, MinDrivesReadEvery)
		} else {
			out.ReadEvery = d
		}
	}
	if b.ReportFile != "" && !filepath.IsAbs(b.ReportFile) {
		v.addf("%s.report_file: %q must be an absolute path", p, b.ReportFile)
	}
	if b.Smartctl != "" && !filepath.IsAbs(b.Smartctl) {
		v.addf("%s.smartctl: %q must be an absolute path", p, b.Smartctl)
	}

	seen := map[string]bool{}
	for i, d := range b.Devices {
		dp := p + ".devices[" + strconv.Itoa(i) + "]"
		if !strings.HasPrefix(d.Path, "/dev/") || strings.ContainsAny(d.Path, " \t\n") || filepath.Clean(d.Path) != d.Path {
			v.addf("%s.path: %q must be a clean device path under /dev", dp, d.Path)
		} else if seen[d.Path] {
			v.addf("%s.path: %q is listed twice", dp, d.Path)
		}
		seen[d.Path] = true
		if d.Type != "" && !drivesDeviceType.MatchString(d.Type) {
			v.addf("%s.type: %q is not a smartctl -d value", dp, d.Type)
		}
		if d.RatedTBW != nil && *d.RatedTBW <= 0 {
			v.addf("%s.rated_tbw: must be above 0 terabytes written", dp)
		}
		if d.Price != nil && *d.Price < 0 {
			v.addf("%s.price: must not be negative", dp)
		}
		if d.ReplacementPrice != nil && *d.ReplacementPrice < 0 {
			v.addf("%s.replacement_price: must not be negative", dp)
		}
		if d.Price != nil || d.ReplacementPrice != nil {
			if !drivesCurrency.MatchString(d.Currency) {
				v.addf("%s.currency: a price needs a three letter currency code such as USD", dp)
			}
		} else if d.Currency != "" && !drivesCurrency.MatchString(d.Currency) {
			v.addf("%s.currency: %q is not a three letter currency code", dp, d.Currency)
		}
		if d.Bought != "" {
			if _, err := time.Parse("2006-01-02", d.Bought); err != nil {
				v.addf("%s.bought: %q must be a date written YYYY-MM-DD", dp, d.Bought)
			}
		}
		if d.LifeLimitMonths != nil && *d.LifeLimitMonths <= 0 {
			v.addf("%s.life_limit_months: must be above 0", dp)
		}
		if d.Watts != nil && *d.Watts < 0 {
			v.addf("%s.watts: must not be negative", dp)
		}
	}
	out.Devices = append([]DriveDevice(nil), b.Devices...)
	c.Drives = out
}
