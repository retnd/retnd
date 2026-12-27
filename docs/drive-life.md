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
- `replacement_price`, `price`, `currency`, `bought`, `life_limit_months` and `watts` are for the cost comparison and are not used here. `replacement_price` is what a new drive like it costs today, in `currency`, and the comparison is worked out from it. `price` is what you paid, used when there is no replacement price. A drive priced in another currency than `storage_costs.currency` leaves the price of power and the share of the machine out of its column, so its month is unknown with its own price as "at least", and the column says so. See [storage costs](storage-costs.md#what-an-owned-drive-costs). 0.8.1 and older refuse the whole `drives` block, `replacement_price` included. `replacement_price` has the same name in the API. The purchase price is called `bought_for` in the API (`GET` and `PATCH /api/v1/settings/drives`), because the contract keeps fields named after a price to a short signed list and that one predates it. The `price` key is what you write in `config.yaml`, and `bought_for` is what the settings page and the API send and return.
- `read_every` is how often the health log is read (default 24h, at least 1h).

## Where smartctl comes from

`smartctl` is GPL software. retnd runs it as a separate program and does not ship it, and the container image (distroless) does not contain it. Two ways to give retnd readings:

1. A `smartctl` on the path (or at `smartctl:`, which can only be set in `config.yaml`: `PATCH /api/v1/settings/drives` refuses it). In a container that means a drive passed in with `devices:`, the `SYS_RAWIO` capability (`SYS_ADMIN` for NVMe) and a `smartctl` binary mounted in. When the device cannot be opened, the page says so and says how to allow it.
2. A report file the host writes. Run this from cron or a systemd timer on the host and point `report_file` at the result:

```sh
{ echo '['; smartctl --json --info --health --attributes --nocheck=standby /dev/nvme0; echo ','; smartctl --json --info --health --attributes --nocheck=standby -d sat+megaraid,0 /dev/sda; echo ']'; } > /var/lib/retnd/smart.json
```

The file can be a JSON array of smartctl documents, an object with a `devices` array, or one document. A document matches a configured device by its `device.name` and, for a RAID controller, its type. The file's own modification time is the time of the reading.

`read_at` is when retnd last tried to read the drives, whether or not it worked. Each drive carries `last_good_read_at`, the time of the reading it shows. When the last try failed, the drive says so under `missing`, and its health reads `unknown` once that reading is older than two `read_every`.

## A NAS where retnd runs in a container

This is the whole setup, with nothing to add. The container never touches a drive: a job on the host reads the drives and writes one file, and the container reads that file.

On the host, a script that writes the report (adjust the drive list; a disk behind a RAID controller gets `-d`):

```sh
#!/bin/sh
set -eu
out=/srv/retnd/smart/smart.json
mkdir -p "$(dirname "$out")"
tmp="$out.tmp"
{
  echo '['
  smartctl --json --info --health --attributes --nocheck=standby /dev/nvme0
  echo ','
  smartctl --json --info --health --attributes --nocheck=standby /dev/sda
  echo ','
  smartctl --json --info --health --attributes --nocheck=standby -d sat+megaraid,0 /dev/sdb
  echo ']'
} > "$tmp" || true
mv "$tmp" "$out"
```

`smartctl` exits non-zero for a drive with a past error or a failing health check even though it printed a full answer, which is why the script does not stop on its exit status. Run it daily from the host's scheduler, for example `/etc/cron.d/retnd-smart`:

```
17 3 * * * root /srv/retnd/smart-report.sh
```

In the compose file, mount the folder read-only and nothing else:

```yaml
services:
  retnd:
    volumes:
      - /srv/retnd/smart:/var/lib/retnd/smart:ro
```

In `config.yaml`:

```yaml
drives:
  report_file: /var/lib/retnd/smart/smart.json
  devices:
    - path: /dev/nvme0
      rated_tbw: 600
    - path: /dev/sda
    - path: /dev/sdb
      type: sat+megaraid,0
```

The `path` of each device is the one the script passed to `smartctl`, and `type` is the same `-d` value. retnd reads the kernel's `/proc/diskstats` and `/sys` for the rest, which every container can see, so no device, capability or `privileged` is needed on this route. The page shows the report's own modification time as the time of the reading, so a script that stops running shows up as an old reading rather than a fresh-looking one.

## How much of a drive's use is retnd's own

Every file retnd reads (a scrub, a recovery test, a validator, a transfer) and every backup it copies in is counted against the drive that holds the backup set's folder, by retnd itself. The counters start when retnd starts, or when drives are switched on if that is later, and are not kept across a restart: the page says since when (`retnd_counted_since`), and the rates (`retnd_read_bps`, `retnd_write_bps`) come from the last few minutes of the same counters. Reads that a person makes outside retnd are not retnd's, and show up only in the kernel's total.

A figure is not shown, and the drive says so (`retnd_share` under `missing`), where the folder cannot be mapped to exactly one drive: a network share, a virtual disk, or a volume spread over several drives.

## How the years are worked out

- The rating comes from `rated_tbw`, then from the table built into retnd (`core/internal/drives/ratings.json`, with the maker's source link and the day it was collected; an entry is used only when its capacity is within 5% of the drive's, otherwise the drive has no table rating), then, once the drive reports more than 5% of its life used, from what it has written so far divided by that fraction.
- With four full weeks of readings, the years left are the remaining rated writes divided by the mean weekly writes, and the standard deviation follows from the spread of the weekly totals. With less, retnd uses the lifetime average (bytes written over power-on time) and gives no deviation.
- A counter that goes backwards starts a new series, so a swapped drive does not inherit the old one's history.
- A drive past its rating shows 0 years and a warning.
- A hard disk never gets years. It gets a workload (terabytes read and written per year) against the maker's yearly rating when the table has one.
- Virtual disks and network shares have nothing to read and say so.

## Where it shows

`GET /api/v1/drives`, `retnd drives [--json]` and the `retnd_drive_*` metrics on the scrape endpoint. `retnd drives` asks the running engine (`RETND_API_URL` and its credentials), because a failed attempt is kept in the engine's memory and nowhere else. With no engine, or no route to it, it prints the last readings on record, says so on standard error, and leaves out `read_at` and the `retnd_*` counters. When the engine holds another configuration (`config.yaml` edited without a restart, for example) or can't answer `/drives`, it prints nothing and exits with an error. An engine that fails the version check (a wrong password, a timeout) counts as no route, so then you get the readings on record and exit 0. The metrics carry no series for what a drive did not report.

Rates come from `/proc/diskstats`, counting each physical drive once however many partitions, LVM, md or device-mapper layers sit above it.

## The ratings table

`scripts/drives/compact-ratings.py <collected-ratings.json> core/internal/drives/ratings.json` rebuilds the table from the collected ratings, keeping the model patterns, the rating, the source link and the confidence.
