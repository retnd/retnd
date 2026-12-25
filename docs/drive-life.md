# Drive life

retnd can show how much each drive under a backup set has read and written over its life, its health, how much of its rated endurance an SSD or NVMe has used, and how many years are left at the current rate. It reads that from the drive itself with `smartctl`. It never runs a self-test and never writes to a device, and reading a drive's health log does not wear it out.

The feature is off until a `drives:` block exists in `config.yaml`. `drives: {}` turns it on with the defaults.

```yaml
drives:
  read_every: 24h
  smartctl: /usr/sbin/smartctl
  report_file: /var/lib/retnd/smart.json
  devices:
    - path: /dev/nvme0n1
      rated_tbw: 600
    - path: /dev/sda
      type: sat+megaraid,0
```

- `devices` lists the drives retnd may read. A drive under a backup set that is not listed is shown, with a line saying how to add it.
- `type` is the `smartctl -d` type, for a disk behind a RAID controller.
- `rated_tbw` is the maker's endurance rating in terabytes written. It wins over the table and over the wear percentage.
- `price`, `currency`, `bought`, `life_limit_months` and `watts` are for the cost comparison and are not used here.
- `read_every` is how often the health log is read (default 24h, at least 1h).

## Where smartctl comes from

`smartctl` is GPL software. retnd runs it as a separate program and does not ship it, and the container image (distroless) does not contain it. Two ways to give retnd readings:

1. A `smartctl` on the path (or at `smartctl:`). In a container that means a drive passed in with `devices:`, the `SYS_RAWIO` capability (`SYS_ADMIN` for NVMe) and a `smartctl` binary mounted in. When the device cannot be opened, the page says so and says how to allow it.
2. A report file the host writes. Run this from cron or a systemd timer on the host and point `report_file` at the result:

```sh
{ echo '['; smartctl --json --info --health --attributes --nocheck=standby /dev/nvme0; echo ','; smartctl --json --info --health --attributes --nocheck=standby -d sat+megaraid,0 /dev/sda; echo ']'; } > /var/lib/retnd/smart.json
```

The file can be a JSON array of smartctl documents, an object with a `devices` array, or one document. A document matches a configured device by its `device.name` and, for a RAID controller, its type. The file's own modification time is the time of the reading.

## How the years are worked out

- The rating comes from `rated_tbw`, then from the table built into retnd (`core/internal/drives/ratings.json`, with the maker's source link and the day it was collected), then, once the drive reports more than 5% of its life used, from what it has written so far divided by that fraction.
- With four full weeks of readings, the years left are the remaining rated writes divided by the mean weekly writes, and the standard deviation follows from the spread of the weekly totals. With less, retnd uses the lifetime average (bytes written over power-on time) and gives no deviation.
- A counter that goes backwards starts a new series, so a swapped drive does not inherit the old one's history.
- A drive past its rating shows 0 years and a warning.
- A hard disk never gets years. It gets a workload (terabytes read and written per year) against the maker's yearly rating when the table has one.
- Virtual disks and network shares have nothing to read and say so.

## Where it shows

`GET /api/v1/drives`, `retnd drives [--json]` and the `retnd_drive_*` metrics on the scrape endpoint. The metrics carry no series for what a drive did not report.

Rates come from `/proc/diskstats`, counting each physical drive once however many partitions, LVM, md or device-mapper layers sit above it.

## The ratings table

`scripts/drives/compact-ratings.py <collected-ratings.json> core/internal/drives/ratings.json` rebuilds the table from the collected ratings, keeping the model patterns, the rating, the source link and the confidence.
