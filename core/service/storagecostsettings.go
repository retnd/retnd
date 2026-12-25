package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
)

func storageCostSettingsOf(cfg *config.Config) apicontract.StorageCostSettings {
	resolved := cfg.StorageCostsResolved()
	out := apicontract.StorageCostSettings{
		Currency:           resolved.Currency,
		Compare:            append([]string{}, resolved.Compare...),
		AvailableProviders: []apicontract.StorageCostProvider{},
	}
	if cfg.StorageCosts != nil {
		out.PowerPricePerKwh = cfg.StorageCosts.PowerPricePerKWh
		out.HostSharePerMonth = cfg.StorageCosts.HostSharePerMonth
	}
	if resolved.PriceFile != "" {
		out.PriceFile = &resolved.PriceFile
	}
	file, _ := openPriceFile(resolved.PriceFile)
	seen := map[string]bool{}
	for _, e := range file.Entries {
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		label := e.Label
		if label == "" {
			label = e.ID
		}
		out.AvailableProviders = append(out.AvailableProviders, apicontract.StorageCostProvider{ID: e.ID, Label: label})
	}
	return out
}

func (b *BackupService) StorageCostSettings(context.Context) (apicontract.StorageCostSettings, error) {
	return storageCostSettingsOf(b.state.Load().inner.Config), nil
}

func (b *BackupService) UpdateStorageCostSettings(_ context.Context, req apicontract.UpdateStorageCostSettingsRequest) (apicontract.StorageCostSettings, error) {
	if b.configPath == "" {
		return apicontract.StorageCostSettings{}, ErrConfigNotFileBacked
	}
	if req.Compare == nil && req.Currency == nil && req.HostSharePerMonth == nil && req.PowerPricePerKwh == nil && req.PriceFile == nil {
		return apicontract.StorageCostSettings{}, fmt.Errorf("%w: this patch changes nothing; name at least one storage_costs setting", ErrInvalidRequest)
	}

	b.configMu.Lock()
	defer b.configMu.Unlock()

	cfg, err := config.Load(b.configPath)
	if err != nil {
		return apicontract.StorageCostSettings{}, fmt.Errorf("service: re-reading configuration: %w", err)
	}
	blk := cfg.StorageCosts
	if blk == nil {
		blk = &config.StorageCosts{}
	}
	if req.PowerPricePerKwh != nil {
		blk.PowerPricePerKWh = clearedWhenNegative(req.PowerPricePerKwh)
	}
	if req.HostSharePerMonth != nil {
		blk.HostSharePerMonth = clearedWhenNegative(req.HostSharePerMonth)
	}
	if req.Currency != nil {
		blk.Currency = strings.ToUpper(strings.TrimSpace(*req.Currency))
	}
	if req.PriceFile != nil {
		blk.PriceFile = strings.TrimSpace(*req.PriceFile)
	}
	if req.Compare != nil {
		blk.Compare = req.Compare
		if len(req.Compare) == 0 {
			blk.Compare = nil
		}
	}
	if blk.PowerPricePerKWh == nil && blk.HostSharePerMonth == nil && blk.Currency == "" && blk.PriceFile == "" && len(blk.Compare) == 0 {
		cfg.StorageCosts = nil
	} else {
		cfg.StorageCosts = blk
	}

	if err := b.persistConfig(cfg); err != nil {
		return apicontract.StorageCostSettings{}, err
	}
	return storageCostSettingsOf(b.state.Load().inner.Config), nil
}

func clearedWhenNegative(v *float64) *float64 {
	if *v < 0 {
		return nil
	}
	return v
}
