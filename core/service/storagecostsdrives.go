package service

import (
	"context"
	"math/big"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/drives"
	"github.com/retnd/retnd/core/internal/storagecost"
)

const bytesPerTerabyte = 1e12

func (b *BackupService) driveRows(ctx context.Context) []apicontract.Drive {
	resp, err := b.Drives(ctx)
	if err != nil {
		return nil
	}
	return resp.Drives
}

func localCopies(rows []apicontract.Drive, set string) int {
	if set == "" {
		return 0
	}
	n := 0
	for _, row := range rows {
		if row.Kind == "virtual" {
			continue
		}
		for _, id := range row.Sets {
			if id == set {
				n++
				break
			}
		}
	}
	return n
}

func ownedDrives(set string, rows []apicontract.Drive, cfg *config.Config, resolved config.ResolvedStorageCosts) []storagecost.DriveSpec {
	settings := map[string]config.DriveDevice{}
	for _, d := range cfg.Drives.Devices {
		settings[d.Path] = d
	}
	var out []storagecost.DriveSpec
	local := localCopies(rows, set)
	for _, row := range rows {
		kind := map[string]string{"nvme": "ssd", "ssd": "ssd", "hdd": "hdd"}[row.Kind]
		if kind == "" || row.SizeBytes == nil {
			continue
		}
		device, found := settings[row.Path]
		if !found {
			device = settings[drives.ControllerPath(row.Path)]
		}
		spec := storagecost.DriveSpec{
			ID: row.ID, Label: "Own " + row.Model, Kind: kind, Currency: resolved.Currency, Count: 1, Copies: 1, LocalCopies: local,
			CapacityBytes: *row.SizeBytes, PowerPricePerKWh: resolved.PowerPricePerKWh, HostSharePerMonth: resolved.HostSharePerMonth,
			LimitMonths: device.LifeLimitMonths, Watts: config.DecimalOf(device.Watts),
			PricePerDrive: config.DecimalOf(device.ReplacementPrice),
		}
		if device.ReplacementPrice == nil {
			spec.PricePerDrive, spec.PriceIsPricePaid = config.DecimalOf(device.Price), true
		}
		if device.Currency != "" {
			spec.Currency = device.Currency
		}
		if spec.Currency != resolved.Currency {
			if resolved.PowerPricePerKWh != nil {
				spec.PowerPriceUnusable = "the price of power is in " + resolved.Currency + " and this drive is priced in " + spec.Currency + ", and currencies are never added"
			}
			spec.PowerPricePerKWh, spec.HostSharePerMonth = nil, nil
		}
		if row.Model == "" {
			spec.Label = "Own " + row.Path
		}
		if row.RatingTbw != nil && kind == "ssd" {
			rated := int64(*row.RatingTbw * bytesPerTerabyte)
			spec.RatedWriteBytes = &rated
		}
		if row.Workload != nil && row.Workload.RatedTbPerYear != nil && kind == "hdd" {
			rated := int64(*row.Workload.RatedTbPerYear * bytesPerTerabyte)
			spec.RatedWorkloadBytesPerYear = &rated
		}
		if row.YearsLeft != nil {
			spec.LifeEstimateMonths = new(big.Rat).SetFloat64(row.YearsLeft.Mean * 12)
		}
		out = append(out, spec)
	}
	return out
}
