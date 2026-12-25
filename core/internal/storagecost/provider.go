package storagecost

import (
	"fmt"
	"math/big"
	"time"
)

func tierCost(tiers []Tier, qty *big.Rat) (*big.Rat, bool) {
	cost := new(big.Rat)
	lower := new(big.Rat)
	for _, t := range tiers {
		upper := qty
		if t.UpToGB != nil {
			upper = minRat(qty, rat(*t.UpToGB))
		}
		if upper.Cmp(lower) > 0 {
			if t.PerGB == nil {
				return nil, false
			}
			cost = add(cost, mul(sub(upper, lower), t.PerGB))
		}
		if t.UpToGB == nil || rat(*t.UpToGB).Cmp(qty) >= 0 {
			break
		}
		lower = rat(*t.UpToGB)
	}
	return cost, true
}

func tierPriceAt(tiers []Tier, qty *big.Rat) *big.Rat {
	for _, t := range tiers {
		if t.UpToGB == nil || rat(*t.UpToGB).Cmp(qty) >= 0 {
			return t.PerGB
		}
	}
	return nil
}

func positive(r *big.Rat) *big.Rat {
	if r.Sign() < 0 {
		return new(big.Rat)
	}
	return r
}

func rateOf(item, per string, v *big.Rat) Rate {
	if v == nil {
		return Rate{Item: item, Per: per, Reason: "the provider does not publish this price"}
	}
	return Rate{Item: item, Per: per, Decimal: decimal(v)}
}

func Provider(p Price, u Usage) Row {
	unit := int64(bytesPerGB)
	kbBytes := int64(1000)
	if p.GBDefinition == "GiB" {
		unit, kbBytes = bytesPerGiB, 1024
	}
	units := func(b int64) *big.Rat { return ratio(b, unit) }
	label := p.Label
	if label == "" {
		label = p.ID
	}
	row := Row{ID: p.ID, Label: label, Kind: "provider", Currency: p.Currency, Copies: p.Copies, Places: p.Places, Redundancy: p.Redundancy,
		PricesFrom: p.ValidFrom, Source: p.SourceURL, MinDays: p.MinStorageDays, EarlyFee: p.MinStorageDays != nil && *p.MinStorageDays > 0}

	l := newLedger()
	billed := u.StoredBytes
	switch {
	case p.MinObjectKB == nil && u.StoredBytes > 0:
		l.note("the provider does not publish a small object minimum, so none is applied")
	case p.MinObjectKB != nil && *p.MinObjectKB > 0:
		minBytes := int64(*p.MinObjectKB) * kbBytes
		if u.Objects == 0 {
			l.note(fmt.Sprintf("objects under %d KB are billed as %d KB, but the object count is unknown, so the minimum is not applied", *p.MinObjectKB, *p.MinObjectKB))
		} else if u.StoredBytes/u.Objects < minBytes {
			billed = u.Objects * minBytes
		}
	}
	storedUnits := units(billed)
	chargeable := positive(sub(storedUnits, rat(p.FreeStorageGB)))
	if cost, ok := tierCost(p.Storage, chargeable); ok && len(p.Storage) > 0 {
		l.add("Storage", cost)
	} else {
		l.missing("Storage", "the storage price is not published")
	}

	if p.PutPer1000 != nil {
		ops := positive(sub(rat(u.PutOps), rat(p.FreePut)))
		l.add("Writes (PUT)", mul(quo(ops, rat(1000)), p.PutPer1000))
	} else if u.PutOps > 0 {
		l.missing("Writes (PUT)", "the price per write is not published")
	}
	if p.GetPer1000 != nil {
		ops := positive(sub(rat(u.GetOps), rat(p.FreeGet)))
		l.add("Reads (GET)", mul(quo(ops, rat(1000)), p.GetPer1000))
	} else if u.GetOps > 0 {
		l.missing("Reads (GET)", "the price per read is not published")
	}

	if u.WrittenBytes > 0 {
		if p.IngressPerGB != nil {
			l.add("Ingress", mul(units(u.WrittenBytes), p.IngressPerGB))
		} else {
			l.note("the provider does not state a price for data sent in, so none is counted")
		}
	}
	if u.ReadBytes > 0 {
		if price := p.RetrievalPerGB["standard"]; price != nil {
			l.add("Retrieval", mul(units(u.ReadBytes), price))
		} else {
			l.missing("Retrieval", "the retrieval price is not published")
		}
	}
	freeEgress := func() *big.Rat {
		free := add(rat(p.FreeEgressGB), mul(rat(p.FreeEgressXStored), units(u.StoredBytes)))
		return free
	}
	egress := func(bytes int64) (*big.Rat, bool) {
		qty := positive(sub(units(bytes), freeEgress()))
		return tierCost(p.Egress, qty)
	}
	if u.EgressBytes > 0 {
		if cost, ok := egress(u.EgressBytes); ok && len(p.Egress) > 0 {
			l.add("Egress", cost)
		} else {
			l.missing("Egress", "the egress price is not published")
		}
	}
	if u.EarlyDeleteBytes > 0 {
		switch p.MinStorageDays {
		case nil:
			l.missing("Early deletion", "the minimum storage time is not published")
		default:
			left := int64(*p.MinStorageDays - u.EarlyDeleteAgeDays)
			price := tierPriceAt(p.Storage, storedUnits)
			if price == nil {
				l.missing("Early deletion", "the storage price is not published")
			} else if left <= 0 {
				l.add("Early deletion", new(big.Rat))
			} else {
				l.add("Early deletion", mul(mul(units(u.EarlyDeleteBytes), price), ratio(left, daysInMonth)))
			}
		}
	}
	if p.MonthlyMinimum != nil {
		switch p.MonthlyMinimumKind {
		case "base":
			l.add("Monthly base price", p.MonthlyMinimum)
		case "floor":
			if short := sub(p.MonthlyMinimum, l.sum); short.Sign() > 0 {
				l.add("Minimum monthly charge", short)
			}
		}
	}
	row.Month = l.total()
	row.Caveats = l.caveats
	row.Lines = l.lines

	row.Rates = []Rate{
		rateOf("Stored", "GB month", tierPriceAt(p.Storage, chargeable)),
		rateOf("1,000 writes", "1,000", p.PutPer1000),
		rateOf("1,000 reads", "1,000", p.GetPer1000),
		rateOf("Written", "GB", p.IngressPerGB),
		rateOf("Read back", "GB", p.RetrievalPerGB["standard"]),
		rateOf("Sent out", "GB", tierPriceAt(p.Egress, positive(sub(units(u.EgressBytes), freeEgress())))),
	}

	row.Restore = restore(p, u, units, egress)
	return row
}

