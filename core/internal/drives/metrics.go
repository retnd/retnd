package drives

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/retnd/retnd/core/apicontract"
)

type family struct {
	name string
	typ  string
	help string
	rows []string
}

func quoteLabel(v string) string {
	r := strings.NewReplacer(`\\`, `\\\\`, `"`, `\"`, "\n", `\n`)
	return r.Replace(v)
}

func number(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func RenderMetrics(resp apicontract.DrivesResponse) string {
	if !resp.Enabled {
		return ""
	}
	families := map[string]*family{}
	var order []string
	add := func(name, typ, help, labels string, value float64) {
		f, ok := families[name]
		if !ok {
			f = &family{name: name, typ: typ, help: help}
			families[name] = f
			order = append(order, name)
		}
		f.rows = append(f.rows, fmt.Sprintf("%s{%s} %s", name, labels, number(value)))
	}
	ofInt := func(v *int64) (float64, bool) {
		if v == nil {
			return 0, false
		}
		return float64(*v), true
	}
	ofFloat := func(v *float64) (float64, bool) {
		if v == nil {
			return 0, false
		}
		return *v, true
	}

	drives := append([]apicontract.Drive(nil), resp.Drives...)
	sort.Slice(drives, func(i, j int) bool { return drives[i].ID < drives[j].ID })
	for _, d := range drives {
		id := `drive="` + quoteLabel(d.ID) + `"`
		add("retnd_drive_info", "gauge", "One row per drive under a backup set, with its model and kind as labels.",
			id+`,model="`+quoteLabel(d.Model)+`",kind="`+quoteLabel(d.Kind)+`"`, 1)
		for _, c := range []struct {
			name, typ, help string
			v               *int64
		}{
			{"retnd_drive_read_bytes_total", "counter", "Bytes the drive says it has read over its life.", d.ReadBytes},
			{"retnd_drive_written_bytes_total", "counter", "Bytes the drive says it has written over its life.", d.WrittenBytes},
			{"retnd_drive_read_operations_total", "counter", "Read operations the drive says it has served over its life, where it counts them.", d.ReadOps},
			{"retnd_drive_write_operations_total", "counter", "Write operations the drive says it has served over its life, where it counts them.", d.WriteOps},
			{"retnd_drive_wear_used_percent", "gauge", "How much of its life the drive says it has used, in percent. SSD and NVMe only.", d.WearUsed},
			{"retnd_drive_temperature_celsius", "gauge", "The drive's temperature.", d.TemperatureC},
		} {
			if v, ok := ofInt(c.v); ok {
				add(c.name, c.typ, c.help, id, v)
			}
		}
		if v, ok := ofFloat(d.PowerOnDays); ok {
			add("retnd_drive_power_on_hours", "gauge", "Hours the drive has been powered on.", id, v*24)
		}
		switch d.Health {
		case "passed":
			add("retnd_drive_health_passed", "gauge", "1 when the drive's own health check passes, 0 when it fails. Absent when unknown.", id, 1)
		case "failing":
			add("retnd_drive_health_passed", "gauge", "1 when the drive's own health check passes, 0 when it fails. Absent when unknown.", id, 0)
		}
		if v, ok := ofFloat(d.RatingTbw); ok {
			add("retnd_drive_rated_written_bytes", "gauge", "The endurance rating in bytes written. Never set for a hard disk.", id, v*1e12)
		}
		if y := d.YearsLeft; y != nil {
			add("retnd_drive_years_left", "gauge", "Years until the rated endurance is used up, as a mean.", id+`,basis="`+quoteLabel(y.Basis)+`"`, y.Mean)
			if v, ok := ofFloat(y.Sd); ok {
				add("retnd_drive_years_left_deviation", "gauge", "The standard deviation of the years left. Absent under four full weeks.", id, v)
			}
		}
		if w := d.Workload; w != nil {
			if v, ok := ofFloat(w.TbPerYear); ok {
				add("retnd_drive_workload_tb_per_year", "gauge", "Terabytes read and written per year at the lifetime rate. Hard disks.", id, v)
			}
			if v, ok := ofFloat(w.RatedTbPerYear); ok {
				add("retnd_drive_rated_workload_tb_per_year", "gauge", "The maker's yearly workload rating in terabytes. Hard disks.", id, v)
			}
		}
		for _, c := range []struct {
			name, help string
			v          *int64
		}{
			{"retnd_drive_retnd_read_bytes_total", "Bytes retnd itself read from this drive since retnd started. Absent where the volume cannot be mapped to one drive.", d.RetndReadBytes},
			{"retnd_drive_retnd_written_bytes_total", "Bytes retnd itself wrote to this drive since retnd started. Absent where the volume cannot be mapped to one drive.", d.RetndWrittenBytes},
		} {
			if v, ok := ofInt(c.v); ok {
				add(c.name, "counter", c.help, id, v)
			}
		}
		if r := d.Rates; r != nil {
			add("retnd_drive_read_bytes_per_second", "gauge", "Current read rate from the kernel's counters.", id, r.ReadBps)
			add("retnd_drive_write_bytes_per_second", "gauge", "Current write rate from the kernel's counters.", id, r.WriteBps)
			add("retnd_drive_read_operations_per_second", "gauge", "Current read operations per second.", id, r.ReadOpsPs)
			add("retnd_drive_write_operations_per_second", "gauge", "Current write operations per second.", id, r.WriteOpsPs)
			if v, ok := ofFloat(r.RetndReadBps); ok {
				add("retnd_drive_retnd_read_bytes_per_second", "gauge", "Bytes per second retnd itself read from this drive.", id, v)
			}
			if v, ok := ofFloat(r.RetndWriteBps); ok {
				add("retnd_drive_retnd_write_bytes_per_second", "gauge", "Bytes per second retnd itself wrote to this drive.", id, v)
			}
		}
		for _, w := range d.Warnings {
			add("retnd_drive_warning", "gauge", "1 for each warning the drive carries.", id+`,code="`+quoteLabel(w.Code)+`"`, 1)
		}
	}
	if resp.ReadAt != nil {
		if t, err := time.Parse(time.RFC3339, *resp.ReadAt); err == nil {
			add("retnd_drive_last_read_timestamp_seconds", "gauge", "When the drives' health logs were last read.", `reader="`+quoteLabel(resp.Reader)+`"`, float64(t.Unix()))
		}
	}

	var b strings.Builder
	for _, name := range order {
		f := families[name]
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", f.name, f.help, f.name, f.typ)
		for _, row := range f.rows {
			b.WriteString(row + "\n")
		}
	}
	return b.String()
}
