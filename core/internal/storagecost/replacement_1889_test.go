package storagecost

import (
	"strings"
	"testing"
)

const (
	replacingLine_1889         = "Replacing the drive, spread over its life"
	replacingByWritesLine_1889 = "Replacing the drive, spread over its life (charged to writes)"
)

func TestATwoDriveMirrorNamesBothPartsAndAddsUp_1889(t *testing.T) {
	pool := hddPool()
	pool.PricePerDrive = rt("110")
	row := Drive(pool, Usage{StoredBytes: 2_000_000_000_000, WrittenBytes: 200_000_000_000, ReadBytes: 400_000_000_000})
	wantLine(t, row, replacingLine_1889, 1_833_333)
	wantLine(t, row, "Power", 657_450)
	wantLine(t, row, "Share of the machine", 1_500_000)
	wantMicro(t, "a mirror of two 110 dollar disks", row.Month, 3_990_783, 399)
}

func TestThePriceIsChargedToStorageOrToWritesNeverToBoth_1889(t *testing.T) {
	d := ssd()
	d.PricePerDrive = rt("120")
	byAge := Drive(d, Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000})
	wantLine(t, byAge, replacingLine_1889, 1_000_000)
	noLine(t, byAge, replacingByWritesLine_1889)
	wantMicro(t, "by age", byAge.Month, 1_273_938, 127)

	byWrites := Drive(d, Usage{StoredBytes: 500_000_000_000, WrittenBytes: 20_000_000_000_000})
	wantLine(t, byWrites, replacingByWritesLine_1889, 4_000_000)
	noLine(t, byWrites, replacingLine_1889)
	wantMicro(t, "by writes", byWrites.Month, 4_273_938, 427)
}

func TestPowerThatIsNotEnteredMakesTheMonthUnknownAndAtLeastTheRest_1889(t *testing.T) {
	usage := Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000}
	cases := map[string]struct {
		change func(*DriveSpec)
		names  []string
		silent []string
	}{
		"no watts":     {func(d *DriveSpec) { d.Watts = nil }, []string{"drives.devices[].watts"}, []string{"power_price_per_kwh"}},
		"no kWh price": {func(d *DriveSpec) { d.PowerPricePerKWh = nil }, []string{"storage_costs.power_price_per_kwh"}, []string{"drives.devices[].watts"}},
		"neither":      {func(d *DriveSpec) { d.Watts, d.PowerPricePerKWh = nil, nil }, []string{"drives.devices[].watts", "storage_costs.power_price_per_kwh"}, nil},
	}
	for name, c := range cases {
		d := ssd()
		d.PricePerDrive, d.HostSharePerMonth = rt("120"), rt("3")
		c.change(&d)
		row := Drive(d, usage)
		if row.Month.Amount != nil {
			t.Errorf("%s: %d micro looks like the whole figure and power is missing from it", name, row.Month.Amount.Micro)
			continue
		}
		if row.Month.AtLeast == nil || row.Month.AtLeast.Micro != 2_500_000 {
			t.Errorf("%s: want at least 1.00 for the drive and 1.50 for the machine, got %+v", name, row.Month.AtLeast)
		}
		power := line(t, row, "Power")
		if power.Amount != nil {
			t.Errorf("%s: %+v", name, power)
		}
		for _, want := range c.names {
			if !strings.Contains(power.Reason, want) || !strings.Contains(row.Month.Reason, want) {
				t.Errorf("%s: the reason does not name %s: %q, %q", name, want, power.Reason, row.Month.Reason)
			}
		}
		for _, other := range c.silent {
			if strings.Contains(power.Reason, other) {
				t.Errorf("%s: the reason names %s, which is entered: %q", name, other, power.Reason)
			}
		}
	}
}

func TestPowerThatCostsNothingIsKnown_1889(t *testing.T) {
	d := ssd()
	d.PowerPricePerKWh = rt("0")
	row := Drive(d, Usage{StoredBytes: 500_000_000_000})
	wantLine(t, row, "Power", 0)
	wantMicro(t, "power from the roof", row.Month, 833_333, 83)
}
