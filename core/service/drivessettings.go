package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
)

func drivesSettingsWire(c config.Drives) apicontract.DrivesSettings {
	out := apicontract.DrivesSettings{
		Enabled: c.Enabled, ReadEverySeconds: int64(c.ReadEvery / time.Second),
		ReportFile: c.ReportFile, Smartctl: c.Smartctl,
		Devices: make([]apicontract.DriveDeviceSetting, 0, len(c.Devices)),
	}
	for _, d := range c.Devices {
		row := apicontract.DriveDeviceSetting{
			Path: d.Path, Type: d.Type, RatedTbw: d.RatedTBW, BoughtFor: d.Price, ReplacementPrice: d.ReplacementPrice,
			Currency: d.Currency, Bought: d.Bought, Watts: d.Watts,
		}
		if d.LifeLimitMonths != nil {
			v := int64(*d.LifeLimitMonths)
			row.LifeLimitMonths = &v
		}
		out.Devices = append(out.Devices, row)
	}
	return out
}

func (b *BackupService) DrivesSettings(context.Context) (apicontract.DrivesSettings, error) {
	return drivesSettingsWire(b.state.Load().inner.Config.Drives), nil
}

func (b *BackupService) UpdateDrivesSettings(ctx context.Context, req apicontract.UpdateDrivesSettingsRequest) (apicontract.DrivesSettings, error) {
	if b.configPath == "" {
		return apicontract.DrivesSettings{}, ErrConfigNotFileBacked
	}
	if req.Smartctl != nil {
		return apicontract.DrivesSettings{}, fmt.Errorf("%w: the program that reads the drives can only be named in the configuration file (drives.smartctl), not through the API", ErrInvalidRequest)
	}
	if req.Enabled == nil && req.ReadEverySeconds == nil && req.ReportFile == nil && req.Devices == nil {
		return apicontract.DrivesSettings{}, fmt.Errorf("%w: this patch changes nothing; name at least one setting of the drives block", ErrInvalidRequest)
	}

	b.configMu.Lock()
	defer b.configMu.Unlock()

	cfg, err := config.Load(b.configPath)
	if err != nil {
		return apicontract.DrivesSettings{}, fmt.Errorf("service: re-reading configuration: %w", err)
	}

	if req.Enabled != nil && !*req.Enabled {
		cfg.DrivesBlock = nil
	} else {
		if cfg.DrivesBlock == nil {
			cfg.DrivesBlock = &config.DrivesBlock{}
		}
		blk := cfg.DrivesBlock
		if req.ReadEverySeconds != nil {
			d := config.Duration(time.Duration(*req.ReadEverySeconds) * time.Second)
			blk.ReadEvery = &d
		}
		if req.ReportFile != nil {
			blk.ReportFile = *req.ReportFile
		}
		if req.Devices != nil {
			blk.Devices = make([]config.DriveDevice, 0, len(*req.Devices))
			for _, d := range *req.Devices {
				row := config.DriveDevice{
					Path: d.Path, Type: d.Type, RatedTBW: d.RatedTbw, Price: d.BoughtFor, ReplacementPrice: d.ReplacementPrice,
					Currency: d.Currency, Bought: d.Bought, Watts: d.Watts,
				}
				if d.LifeLimitMonths != nil {
					v := int(*d.LifeLimitMonths)
					row.LifeLimitMonths = &v
				}
				blk.Devices = append(blk.Devices, row)
			}
		}
	}

	if err := b.persistConfig(cfg); err != nil {
		if errors.Is(err, ErrInvalidRequest) {
			msg := strings.TrimPrefix(strings.ReplaceAll(err.Error(), ".price:", ".bought_for:"), ErrInvalidRequest.Error()+": ")
			return apicontract.DrivesSettings{}, fmt.Errorf("%w: %s", ErrInvalidRequest, msg)
		}
		return apicontract.DrivesSettings{}, err
	}
	return b.DrivesSettings(ctx)
}
