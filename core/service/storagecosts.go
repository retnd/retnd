package service

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/storagecost"
)

const storageCostsNote = "An estimate from list prices, with taxes and discounts left out. A drive at home is one copy in one place, a provider keeps its own copies somewhere else, so read the copies and places next to every price."

func (b *BackupService) StorageCosts(ctx context.Context, set string) (apicontract.StorageCostsResponse, error) {
	cfg := b.state.Load().inner.Config
	artifacts, err := b.ListArtifacts(ctx, ArtifactFilter{BackupSetID: set})
	if err != nil {
		return apicontract.StorageCostsResponse{}, err
	}
	resolved := cfg.StorageCostsResolved()
	file, problem := openPriceFile(resolved.PriceFile)
	now := time.Now().UTC()
	return storageCostsResponse(set, resolved, file, problem, artifactUsage(artifacts, now), ownedDrives(set, b.driveRows(ctx), cfg, resolved), now), nil
}

func openPriceFile(path string) (storagecost.File, string) {
	file, err := storagecost.Open(path)
	if err == nil {
		return file, ""
	}
	shipped, shippedErr := storagecost.Shipped()
	if shippedErr != nil {
		return storagecost.File{}, shippedErr.Error()
	}
	return shipped, err.Error()
}

func artifactUsage(artifacts []Artifact, now time.Time) storagecost.Usage {
	var u storagecost.Usage
	monthAgo := now.AddDate(0, 0, -30)
	for _, a := range artifacts {
		if a.State == "RETIRED" || a.SizeBytes <= 0 {
			continue
		}
		u.StoredBytes += a.SizeBytes
		u.Objects++
		if a.DiscoveredAt.After(monthAgo) {
			u.WrittenBytes += a.SizeBytes
			u.PutOps++
		}
	}
	u.RestoreBytes, u.RestoreObjects = u.StoredBytes, u.Objects
	return u
}

func storageCostsResponse(set string, resolved config.ResolvedStorageCosts, file storagecost.File, problem string, usage storagecost.Usage, drives []storagecost.DriveSpec, now time.Time) apicontract.StorageCostsResponse {
	rows := storagecost.Compare(file.Entries, drives, resolved.Compare, now, usage, storagecost.Options{})
	source := "shipped"
	if resolved.PriceFile != "" && problem == "" {
		source = "custom"
	}
	out := apicontract.StorageCostsResponse{
		Currency:  resolved.Currency,
		Note:      storageCostsNote,
		PriceFile: apicontract.StoragePriceFile{CollectedOn: file.CollectedOn, Source: source},
		Usage: apicontract.StorageCostUsage{
			StoredBytes: usage.StoredBytes, Objects: usage.Objects, WrittenBytesPerMonth: usage.WrittenBytes,
			PutOpsPerMonth: usage.PutOps, ReadBytesPerMonth: usage.ReadBytes,
			RestoreBytes: usage.RestoreBytes, RestoreObjects: usage.RestoreObjects,
		},
		Columns: make([]apicontract.StorageCostColumn, 0, len(rows)),
	}
	if set != "" {
		out.Set = &set
	}
	if problem != "" {
		out.PriceFile.Problem = &problem
	}
	ownCurrency := map[string]string{}
	for _, d := range drives {
		ownCurrency[d.ID] = d.Currency
	}
	for _, r := range rows {
		col := storageCostColumn(r)
		if own, ok := ownCurrency[r.ID]; ok && r.Kind == "drive" && own != resolved.Currency && (resolved.PowerPricePerKWh != nil || resolved.HostSharePerMonth != nil) {
			col.Caveats = append(col.Caveats, "The price of power and the share of the machine are in "+resolved.Currency+" and this drive is priced in "+own+", so they are left out here; currencies are never added.")
		}
		out.Columns = append(out.Columns, col)
	}
	return out
}

