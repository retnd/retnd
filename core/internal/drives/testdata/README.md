# Recorded smartctl output

Nothing here was written by hand and none of it was changed after it was copied. Each file is smartctl's own JSON for a real drive, taken from a public test corpus.

| file | drive | source |
| --- | --- | --- |
| `smartctl/nvme-samsung-970-evo-plus-250gb.json` | NVMe, smartctl 7.3 | prometheus-community/smartctl_exporter, `testdata/nvme-null-Samsung_SSD_970_EVO_Plus_250GB-nvme0.json`, commit 219b31b5b02f403d91b5d47179401d2f4295898b, Apache-2.0 |
| `smartctl/sata-ssd-samsung-mz7l3240.json` | SATA SSD, smartctl 7.1, Total_LBAs_Written and Wear_Leveling_Count | same repository, `testdata/sat-Samsung_based_SSDs-SAMSUNG_MZ7L3240HCHQ-00A07-sda.json` |
| `smartctl/sata-ssd-kingston-sa400.json` | SATA SSD, smartctl 7.3, Lifetime_Writes_GiB and SSD_Life_Left, exit status 4 | same repository, `testdata/sat-Phison_Driven_SSDs-KINGSTON_SA400M8120G-sda.json` |
| `smartctl/hdd-behind-megaraid-wd4000fyyx.json` | hard disk behind a MegaRAID controller, read with `-d megaraid,0`, exit status 4 | AnalogJ/scrutiny, `webapp/backend/pkg/models/testdata/smart-megaraid0.json`, commit 3de3bedc2d3828538082833239ac9e9992bafd1c, MIT |
| `smartctl/sas-hdd-hitachi-h109060sesun600g.json` | SAS hard disk, smartctl 7.3, SCSI error counter log | smartctl_exporter, `testdata/HITACHI_H109060SESUN600G_10.json`, same commit as the first row |

## What is not here

smartmontools publishes no recorded JSON of its own, and neither of the two corpora above has one for a virtual disk. The virtual disk cases in the tests are therefore built in the test: a sysfs tree with the vendor and model strings a hypervisor presents, and a smartctl document with the `smartctl.messages` and `exit_status` fields smartctl documents for a device it cannot read. They are labelled as constructed where they are used.
