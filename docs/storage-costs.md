# Comparing your own drives with object storage

`retnd storage-costs` (and `GET /api/v1/storage-costs`, and the Storage costs page) puts what a copy costs on your own drives next to what it would cost on the providers you pick, in the same units: per GB and month, per 1,000 writes and reads, per GB written, read back and sent out, per month for a backup set at the rate you actually use it, and for one full restore.

It's an estimate from list prices. Taxes, discounts, support plans and committed use are left out. And the two are not the same product: a provider keeps several copies in separate buildings, a drive at home is one copy in one place. Every column shows its copies and places next to the price, and says "not stated" when the source doesn't say.

## Turning it on

Nothing to write. With no `storage_costs` block the comparison uses the shipped price file and compares AWS S3 Standard (us-east-1), Backblaze B2 and Cloudflare R2. Whatever you set is the only thing written to your file:

```yaml
storage_costs:
  power_price_per_kwh: 0.15
  currency: USD
  host_share_per_month: 0
  compare: [aws/standard/us-east-1, backblaze/b2, cloudflare/r2]
  price_file: ""
```

A config with a `storage_costs` block is refused by 0.8.1 and older as an unknown key. Take the block out before you roll back; a config that doesn't have it is untouched.

`compare` lists ids from the price file. An id with no price in force on the day shows up as a column with the reason, so a typo is visible rather than silently missing. `price_file` replaces the shipped file; if it can't be read the shipped one answers and the response says why.

## Prices, dates and units

The shipped file is `core/internal/storagecost/prices.json`. It has the provider, region, class, storage tiers, request prices, retrieval, egress, minimum storage time, small object minimum, currency, the date the prices were read (`collected_on`) and where each one came from (`source_url`). Nothing is fetched from the internet on its own.

