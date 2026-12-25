package storagecost

import "math/big"

const (
	lifeLine = "Drive price over its life (charged to storage)"
	wearLine = "Drive wear (charged to writes)"
)

func Drive(d DriveSpec, u Usage) Row {
	count, copies := int64(max(d.Count, 1)), max(d.Copies, 1)
	places := 1
	label := d.Label
	if label == "" {
		label = d.ID
	}
	row := Row{ID: d.ID, Label: label, Kind: "drive", Currency: d.Currency, Copies: &copies, Places: &places}
	if d.LocalCopies > 0 {
		local := d.LocalCopies
		row.Copies = &local
	}
	usable := ratio(count*d.CapacityBytes, int64(copies))
	share := quo(rat(u.StoredBytes), usable)
	hdd := d.Kind == "hdd"

	var age *big.Rat
	for _, m := range []*big.Rat{d.LifeEstimateMonths, limitRat(d.LimitMonths)} {
		if m != nil && (age == nil || m.Cmp(age) < 0) {
			age = m
		}
	}
	var endurance *big.Rat
	switch {
	case hdd && d.RatedWorkloadBytesPerYear != nil && age != nil:
		endurance = mul(ratio(*d.RatedWorkloadBytesPerYear, 12), age)
	case !hdd && d.RatedWriteBytes != nil:
		endurance = rat(*d.RatedWriteBytes)
	}
	wearOf := func(written, read int64) *big.Rat {
		if hdd {
			return quo(add(mul(rat(written), rat(int64(copies))), rat(read)), rat(count))
		}
		return quo(mul(rat(written), rat(int64(copies))), rat(count))
	}
	driveWritten, driveRead := u.DriveWrittenBytes, u.DriveReadBytes
	if driveWritten == 0 {
		driveWritten = u.WrittenBytes
	}
	if driveRead == 0 {
		driveRead = u.ReadBytes
	}
	driveWear, scopeWear := wearOf(driveWritten, driveRead), wearOf(u.WrittenBytes, u.ReadBytes)

	l := newLedger()
	var poolPrice *big.Rat
	if d.PricePerDrive != nil {
		poolPrice = mul(d.PricePerDrive, rat(count))
	}
	fixed := new(big.Rat)
	switch {
	case poolPrice == nil:
		l.missing(lifeLine, "the price paid is not entered, set drives.devices[].price for this drive")
	case age == nil:
		l.missing(lifeLine, "there is no life estimate and no life limit")
	case endurance == nil:
		l.missing(lifeLine, "the rated endurance or yearly workload is unknown")
	default:
		wearMonths := (*big.Rat)(nil)
		if driveWear.Sign() > 0 {
			wearMonths = quo(endurance, driveWear)
		}
		if wearMonths != nil && wearMonths.Cmp(age) < 0 {
			row.LimitedBy = "writes"
			l.add(wearLine, mul(quo(poolPrice, wearMonths), quo(scopeWear, driveWear)))
		} else {
			row.LimitedBy = "age"
			fixed = quo(poolPrice, age)
			l.add(lifeLine, mul(fixed, share))
		}
	}

	var power *big.Rat
	if d.Watts != nil && d.PowerPricePerKWh != nil {
		power = mul(mul(mul(quo(d.Watts, rat(1000)), rat(count)), hoursInMonth), d.PowerPricePerKWh)
		fixed = add(fixed, power)
		l.add("Power", mul(power, share))
	} else {
		l.note("the watts or the price of power are not entered, so power is not counted")
	}
	if d.HostSharePerMonth != nil && d.HostSharePerMonth.Sign() > 0 {
		fixed = add(fixed, d.HostSharePerMonth)
		l.add("Share of the machine", mul(d.HostSharePerMonth, share))
	}
	row.Month = l.total()
	row.Caveats = l.caveats
	row.Lines = l.lines

	perByte := func(copiesFactor int64) *big.Rat {
		if d.PricePerDrive == nil || endurance == nil {
			return nil
		}
		return quo(mul(d.PricePerDrive, rat(copiesFactor)), endurance)
	}
	perGB := func(r *big.Rat) *big.Rat {
		if r == nil {
			return nil
		}
		return mul(r, rat(bytesPerGB))
	}
	perThousand := func(r *big.Rat) *big.Rat {
		if r == nil || u.MeanOpBytes == 0 {
			return nil
		}
		return mul(mul(r, rat(u.MeanOpBytes)), rat(1000))
	}
	var stored *big.Rat
	if row.LimitedBy != "" {
		stored = quo(mul(fixed, rat(bytesPerGB)), usable)
	}
	written := perByte(int64(copies))
	rates := []Rate{
		rateWithReason("Stored", "GB month", stored, "the price (drives.devices[].price), the rating or the life is not known"),
		rateWithReason("Written", "GB", perGB(written), "the price (drives.devices[].price) or the rating is not known"),
		rateWithReason("1,000 writes", "1,000", perThousand(written), "the price (drives.devices[].price), the rating or the mean write size is not known"),
	}
	if hdd {
		read := perByte(1)
		rates = append(rates,
			rateWithReason("Read back", "GB", perGB(read), "the price (drives.devices[].price) or the rating is not known"),
			rateWithReason("1,000 reads", "1,000", perThousand(read), "the price, the rating or the mean read size is not known"))
	} else {
		free := Rate{Item: "Read back", Per: "GB", Decimal: decimal(new(big.Rat)), Reason: "reads do not wear flash, and power is in the monthly figure"}
		rates = append(rates, free, Rate{Item: "1,000 reads", Per: "1,000", Decimal: free.Decimal, Reason: free.Reason})
	}
	row.Rates = rates

	row.Restore = driveRestore(d, u, row.LimitedBy, poolPrice, endurance, count)
	return row
}

func limitRat(n *int) *big.Rat {
	if n == nil {
		return nil
	}
	return rat(int64(*n))
}

func rateWithReason(item, per string, v *big.Rat, reason string) Rate {
	if v == nil {
		return Rate{Item: item, Per: per, Reason: reason}
	}
	return Rate{Item: item, Per: per, Decimal: decimal(v)}
}

func driveRestore(d DriveSpec, u Usage, limitedBy string, poolPrice, endurance *big.Rat, count int64) Total {
	if u.RestoreBytes == 0 || d.Kind != "hdd" || limitedBy == "age" {
		return Total{Amount: amount(new(big.Rat))}
	}
	if poolPrice == nil || endurance == nil {
		return Total{Reason: "the price (drives.devices[].price) or the rating is not known"}
	}
	return Total{Amount: amount(mul(poolPrice, quo(ratio(u.RestoreBytes, count), endurance)))}
}
