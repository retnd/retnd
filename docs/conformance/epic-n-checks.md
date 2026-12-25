# EPIC N: the by-machine checks that sit behind two BY HAND rows

Rows N1.16 and N2.7 of [the matrix](epic-n-matrix.md) end in a signature that a person gives. This page is what the signature rests on, so that the rows can point at one place. It has two parts: the differences between what the terminal can do and what the screens draw (N1.16), and the record of how the fourteen documents of the N2.7 list were checked against the code, with the sentences that carry the promise. Written 2026-12-25 at the head of #1851; line numbers are the ones of that head and drift, so each sentence is also quoted by its opening words.

## N1.16: what the terminal can do and no screen draws

The flag level is held by `core/tests/encryptiongate:TestEveryEncryptionFlagHasAScreenControlOrSaysWhyNot_1559`. What it proves, and what it does not:

- It parses every non-test Go file of `core/cmd/retnd` with `go/ast`. It follows the `encryptionVerbs` table to each verb's function, reads every `fs.*` flag declaration in it (aliases of `fs`, constants as names, every `*Var` form, `TextVar`, `Func`), and follows helpers that take a `*flag.FlagSet` into other files. A declaration whose name it cannot read, or a flag in an `encryption*.go` function no verb reaches, fails the test.
- It strips comments from `encryptionCommands.ts` and reads which flags each command echoes, and strips comments from the `.tsx` screen sources outside `api/` and `test/`.
- For every flag of every verb: either the verb echoes it AND a screen has a call to the API function that sends it with the property that carries it (multi-line calls, shorthand properties and spread arguments are seen), or the flag is declared terminal-only with its reason below, and then the property must not appear in any screen file that calls the API function. A declaration the binary no longer backs, or a control entry for a flag that is gone, fails.
- It does not prove that a value reaches the call (a variable built elsewhere and passed as an argument is not followed), that the control is reachable on screen, or what a screen does with the answer. It is text and syntax, not data flow. A `//` inside JSX text after a colon is not treated as a comment start.
- Twenty-one controls in `scripts/bdtools/encryption/controls_n_docs.py` plant each way it should break (a new flag through `fs.Bool`, an alias, a helper in another file, `TextVar`, `DurationVar`, a name on the next line, a name from a constant, a new flag on `encrypt-existing` and on `decrypt`, the set card sending `managed` over several lines and through a variable, the probe doing the same, `deprecated` by shorthand, `keepPrevious` turned into a comment, and the older ones) and each went red and green again on 2026-12-25 (the run is in the matrix cell).

The differences, each against the code at the head of #1851 (the owner approves this list; the test keeps it from going stale):