func restore(p Price, u Usage, units func(int64) *big.Rat, egress func(int64) (*big.Rat, bool)) Total {
	if u.RestoreBytes == 0 {
		return Total{Reason: "no restore size was given"}
	}
	l := newLedger()
	tier := u.RestoreTier
	if tier == "" {
		tier = "standard"
	}
	if price := p.RetrievalPerGB[tier]; price != nil {
		l.add("Retrieval", mul(units(u.RestoreBytes), price))
	} else {
		l.missing("Retrieval", "the "+tier+" retrieval price is not published")
	}
	switch {
	case p.GetPer1000 == nil:
		l.missing("Reads (GET)", "the price per read is not published")
	case p.GetPer1000.Sign() == 0:
		l.add("Reads (GET)", new(big.Rat))
	case u.RestoreObjects == 0:
		l.missing("Reads (GET)", "the object count is unknown")
	default:
		l.add("Reads (GET)", mul(ratio(u.RestoreObjects, 1000), p.GetPer1000))
	}
	if cost, ok := egress(u.RestoreBytes); ok && len(p.Egress) > 0 {
		l.add("Egress", cost)
	} else {
		l.missing("Egress", "the egress price is not published")
	}
	return l.total()
}

func Select(prices []Price, id string, on time.Time) (Price, bool) {
	day := on.UTC().Format("2006-01-02")
	for _, p := range prices {
		if p.ID != id || (p.ValidFrom != "" && day < p.ValidFrom) || (p.ValidUntil != "" && day >= p.ValidUntil) {
			continue
		}
		return p, true
	}
	return Price{}, false
}

func Convert(rows []Row, o Options) {
	for i := range rows {
		rate := o.Rates[rows[i].Currency]
		if rows[i].Currency == o.ReportCurrency || rate == nil || rows[i].Month.Amount == nil {
			continue
		}
		rows[i].Converted = amount(mul(ratio(rows[i].Month.Amount.Micro, 1_000_000), rate))
	}
}

func Compare(prices []Price, drives []DriveSpec, ids []string, on time.Time, u Usage, o Options) []Row {
	rows := make([]Row, 0, len(drives)+len(ids))
	for _, d := range drives {
		rows = append(rows, Drive(d, u))
	}
	for _, id := range ids {
		p, ok := Select(prices, id, on)
		if !ok {
			reason := "no price for " + id + " in force on " + on.UTC().Format("2006-01-02")
			rows = append(rows, Row{ID: id, Label: id, Kind: "provider", Rates: []Rate{}, Lines: []Line{},
				Month: Total{Reason: reason}, Restore: Total{Reason: reason}})
			continue
		}
		rows = append(rows, Provider(p, u))
	}
	Convert(rows, o)
	return rows
}
