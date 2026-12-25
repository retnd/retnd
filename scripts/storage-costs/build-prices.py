#!/usr/bin/env python3
import json
import re
import sys
from decimal import Decimal

PROVIDER_SLUGS = {
    "AWS": "aws",
    "Azure": "azure",
    "Google Cloud": "google",
    "Backblaze": "backblaze",
    "Cloudflare": "cloudflare",
    "Wasabi": "wasabi",
    "Hetzner": "hetzner",
    "OVHcloud": "ovhcloud",
    "DigitalOcean": "digitalocean",
    "iDrive": "idrive",
    "Storj": "storj",
    "Scaleway": "scaleway",
}

CLASS_SLUGS = {
    ("Backblaze", "B2 pay-as-you-go"): ("b2", "Backblaze B2"),
    ("Cloudflare", "Standard"): ("r2", "Cloudflare R2"),
    ("Cloudflare", "Standard (from 2027-01-01)"): ("r2", "Cloudflare R2"),
    ("Cloudflare", "Infrequent Access"): ("r2-ia", "Cloudflare R2 Infrequent Access"),
}

VALID_WINDOWS = {
    ("Cloudflare", "Standard"): {"valid_until": "2027-01-01"},
    ("Cloudflare", "Standard (from 2027-01-01)"): {"valid_from": "2027-01-01"},
}

MINIMUM_KINDS = {
    ("Wasabi", "Pay as You Go"): ("floor", "Minimum monthly charge is the price of 1 TB"),
    ("iDrive", "Pay-as-you-go"): ("floor", "Minimum storage fee $6"),
    ("Storj", "Standard"): ("floor", "$5 minimum monthly fee is a floor"),
    ("Storj", "Advanced"): ("floor", "$5 minimum monthly fee is a floor"),
    ("Hetzner", "Object Storage"): ("base", "Base price EUR 6.49 per month"),
    ("DigitalOcean", "Standard"): ("base", "Base subscription $5.00 per month includes"),
}

GOOGLE_ALWAYS_FREE = {
    "regions": ("us-west1", "us-central1", "us-east1"),
    "readme": (
        "Google's Always Free (5 GB-months, 5,000 Class A, 50,000 Class B, 100 GB egress) "
        "only applies in us-west1, us-central1 and us-east1"
    ),
    "free": {"free_storage_gb": 5, "free_put": 5000, "free_get": 50000, "free_egress_gb": 100},
}


def slug(text):
    return re.sub(r"[^a-z0-9]+", "-", text.lower()).strip("-")


def plain(value):
    if value is None:
        return None
    return format(value, "f")


def tiers(rows):
    if rows is None:
        return None
    return [{"up_to_gb": row["up_to_gb"], "price": plain(row["price"])} for row in rows]


def copies_of(entry):
    value = entry["redundancy"]["copies_or_scheme"]
    return value if isinstance(value, int) else None


def places_of(entry):
    value = entry["redundancy"]["places"]
    return value if isinstance(value, int) else None


def main(source_path, readme_path, output_path):
    with open(source_path, encoding="utf-8") as handle:
        source = json.load(handle, parse_float=Decimal)
    with open(readme_path, encoding="utf-8") as handle:
        readme = handle.read()
    if source["schema"] != 1:
        raise SystemExit("unknown schema " + str(source["schema"]))

    regions_per_class = {}
    for entry in source["entries"]:
        regions_per_class.setdefault((entry["provider"], entry["class"]), set()).add(entry["region"])

    entries = []
    seen = set()
    for entry in source["entries"]:
        key = (entry["provider"], entry["class"])
        note = entry["note"]
        if key in CLASS_SLUGS:
            class_slug, label = CLASS_SLUGS[key]
        else:
            class_slug = slug(entry["class"])
            label = entry["provider"] + " " + entry["class"]
        entry_id = PROVIDER_SLUGS[entry["provider"]] + "/" + class_slug
        if len(regions_per_class[key]) > 1:
            region = slug(entry["region"].split(" (")[0])
            entry_id += "/" + region
            label += ", " + entry["region"].split(" (")[0]
        compact = {
            "id": entry_id,
            "label": label,
            "provider": entry["provider"],
            "service": entry["service"],
            "class": "Standard" if key == ("Cloudflare", "Standard (from 2027-01-01)") else entry["class"],
            "region": entry["region"],
            "currency": entry["currency"],
        }
        compact.update(VALID_WINDOWS.get(key, {}))
        compact["storage_per_gb_month"] = tiers(entry["storage_per_gb_month"])
        compact["put_per_1000"] = plain(entry["put_per_1000"])
        compact["get_per_1000"] = plain(entry["get_per_1000"])
        compact["ingress_per_gb"] = plain(entry["ingress_per_gb"])
        compact["retrieval_per_gb"] = {name: plain(value) for name, value in entry["retrieval_per_gb"].items()}
        compact["egress_per_gb"] = tiers(entry["egress_per_gb"])

        google_free = (
            entry["provider"] == "Google Cloud"
            and entry["class"] == "Standard"
            and entry["region"] in GOOGLE_ALWAYS_FREE["regions"]
        )
        if google_free:
            if GOOGLE_ALWAYS_FREE["readme"] not in readme:
                raise SystemExit("the README no longer states the Google Always Free allowance")
            compact.update(GOOGLE_ALWAYS_FREE["free"])
        if entry["provider"] == "Cloudflare" and entry["class"].startswith("Standard"):
            if "1 million Class A and 10 million Class B" not in note:
                raise SystemExit("the Cloudflare note no longer states the free requests")
            compact.update({"free_put": 1000000, "free_get": 10000000})
        if entry["provider"] == "Backblaze":
            if "Free egress up to 3x" not in entry["free_egress_note"]:
                raise SystemExit("the Backblaze note no longer states free egress up to 3x")
            compact["free_egress_times_stored"] = 3

        compact["min_storage_days"] = entry["min_storage_days"]
        compact["min_object_kb"] = entry["min_object_kb"]
        compact["monthly_minimum"] = plain(entry["monthly_minimum"])
        if key in MINIMUM_KINDS:
            kind, phrase = MINIMUM_KINDS[key]
            if phrase not in note:
                raise SystemExit("the note of " + entry_id + " no longer says: " + phrase)
            compact["monthly_minimum_kind"] = kind
        elif entry["monthly_minimum"] is not None:
            raise SystemExit(entry_id + " has a monthly minimum and no kind")
        compact["gb_definition"] = entry["gb_definition"]
        compact["copies"] = copies_of(entry)
        compact["places"] = places_of(entry)
        compact["source_url"] = entry["source_url"]

        window = (entry_id, compact.get("valid_from", ""))
        if window in seen:
            raise SystemExit("two entries share " + entry_id)
        seen.add(window)
        entries.append(compact)

    document = {"schema": 1, "collected_on": source["collected_on"], "entries": entries}
    with open(output_path, "w", encoding="utf-8") as handle:
        json.dump(document, handle, indent=1, ensure_ascii=False)
        handle.write("\n")
    print(len(entries), "entries written")


if __name__ == "__main__":
    if len(sys.argv) != 4:
        raise SystemExit("usage: python3 -I build-prices.py object-storage.json README.md output.json")
    main(sys.argv[1], sys.argv[2], sys.argv[3])
