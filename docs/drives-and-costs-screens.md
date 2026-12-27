# Drives and storage costs on screen

This page describes the screens from #1826 and #1827. The numbers behind them come from the engine, through `GET /drives` and `GET /storage-costs`, and the same calculation backs the CLI.

## The Drives card

It sits on the Dashboard under the assurance card, one block per drive:

- model, kind (NVMe, SSD, hard disk, virtual disk, network share), size and path, and the backup sets that live on it
- lifetime read and written in TB, and operations where the drive counts them
- the current rates, and how much of them is retnd's own
- wear in percent, days powered on, temperature and the drive's own health verdict
- for NVMe and SSD, the years left as an average and a spread, with a sentence on what it was worked out from: the weekly writes, the lifetime average (under four full weeks, so no spread), or the wear percentage when no rating is known
- for a hard disk, the yearly workload against the maker's rating, and no years, because nobody publishes a number that would support one

Flash wears from writes. Reads hardly count, and no text on these screens says otherwise. A hard disk's rating counts reads and writes together, so reading does use it up, and that is why its workload is shown.

A value that could not be read says "missing", with the reason and, where there is one, what to change (for example passing `--device /dev/nvme0` into the container and listing the device under `drives.devices`). A virtual disk or a network share says "not available". With no `drives` block the card says drives are not switched on and how to switch them on.

## The Storage costs page

`/storage-costs` has one table for everything and one for each backup set. A column for each owned drive and for each provider picked under `storage_costs.compare`, and rows for the price stored, 1,000 writes, 1,000 reads, per GB written, read back and sent out, the minimum storage time, what limits a drive's life, the monthly total at the rate retnd uses the set, and one full restore. The number of copies and places sits above the prices. The date of the price file is on the page, and nothing is fetched from the internet. An owned drive is priced at what replacing it costs, spread over its life, plus the electricity it uses, and "What is in it" under the monthly total lists both. Without a replacement price the price paid is used and the Notes row says so. Without the watts or the kWh price the monthly total and the price per GB and month read "at least" what the rest adds up to, with the reason. A price or rating that is not known shows as "missing" with its reason, never as zero.

The page says outright that a drive at home and object storage are not the same product, and that taxes and discounts are left out.

On a narrow screen the table scrolls inside its frame with the row names held in place, and the page itself does not scroll sideways.

## Settings

Two cards on the Settings page, after Assurance. **Drives** lists the devices (path, rated TBW, replacement price, price paid, currency, date bought, life limit in months, watts) and how often to read them. **Storage prices** takes the price of power, the currency, the host share per month, the providers to compare and an optional price file of your own. Save sends only what you changed, so nothing is written to `config.yaml` until you press it.
