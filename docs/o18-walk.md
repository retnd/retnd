# Walking the observability settings in a browser (O-18)

This is the walk that matrix row O-18 and exit-gate line O1.14 wait on: every field of the `observability:` block, set from the Settings page in a browser. It takes about five minutes. Nothing here records that anyone did it. If you walk it, the row is yours to write (the text for it is at the bottom).

## Start and stop

```
bash scripts/observability/o18-walk.sh start
bash scripts/observability/o18-walk.sh stop
```

`start` serves the UI against its mock API from one container at http://127.0.0.1:8765/settings, and prints the commit it is serving. The first start installs the UI's packages and takes about a minute. There is no engine behind it, no deployment and no credential, so nothing you click can change anything real. A reload puts everything back to the defaults. `stop` removes the container and the package cache it used. `O18_WALK_PORT` picks another port.

## The walk

Open the address and scroll to the Observability card. For each row below, use the control, then look at the line under it that starts with "Equivalent command". It is the command a person would type for the same change, and it must match. Nothing should turn red or show an error banner.

| Field | Control on the page | Do this | You should see |
| --- | --- | --- | --- |
| `metrics.enabled` | checkbox "Serve the scrape endpoint" | tick it | it stays ticked, and the line becomes `retnd settings observability patch --metrics-enabled=false` (the command for the next click) |
| `metrics.min_rebuild_interval` | number field "Report cache (seconds)" and its Save button | type 30, then Save | before Save the line reads `retnd settings observability patch --metrics-min-rebuild-interval 30s`; after Save the button goes quiet and 30 stays |
| the scrape token (not a config field: the credential is a file) | button "Mint scrape token" | click it | a box "Your scrape token" with a value that starts `rsc_`, then "I have stored it" closes it and the card says a token was minted; the line reads `retnd settings observability rotate-scrape-token` |
| `logs.level` | select "Log level" | choose debug | the line reads `retnd settings observability patch --logs-level debug`, and the in-force line under the select follows |
| `alerts.delivery` | select "Alert delivery" | choose webhook | the line reads `retnd settings observability patch --alerts-delivery webhook`, and two more controls appear (the format and plain http) |
| `alerts.webhook.dialect` | select "Webhook format" | choose alertmanager | the line reads `retnd settings observability patch --webhook-dialect alertmanager`, and the two seconds fields appear |
| `alerts.webhook.allow_insecure_http` | select "Plain http" | choose "allowed (trusted private network)" | the line reads `retnd settings observability patch --webhook-allow-insecure-http=true` |
| `alerts.webhook.refresh_interval` | number field "Refresh every (seconds)" | type 120, then click elsewhere | the line reads `retnd settings observability patch --webhook-refresh-interval 2m` |
| `alerts.webhook.resolve_ttl` | number field "Expire after (seconds)" | type 900, then click elsewhere | the line reads `retnd settings observability patch --webhook-resolve-ttl 15m` |
| `alerts.webhook.url_ref` | none, on purpose (FR-103) | look at the webhook block | it says "No webhook URL is set. Name where it is kept (url_ref) in config.yaml, or no alert is delivered." and offers no field to type one into |
| `metrics.token` | none, on purpose | look at the scrape block | the only token control is the mint button above; there is no field to paste a token into |

`url_ref` names where a secret lives (a file, a variable or a command the engine would run), so a browser that could set it could make the engine run a command, and the card reports only that a URL is set. `metrics.token` is refused at load: the scrape credential is a file, never a config value.

That is every field of the block, and `o18-walk/drive.mjs` refuses to pass if `core/internal/config/observability.go` has a field this table does not name.

## Checking the pack itself

```
node scripts/observability/o18-walk/drive.mjs http://127.0.0.1:8765
```

With the walk up, this drives a browser through every row above and checks the line under each control. It proves the pack works, and that the table names every field. It does not stand in for you looking at the screen. On a Mac that shares a Playwright lock, run it through the lock.

## The text for the row, if you walked it

Fill in the three blanks yourself, or leave the row as it is.

> Walked by <name> on <date> against the mock API served from <sha> by `scripts/observability/o18-walk.sh`: every field of the block was set from the Settings page and the equivalent command under each control matched; `url_ref` and `metrics.token` have no control by decision (FR-103) and the card says so.

That goes in O-18's row of `docs/conformance/epic-o-matrix.md` (outcome `BY HAND (#1615)`, the way O-24's reads when it is signed), in O1.14's evidence cell with the status `PASS`, and the "Parity in both directions" box under "## Phase 1 exit gate" in `docs/EPIC-O-observability-integrations.md` gets ticked.