* **Bytes first.** AWS, Azure, Google, Wasabi, OVHcloud and DigitalOcean bill in GiB, Backblaze, Cloudflare, Hetzner, iDrive and Storj in decimal GB, and a GiB is about 7% more than a GB. Every provider is charged from bytes, converted with its own unit (`gb_definition`).
* **Tiers are cumulative.** `up_to_gb` is the upper bound of the tier in that month, in the provider's unit. A free first tier is a tier with price 0.
* **Free allowances** that aren't tiers (Google's Always Free, Cloudflare's free requests, Backblaze's free egress up to three times what is stored) are fields of their own. The build script only writes them when the sources it reads still say so.
* **Minimum monthly charge.** Wasabi, iDrive and Storj bill at least that much (a floor). Hetzner and DigitalOcean have a base price that includes the first tier, so it's added.
* **Valid from.** An entry can carry `valid_from` and `valid_until`, and the comparison uses the entry in force today. Cloudflare R2 goes from 0.015 to 0.0185 per GB and month on 2027-01-01 for new subscriptions (2027-03-15 for existing ones, which the file doesn't model: it follows the new-subscription date).
* **Currencies.** Hetzner, OVHcloud and Scaleway are in EUR, the rest in USD. A column keeps its own currency and nothing adds them up. A rate to convert isn't part of the configuration yet.
* **Unknown is null.** A price the provider doesn't publish is null with the reason, never 0. A total with a missing part is null, with what the known parts add up to as `at_least`. A few things only give a note and leave the total alone: no published price for data sent in, no published small object minimum, the price paid standing in for a replacement price.

Refreshing the file is `python3 -I scripts/storage-costs/build-prices.py object-storage.json README.md core/internal/storagecost/prices.json`, from the collected source files. The script refuses to run if a note it reads a rule from (a minimum charge, a free allowance) no longer says it.

## What an owned drive costs

It costs what it takes to replace it, spread over the life it has, plus the electricity it uses. You enter four things and the rest is known (capacity, redundancy, the rated endurance and the use measured by the drive readings):

```yaml
drives:
  devices:
    - path: /dev/nvme0
      price: 100
      replacement_price: 120
      currency: USD
      life_limit_months: 60
      watts: 5
storage_costs:
  power_price_per_kwh: 0.15
```

* **The price** is `replacement_price`, what a new drive like it costs today, in the drive's `currency`. It's the price in every figure of the column: per month, per GB stored, per GB written and read, and a full restore. When it isn't entered the price paid (`price`) is used and the column says so. With neither, the price is unknown. Nothing looks a drive price up on the internet, so it's as current as your last edit.
* **Power** is the watts times 730.5 hours times `power_price_per_kwh`. It's part of the figure: when the watts or the kWh price are missing, the monthly total and the price per GB and month are unknown, with what the known parts add up to as "at least". A 0 you enter yourself (solar, say) is a known price.
* **The share of the machine** (`host_share_per_month`) is optional, 0 unless you set it, and on its own line.
* **Per GB written** is the price divided by the rated endurance. A drive that costs 120 dollars to replace and is rated for 600 TB is 0.0002 dollars per GB, 0.02 cents.
* **Per GB and month** is (price / months of life + power + share of the machine) / usable GB, after the mirror. Months of life is the shorter of the estimate from the drive readings and the limit you set.
* **Wear is charged to writes or to storage, never to both.** If the rated endurance runs out before the age limit, the price is charged to what is written (and for a hard disk, read: its rating is a yearly workload that counts both) and the monthly figure keeps only power and the machine. Otherwise the price is spread over the months of life and writes cost nothing for wear. The column says which one limits the drive, and the lines under it are "Replacing the drive, spread over its life" (with "(charged to writes)" behind it when that's where it goes) and "Power", so you can add up the total by hand.
* **Reads** don't wear flash, so a flash drive's read price is 0 with that said, and its power sits in the monthly figure. A hard disk's reads count against the yearly workload.
* **Restore.** Flash costs nothing extra. A hard disk that is limited by its workload pays its share of the price for the bytes read.
* **Another currency.** The price of power is in `storage_costs.currency`. A drive priced in another one can't have it added, so its month is unknown with its own price as "at least". Enter the replacement price in the same currency to get the whole figure.

A config that has `price` and no `replacement_price` keeps working. 0.8.1 and older refuse `replacement_price` like the rest of the `drives` block, so take the block out before you roll back.

Not modelled: RAID with parity (a mirror is "copies"), the drive's own failure rate, and spares.

## Worked examples

For 1 TB (10^12 bytes) stored, 10,000 writes, 100,000 reads and 100 GB sent out, per month, with each provider's permanent free allowances:

| Provider | Per month |
|---|---|
| AWS S3 Standard, us-east-1 | 21.51 |
| Azure Hot LRS, eastus | 19.46 |
| Google Standard, us-central1 | 18.57 |
| Backblaze B2 | 6.88 |
| Cloudflare R2 Standard | 14.85 (18.32 from 2027-01-01) |
| Wasabi, North America | 7.99 (the minimum charge) |

AWS is 931.32 GiB x 0.023 = 21.42, plus 0.05 for the writes and 0.04 for the reads, and the first 100 GB out are free. Backblaze is (1,000 - 10) GB x 0.00695. The tests hold these to the cent, and the intermediate figures to a millionth, because everything is worked out in exact fractions.

Owned drives, same style (power 0.15 per kWh, a 60 month limit):

* **SSD**, 120 dollars to replace, rated 600 TB, 5 W, 500 GB of a 1 TB drive, 100 GB written a month: 1.27 a month, all of it charged to storage (1.000000 for replacing it, 0.273938 for power).
* The same SSD without a replacement price, 100 dollars paid: 1.11 a month (0.833333 and 0.273938), and the column says the price paid is used.
* The same SSD without the kWh price: unknown, at least 1.00 a month, and at least 0.002 per GB and month.
* The same SSD with 20 TB written a month: its rating runs out after 30 months, so the price is charged to writes: 4.00 for replacing it and 0.27 for power, 4.27 in all.
* **Hard disk mirror**, two 4 TB disks that cost 110 dollars each to replace, 6 W each, 3 a month for the machine, 2 TB stored: 3.99 a month (1.833333 for replacing them, 0.657450 for power, 1.500000 for the machine). With the 80 dollars each that were paid for them it was 3.49.

A page column is one drive, not a pool. A disk of that mirror on its own reads 2.75 a month (0.916667, 0.328725 and 1.500000), because the share of the machine is charged in full to every drive column.

## What isn't proven

The prices were read from the providers' own pages and price lists on 2026-12-24. I haven't compared any of it with a real invoice. No provider states a number of copies, so copies is "not stated by the provider" for all of them. The number of places is shown where the provider's documentation gives one (27 classes), with what a place is, and "at least 3 zones" stays "at least". The scheme in words, the durability the provider designs for and the page I read it on sit next to the price. A drive shows the drives that hold the set as its copies, and that is not a win over an empty cell: the provider's cell says "not stated", not zero. Archive classes (Glacier, Archive tiers) are in the file, but restore time and the rehydration step aren't part of the figure. The usage a set is priced at comes from the catalog (what is stored, what arrived in the last 30 days), and the read counters of the reads work feed in when they land.

## Settings over the API

`GET /settings/storage-costs` returns the block as the engine reads it (the power price and host share are null when you never entered them, the currency and the compared providers show their defaults) together with `available_providers`, every class in the price file in use. `PATCH /settings/storage-costs` takes any of `power_price_per_kwh`, `currency`, `host_share_per_month`, `compare` and `price_file`. Only the keys you name are written, a negative number, an empty text or an empty list puts a key back to its default, and a patch the validator refuses writes nothing.