| # | What the terminal can do | Where | Why no screen draws it |
|---|---|---|---|
| 1 | `encryption provider test --managed-key ID` | `core/cmd/retnd/encryption.go`, `cmdEncryptionProvider` | The Test reference button probes a declared external reference only (`ExternalReferenceFields.tsx`). |
| 2 | `encryption provider test --managed` | `declareEncryptionProviderFlags` | Accepted, then refused: it names no key to test. |
| 3 | `encryption backup-set <id> --managed` | `declareEncryptionProviderFlags`, used by `cmdEncryptionBackupSet` | The set card passes an external reference only (`SetEncryptionCard.tsx`). |
| 4 | `encryption reencrypt --deprecated` | `cmdEncryptionReencrypt` | The re-encrypt dialog selects by one suite or one key (`ReencryptDialog.tsx`). |
| 5 | `encryption reencrypt --from-local` | `cmdEncryptionReencrypt` | The API takes `from_local`; the dialog never sends it and `reencryptCommand` has no such flag. |
| 6 | `encryption key confirm <id> --digest D` | `cmdEncryptionKey` | The screens confirm the newest export and send no digest. |
| 7 | `encryption encrypt-existing` with `--to`, `--artifact`, `--dry-run` | `cmdEncryptionEncryptExisting` | API and CLI only (#1291); `encryptionCommands.test.ts` lists it as API_AND_CLI_ONLY. |
| 8 | `encryption decrypt` with `--bundle`, `--identity`, `--sidecar`, `--digest`, `--stored-digest`, `--out`, `--suite` | `encryptiondecrypt.go` | No API route on purpose: it takes key material and has to work with no deployment. |
| 9 | `encryption key import --bundle FILE` | `cmdEncryptionKey` | Same reason as 8. |
| 10 | What `catalog rebuild` says about encrypted copies (which key each copy needs, whether this deployment knows it) | `core/internal/app/catalog.go` | `CatalogRecoveryPage.tsx` says nothing about keys. This is not a flag, no test sees it, and it rests only on the reader. |
| 11 | `--json` on every verb except `decrypt`, which has none | each `cmdEncryption*` | Output format, not a capability. |

Not a difference: `key export --out FILE` and the browser's Export recovery bundle with Download bundle are the same operation.

## N2.7: the fourteen documents against the code

Two kinds of reading are separate here. The by-machine check below compared claim sentences with the code, sentence by sentence, for everything the document says about retained-copy encryption; it was done by reading and nothing was run, except the recovery steps, which were run on a real copy (MARS, 2026-12-25: `decrypt` with neither `--sidecar` nor `--digest` exited 2 and left no file; `age -d -i key.txt` opened the copy byte for byte; `decrypt --digest` opened it too). The signature of the row covers only the second kind, the promise sentences in the next section.

| Document | Checked | Found false, and fixed in #1851 |
|---|---|---|
| `docs/adr/0027-*.md` | Every decision, table and consequence against `core/go.mod`, `placement`, `keycustody`, `copycrypt`, the config and the migration | age v1.3.x where `go.mod` has v1.4.0; "cuts re-encryption of historical copies" (shipped later, dated correction); clean-machine recovery named only `age`; the config table lacked `suite` and `previous_external_keys` (dated note) |
| `docs/adr/0028-*.md` | Decisions 1 to 3 | `policy show` is not a verb; the refusal is `ErrClassRefused`; the size overhead is the age header and 16 bytes per 64 KiB |
| `CHANGELOG.md` 0.8.0 entry | The claims about the format, the one-way door and the refusals by older builds | none found; historical entries were not re-read beyond this one |
| `README.md` | The encryption paragraphs | `decrypt` opened a copy "from the bundle and the sidecar" with no mention of the digest route |
| `docs/site/index.html` (`#encrypted-copies`, `#honest`) | Both sections | recovery from a lost host with the bundle alone (it refuses without a sidecar or a digest) |
| `docs/site/web-ui.html` | Every control name and every claim of the encryption section against `ui/shared/src/encryption` | the card warning after an export, "Settings, Keys" and "Settings, Suite" (they sit inside the card once encryption is on), when Re-encrypt appears, what Verify recoverable compares, when the dashboard Re-encrypt button appears, plus the three button names found earlier |
| `docs/site/reference.html` | The encryption row against the verbs and their output | button names, `key export` prints a receipt, the `decrypt` stdout text. The `key supersede` escaping on the row belongs to the PR for #1517 and is left |
| `docs/encrypted-copies.md` | The whole page | the sidecar rows (no `.manifest/` object is written to a medium), `policy show`, a dangling "...", the fixed overhead, the `decrypt` suite sentence, the lost-host recovery. Lines 234, 247, 277, 387-388 and 444 were found false by a later read and are fixed in the PR for #1517, not here |
| `docs/storage-mediums.md` | The encryption parts | none found |
| `docs/recovery-without-a-terminal.md` | Section 6 | the bundle is exported after the key is created; `decrypt` takes the suite from the key; with a lost host there is no sidecar and `decrypt` refuses without a digest, so only the stock `age` route works |
| `docs/install.md` | The managed-key and archive paragraphs | none found |
| `docs/recovery.md` | The encryption part | a lost host is recovered with `decrypt` and a digest or a sidecar, or with `age` |
| `docs/runtime-contract.md` | The encryption parts (key directory, modes, `.moves` staging, resolvers) | none found |
| `docs/deployment.md` | The encryption parts and the alerting section | "exactly four conditions ... will not grow one" (there are more kinds, `ENCRYPTION_KEY_UNRESOLVABLE` among them) |

Not checked by machine, for any document: rendering, links beyond `TestEveryLinkInTheSiteAndTheDocsResolves`, the wording of historical CHANGELOG entries other than 0.8.0, and library facts about age, Tink and rclone crypt in ADR 0027's candidate tables.

Also found and fixed in #1851, outside the fourteen: the privacy disclosure and policy (sidecar said to be uploaded; "four classes" and "nothing else" left out five ways data leaves, and neither said that retnd deletes the source file after a verified backup in a set that is not `read_only`; see `docs/compliance/outbound-data.md`), `docs/compliance/recovery-egress.md` (three targets, there are four), `docs/submission/permission-rationale.md`, the bundle's own printed instructions, and the "I hold no price list" sentence on six screens (the build ships a price list for the storage cost comparison).

## N2.7: the promise sentences the signature covers

These carry the promise: contents are encrypted; names, sizes, timestamps and the sidecar are not. The signer reads these passages and decides each is true and plain.

- `docs/encrypted-copies.md` line 32: a copy on a medium is an age v1 file ("A retained copy on a storage medium ..."). Line 33: the local copy stays plaintext. Line 35: the object name is not encrypted. Line 36: the sidecar is not encrypted and stays with the local copy. Lines 59 to 65: what a bucket holder can read ("Whoever holds the bucket can list it ...") and cannot. Lines 67 to 69: the plaintext digest in the sidecar lets someone who has a candidate file check it.
- `docs/adr/0028-what-encrypted-copies-prove-and-what-they-leave-visible.md` lines 56 to 61 (Decision 2).
- `README.md` line 232 ("It hides contents, not names.") and line 237 (a config with `retained_copy_encryption:` needs 0.8.0 or newer).
- `docs/site/index.html` line 310 ("It hides what is inside an object, not what the object is called.") and line 312 (the one-way door).
- `docs/storage-mediums.md` lines 663 to 665 ("It protects content, not names.").
- `docs/install.md` lines 456 to 458 (the managed key protects against whoever owns the bucket, not the machine).
- `docs/recovery-without-a-terminal.md` line 422 ("An encrypted copy is an `age` v1 file and nothing else.").
- `CHANGELOG.md` lines 1001 to 1003 (the 0.8.0 entry) and 1025 to 1026 (the one-way door).