func storageCostColumn(r storagecost.Row) apicontract.StorageCostColumn {
	rates := map[string]storagecost.Rate{}
	for _, rate := range r.Rates {
		rates[rate.Item] = rate
	}
	rateCell := func(item string) apicontract.StorageCostCell {
		rate, ok := rates[item]
		if !ok {
			reason := "this column has no such price"
			return apicontract.StorageCostCell{Reason: &reason}
		}
		cell := apicontract.StorageCostCell{Value: rate.Decimal, AtLeast: rate.AtLeast}
		if rate.Reason != "" {
			cell.Reason = &rate.Reason
		}
		return cell
	}
	col := apicontract.StorageCostColumn{
		ID: r.ID, Kind: r.Kind, Label: r.Label, Currency: r.Currency, Copies: r.Copies, Places: r.Places,
		MinimumStorageDays: r.MinDays, EarlyDeleteCharged: r.EarlyFee, Caveats: append([]string{}, r.Caveats...),
		Lines: make([]apicontract.StorageCostLine, 0, len(r.Lines)),
		Cells: apicontract.StorageCostCells{
			StoredPerGbMonth: rateCell("Stored"), Per1000Writes: rateCell("1,000 writes"), Per1000Reads: rateCell("1,000 reads"),
			PerGbWritten: rateCell("Written"), PerGbRead: rateCell("Read back"), PerGbSentOut: rateCell("Sent out"),
			MonthlyForSet: totalCell(r.Month), FullRestore: totalCell(r.Restore),
		},
	}
	col.Redundancy = redundancyOf(r)
	if r.LimitedBy != "" {
		col.LimitedBy = &r.LimitedBy
	}
	if r.PricesFrom != "" {
		col.PricesFrom = &r.PricesFrom
	}
	if r.Source != "" {
		col.SourceURL = &r.Source
	}
	if r.Converted != nil {
		s := microText(r.Converted.Micro)
		col.Converted = &s
	}
	for _, l := range r.Lines {
		line := apicontract.StorageCostLine{Item: l.Item}
		if l.Amount != nil {
			s := microText(l.Amount.Micro)
			line.Value = &s
		}
		if l.Reason != "" {
			line.Reason = &l.Reason
		}
		col.Lines = append(col.Lines, line)
	}
	return col
}

func totalCell(t storagecost.Total) apicontract.StorageCostCell {
	var cell apicontract.StorageCostCell
	if t.Amount != nil {
		s := microText(t.Amount.Micro)
		cell.Value = &s
	}
	if t.AtLeast != nil {
		s := microText(t.AtLeast.Micro)
		cell.AtLeast = &s
	}
	if t.Reason != "" {
		cell.Reason = &t.Reason
	}
	return cell
}

func microText(micro int64) string {
	whole, frac := new(big.Int).DivMod(big.NewInt(micro), big.NewInt(1_000_000), new(big.Int))
	text := strings.TrimRight(fmt.Sprintf("%06d", frac.Int64()), "0")
	if len(text) < 2 {
		text = fmt.Sprintf("%-2s", text)
		text = strings.ReplaceAll(text, " ", "0")
	}
	return whole.String() + "." + text
}

func redundancyOf(r storagecost.Row) apicontract.StorageCostRedundancy {
	var out apicontract.StorageCostRedundancy
	if r.Copies == nil {
		reason := "not stated by the provider"
		out.CopiesReason = &reason
	}
	if r.Kind == "drive" {
		scheme := "your own drive: one copy on each drive that holds the set, all in the place the drive sits"
		out.Scheme = &scheme
		return out
	}
	red := r.Redundancy
	if red == nil {
		return out
	}
	text := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	out.Scheme, out.PlacesKind, out.DesignedDurability = text(red.Scheme), text(red.PlacesKind), text(red.DesignedDurability)
	out.Quote, out.SourceURL = text(red.Quote), text(red.SourceURL)
	out.PlacesAtLeast = red.PlacesAtLeast
	return out
}
