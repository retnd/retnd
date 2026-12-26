package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/retnd/retnd/core/cliecho"
	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/service"
)

// cmdArtifacts is `retnd artifacts`.
//
// With no operand it lists every journal record for every backup set
// --source/--backup-set select (both optional; omitting either widens the
// filter, see internal/app.ArtifactFilter's doc): the terse, one-line-per-
// artifact form an operator scans to see what state everything is in.
//
// --backup-set takes the "source/backup-set" id `sources`, `status` and
// `retention` name a backup set by, and a bare set name where exactly one
// source configures it (issue #569). Both spellings resolve in one place,
// in the app layer, so this command and the id it hands a running engine
// cannot end up disagreeing about which backup set was asked for.
//
// Not the id in this listing's own first column, which is a whole ARTIFACT
// id and one field longer. That is worth naming here rather than leaving
// implicit, because the note beside this flag used to point at exactly
// that column and it was the one string an operator must not paste in.
//
// With exactly one operand, <source/backup-set/name> (the same id form
// `validate` takes), it switches to a detail view of that one artifact:
// every field api/v1/openapi.json's Artifact schema exposes, printed the
// way the API names it, plus one the API does not have at all: the
// literal diagnostic sentence internal/lifecycle recorded on the
// transition that left a FAILED, QUARANTINED or QUARANTINED_LOST artifact
// where it is (issue #284). That sentence lives only in the journal's
// append-only transition log (state_transitions.detail); until this
// existed, reading it required opening the state database by hand with
// sqlite3.
func cmdArtifacts(args []string) int {
	fs, cfgPath := newFlagSet("artifacts")
	sourceFlag := fs.String("source", "", "only artifacts from this source")
	setFlag := fs.String("backup-set", "", "only artifacts from this backup set, named <source/backup-set> or by set name alone where that is unambiguous")
	stateFlag := fs.String("state", "", "only artifacts in this lifecycle state, e.g. COMMITTED or QUARANTINED_LOST (a list only)")
	asJSON := fs.Bool("json", false, "emit JSON, the same body the API serves (Artifact for one, ListArtifactsResponse for a list), instead of text")
	sinceFlag := fs.String("since", "", "only backups that arrived (discovered_at) on or after this date: YYYY-MM-DD (from the start of that day, UTC) or an RFC 3339 time (a list only)")
	untilFlag := fs.String("until", "", "only backups that arrived (discovered_at) on or before this date: YYYY-MM-DD (to the end of that day, UTC) or an RFC 3339 time (a list only)")
	assuranceFlag := fs.String("assurance", "", "only backups in this assurance bucket, due, overdue, degraded or untested (or a comma list), classified the way `assurance list --bucket` and the Backups page's filter classify them (a list only)")
	countFlag := fs.Bool("count", false, "print how many backups this deployment holds outside quarantine, the number the web console's Backups badge reads (the badge itself shows >100 past a hundred); with --state, how many are in that state; with --json, {\"count\": N} (a list only)")
	// Flags may come before or after the operand, exactly like validate's
	// own operand (see parseFlagsAroundOperands in setup.go for why).
	operands, err := parseFlagsAroundOperands(fs, args)
	if err != nil {
		return 2
	}
	if len(operands) > 1 {
		return usageError("artifacts takes at most one argument: <source/backup-set/name>")
	}
	wantState, ok := parseArtifactStateFlag(*stateFlag)
	if !ok {
		return usageError("artifacts: --state %q is not a lifecycle state (expected one of %s)", *stateFlag, lifecycleStateNames())
	}
	if wantState != "" && len(operands) == 1 {
		return usageError("artifacts: --state narrows a list and cannot be combined with an artifact argument")
	}
	if *countFlag && len(operands) == 1 {
		return usageError("artifacts: --count counts a list and cannot be combined with an artifact argument")
	}
	// #1251: the Backups page's received-date range, read by the parser
	// `recover --since` uses, so the two verbs agree about what a date means.
	rng, err := parseReceivedRange(*sinceFlag, *untilFlag)
	if err != nil {
		return usageError("artifacts: %v", err)
	}
	if rng.set() && len(operands) == 1 {
		return usageError("artifacts: --since/--until narrow a list and cannot be combined with an artifact argument")
	}
	// The review of #1256: the page's ?assurance= filter, so it has a
	// terminal line like every other filter on that page.
	buckets, err := parseAssuranceFlag(*assuranceFlag)
	if err != nil {
		return usageError("artifacts: %v", err)
	}
	if buckets != nil && len(operands) == 1 {
		return usageError("artifacts: --assurance narrows a list and cannot be combined with an artifact argument")
	}
	// Issue #569. --backup-set takes the whole "source/backup-set" id now,
	// so it can carry a source of its own. Two things about that pair are
	// settled here, on the command line alone and before anything is
	// opened, because both are wrong on every deployment rather than on
	// this one, and the usage block's table gives that a 2: a value with
	// a separator in it that is not an id at all, and a --source naming a
	// different source than the id does. What is NOT settled here is
	// whether either name exists, which is a question about this
	// deployment and belongs where the configuration is
	// (internal/app.ArtifactFilter.resolve), on the table's row 1.
	//
	// The shape check goes through splitBackupSetID, the same function
	// `retention`, `backup-set create/patch/remove/retention` and
	// `unconfigured clear` all read this operand's shape with, so every
	// place an operator can type a backup set id agrees about what one is
	// and refuses the same things the same way. It used to reach
	// internal/app and come back through fail() as a 1 carrying "app:
	// backup set ...", which is a sentence about this deployment printed
	// after its journal was opened, for a command line no deployment
	// would have accepted.
	if named, _, ok := splitBackupSetID(*setFlag); ok {
		if *sourceFlag != "" && *sourceFlag != named {
			return usageError("artifacts: --backup-set %s names source %s, which --source %s contradicts", *setFlag, named, *sourceFlag)
		}
	} else if strings.Contains(*setFlag, "/") {
		return usageError("artifacts: --backup-set %q is not a backup set id; a backup set id is exactly source/name, and an artifact id pasted whole has the file name on the end of it", *setFlag)
	}

	ctx := context.Background()
	if *asJSON && !*countFlag {
		return artifactsJSON(ctx, *cfgPath, operands, *sourceFlag, *setFlag, wantState, rng, buckets)
	}
	svc, cfg, cleanup, err := openService(ctx, *cfgPath, false)
	if err != nil {
		return fail(err)
	}
	defer cleanup()

	// Issue #544. Every row below is a journal row, and the journal is
	// read live by both processes, so the rows themselves cannot diverge.
	// What can is which backup sets are configured, which is what decides
	// whether a row is marked as belonging to one whose configuration was
	// removed, and that marker is the difference between "kept under
	// this deployment's retention chain" and "kept because nothing is
	// looking any more".
	mode, err := enterReadMode(ctx, *cfgPath, cfg, os.Stderr)
	if err != nil {
		return fail(err)
	}

	if len(operands) == 1 {
		if *sourceFlag != "" || *setFlag != "" {
			return usageError("artifacts: --source/--backup-set cannot be combined with an artifact argument")
		}
		id, err := app.ParseArtifactID(operands[0])
		if err != nil {
			return fail(err)
		}
		detail, err := svc.GetArtifactDetail(ctx, id)
		if err != nil {
			return fail(err)
		}
		if err := mode.agreeOnArtifact(ctx, id, detail.Artifact.String()+" "+detail.State); err != nil {
			return fail(err)
		}
		printArtifactDetail(detail)
		return 0
	}

	// The unfiltered list is the terminal's Backups page, and it carries
	// the artifacts of sets whose configuration has since been removed
	// (issue #391), which is what `backup-set remove` tells the operator
	// this command will still list. The app layer honours the flag only
	// for a filter naming nothing.
	filter := app.ArtifactFilter{Source: *sourceFlag, Set: *setFlag, IncludeUnconfigured: true}
	records, err := svc.ListArtifacts(ctx, filter)
	if err != nil {
		return fail(err)
	}

	// The engine is asked about exactly the rows this listing is about
	// when the filter names one backup set the contract can express, and
	// about the whole journal otherwise. GET /backups filters on a
	// "source/set" id and on nothing else, so `--source` alone has no wire
	// equivalent; comparing the unfiltered listings in that case is a
	// wider question than the command asked, which is the safe direction
	// to be wrong in.
	filterID := filter.ResolvedSetID(cfg.Sources)
	compare := records
	if filterID == "" && (*sourceFlag != "" || *setFlag != "") {
		compare, err = svc.ListArtifacts(ctx, app.ArtifactFilter{IncludeUnconfigured: true})
		if err != nil {
			return fail(err)
		}
	}
	var mine []string
	for _, r := range compare {
		mine = append(mine, r.Artifact.String()+" "+r.State)
	}
	if err := mode.agreeOnArtifacts(ctx, filterID, mine); err != nil {
		return fail(err)
	}

	// Issue #418. Showing a removed set's backups here without saying so
	// is what this list has been doing since #391 widened it: they read
	// as ordinary rows of an ordinary backup set, and an operator cannot
	// tell "kept under the deployment's retention chain" from "kept
	// because nothing is looking any more". The marker is per row rather
	// than a footnote alone, because a footnote on a four-hundred-row
	// list does not tell anyone WHICH rows it is about.
	//
	// The marker only ever appears on those rows, so a deployment that
	// has never removed a backup set prints exactly what it printed
	// before. That keeps this command's pinned cases in
	// retnd/retnd-tests (suites/cli/) unchanged.
	ungoverned, err := unconfiguredSetIDs(ctx, svc)
	if err != nil {
		return fail(err)
	}

	if wantState != "" {
		records = withState(records, wantState)
	}
	if rng.set() {
		records = receivedIn(records, rng)
	}
	if buckets != nil {
		inBucket, err := bucketIDsFor(ctx, *cfgPath, filterID, buckets)
		if err != nil {
			return fail(err)
		}
		kept := records[:0:0]
		for _, r := range records {
			if inBucket[r.Artifact.String()] {
				kept = append(kept, r)
			}
		}
		records = kept
	}

	// #1186: the number the web console's Backups badge reads, from the rows
	// just listed and checked against a serving engine, so it says the mode
	// like the list does. Without --state it is every backup outside
	// quarantine, by the one rule GET /system/health's retained_count uses
	// (health.CountRetained), so a quarantined backup is never in both
	// badges. With --state it is how many are in that state. --since and
	// --until narrow it the same way they narrow the list (#1251). Always the
	// exact number: the sidebar's ">100" is a width decision of the sidebar.
	if *countFlag {
		n := len(records)
		if wantState == "" {
			n = health.CountRetained(records)
		}
		if *asJSON {
			return printWorkflowJSON(struct {
				Count int `json:"count"`
			}{n})
		}
		fmt.Println(n)
		return 0
	}

	for _, r := range records {
		marker := ""
		if ungoverned[r.Artifact.Set.String()] {
			marker = "  [configuration removed: no retention policy]"
		}
		fmt.Printf("%-60s %-22s remote=%-40s local=%s%s\n", r.Artifact, r.State, r.RemotePath, r.LocalPath, marker)
	}
	fmt.Printf("%d artifact(s)\n", len(records))
	if len(ungoverned) > 0 && listedAny(records, ungoverned) {
		fmt.Println("marked rows belong to backup sets whose configuration was removed: nothing retains, reconciles or")
		fmt.Println("advances them. `" + cliecho.Binary + " unconfigured` says what they hold and what can be done about it.")
	}
	return 0
}

// unconfiguredSetIDs is the set of backup set ids the journal remembers
// and the configuration does not, as a lookup for the listing above.
func unconfiguredSetIDs(ctx context.Context, svc *app.Service) (map[string]bool, error) {
	sets, err := svc.UnconfiguredSets(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(sets))
	for _, u := range sets {
		out[u.Set.String()] = true
	}
	return out, nil
}

// listedAny reports whether any row actually printed carries the marker,
// so the explanation below the list is not offered for rows a --source or
// --backup-set filter left out.
func listedAny(records []state.Record, ungoverned map[string]bool) bool {
	for _, r := range records {
		if ungoverned[r.Artifact.Set.String()] {
			return true
		}
	}
	return false
}

// printArtifactDetail renders d field by field against
// api/v1/openapi.json's Artifact schema (issue #284's acceptance
// criterion: the CLI's per-artifact output and the API schema compared
// field by field, with any gap either closed or written down as
// deliberate).
//
// Every field that schema marks required is printed unconditionally, in
// its own order; every field it marks `x-go-omitempty` is printed only
// when non-empty/non-zero, exactly matching when the API itself would
// omit it, with one deliberate exception: `quarantine_reason`, the
// schema's own LastError-falling-back-to-ValidationDetail guess, is never
// printed here at all. It reimplements exactly what issue #308 already
// flags as unreliable in core/service.toServiceArtifact -- often empty,
// and, worse, sometimes non-empty and wrong, since LastError only ever
// reflects a *previous* quarantine's release, not the one currently in
// effect -- and this command already prints something strictly better one
// field below: `reason`/`reason_at`, the literal sentence
// internal/lifecycle recorded on the transition that produced the
// artifact's *current* state, read from the journal directly rather than
// reconstructed. Printing both risked showing an operator two disagreeing
// explanations for the same quarantine with no way to tell which to
// trust; closing that gap on the API side too is issue #308, bigger than
// this command.
//
// `reason`/`reason_at` themselves are NOT in that schema at all: they are
// this command's whole reason for existing (issue #284).
//
// The second deliberate omission is `retention_policy` (issue #523),
// which says whether any retention chain still selects this artifact or
// whether its backup set's configuration was removed and nothing will
// ever delete it. It is absent here and it is NOT a gap in what a
// terminal can learn: the LIST form above marks exactly those rows and
// prints the same explanation under the list, `unconfigured` gives the
// whole picture per set, and `status` and `retention` both name it. What
// is missing is only this one per-artifact line, and it is missing for a
// reason worth stating rather than fixing quietly: this surface is
// compared line for line by core/tests/compat's `06-cli-surfaces` cell,
// whose own text is that FR-35 "allows this surface no additive column
// either". An extra line here is a re-capture of that corpus and a
// justification about upgrading operators, which is a decision of its
// own rather than a detail of issue #523, and #523's boundary was the
// HTTP API and the Web UI, neither of which had ANY way to tell the two
// kinds of backup apart.
func printArtifactDetail(d app.ArtifactDetail) {
	rec := d.Record
	const layout = time.RFC3339

	fmt.Printf("id:                  %s\n", rec.Artifact)
	fmt.Printf("backup_set_id:       %s\n", rec.Artifact.Set)
	fmt.Printf("source_name:         %s\n", rec.Artifact.Set.Source)
	fmt.Printf("set_name:            %s\n", rec.Artifact.Set.Set)
	fmt.Printf("name:                %s\n", rec.Artifact.Name)
	fmt.Printf("state:               %s\n", rec.State)
	fmt.Printf("remote_path:         %s\n", rec.RemotePath)
	fmt.Printf("local_path:          %s\n", rec.LocalPath)
	fmt.Printf("discovered_at:       %s\n", rec.DiscoveredAt.Format(layout))
	fmt.Printf("updated_at:          %s\n", rec.UpdatedAt.Format(layout))

	var sizeBytes int64
	if rec.Remote.Size != nil {
		sizeBytes = *rec.Remote.Size
	}
	fmt.Printf("size_bytes:          %d\n", sizeBytes)

	if rec.LocalHash != "" {
		fmt.Printf("checksum:            %s\n", rec.LocalHash)
		fmt.Printf("checksum_algorithm:  %s\n", rec.LocalHashAlg)
	}

	fmt.Printf("validation:          %s\n", validationString(rec.ValidationPassed))
	if rec.ValidationDetail != "" {
		fmt.Printf("validation_detail:   %s\n", rec.ValidationDetail)
	}

	if rec.RemoteDeletedAt != nil {
		fmt.Printf("remote_source_removed_at: %s\n", rec.RemoteDeletedAt.Format(layout))
	}

	quarantined, irrecoverable := quarantineFlags(lifecycle.State(rec.State))
	fmt.Printf("quarantined:         %v\n", quarantined)
	fmt.Printf("quarantine_irrecoverable: %v\n", irrecoverable)
	if rec.DeletedByRetention {
		fmt.Printf("deleted_by_retention: true (%s)\n", service.DeletedByRetentionSentence)
	}

	if rec.RetentionTier != "" {
		fmt.Printf("retention_tier:      %s\n", rec.RetentionTier)
	}

	if d.FailureReason != "" {
		fmt.Printf("reason:              %s\n", d.FailureReason)
		fmt.Printf("reason_at:           %s\n", d.FailureReasonAt.Format(layout))
	}

	printArtifactCopies(d.Copies, layout)

	for _, r := range d.OffsiteRefusals {
		fmt.Printf("offsite_copy:        REFUSED on %s since %s\n", r.Medium, r.Since.Format(layout))
		fmt.Printf("  reason:            %s\n", r.Reason)
		fmt.Printf("  next_step:         %s\n", r.NextStep)
	}
}

// printArtifactCopies prints one block per durable copy, with the access
// state FR-34 defines.
//
// # Why a terminal operator gets this at all
//
// FR-34 says the CLI mirrors the same vocabulary as the UI, so that a
// person on a terminal and a person in a browser read the same truth about
// the same artifact. The truth that matters here is the one an archive
// class introduces: a copy can be durable, intact, and completely out of
// reach for the next several hours, and an operator who learns that during
// a restore rather than before one has learned it too late.
//
// It prints nothing at all when the artifact has one ordinary local copy
// and nothing else, which is every artifact in every deployment that has
// not configured a storage medium. That is FR-35's compatibility promise
// kept literally: an additive column that renders only when there is
// something additive to say.
func printArtifactCopies(copies []app.ArtifactCopy, layout string) {
	if !worthPrinting(copies) {
		return
	}
	for _, c := range copies {
		fmt.Printf("copy:                %s\n", c.Medium)
		fmt.Printf("  location:          %s\n", c.Location)
		fmt.Printf("  status:            %s\n", c.Status)
		fmt.Printf("  access:            %s\n", c.Access)
		if c.StorageClass != "" {
			fmt.Printf("  storage_class:     %s\n", c.StorageClass)
		}
		if c.VerificationClass != "" {
			fmt.Printf("  verified_as:       %s\n", c.VerificationClass)
		} else {
			fmt.Printf("  verified_as:       nothing has verified this copy\n")
		}
		if c.VerifiedAt != nil {
			fmt.Printf("  verified_at:       %s\n", c.VerifiedAt.Format(layout))
		}
		if c.CheckableAs != "" {
			fmt.Printf("  checkable_as:      %s\n", c.CheckableAs)
		} else {
			fmt.Printf("  checkable_as:      nothing, while this copy's medium is not answering\n")
		}
		if c.RetrievalBilled {
			fmt.Printf("  retrieval:         the provider bills to read this copy back; this product does not know your rates and will not guess an amount\n")
		}
		if c.Detail != "" {
			fmt.Printf("  note:              %s\n", c.Detail)
		}
		printCopyAssurance(c, layout)
	}
}

// printCopyAssurance prints what the copy's own scrub and recovery test
// recorded (#1147), under the names the API gives each field. A field with
// nothing recorded prints no line at all: the unknown state is an absence,
// so a copy nobody has checked reads exactly as it did before.
func printCopyAssurance(c app.ArtifactCopy, layout string) {
	// Padded past the longest label (recovery_failure_reason:), so a value
	// never runs into its name.
	line := func(label, value string) {
		if value == "" {
			return
		}
		fmt.Printf("  %-25s%s\n", label+":", value)
	}
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Format(layout)
	}
	line("assurance_state", c.AssuranceState)
	line("last_checked_at", at(c.LastCheckedAt))
	line("last_failure_at", at(c.LastFailureAt))
	line("last_failure_reason", c.LastFailureReason)
	if c.ConsecutiveFailures != 0 {
		line("consecutive_failures", fmt.Sprintf("%d", c.ConsecutiveFailures))
	}
	line("recovery_state", c.RecoveryState)
	line("recovery_tested_at", at(c.RecoveryTestedAt))
	line("recovery_failure_reason", c.RecoveryFailureReason)
	line("recovery_check", c.RecoveryCheck)
}

// worthPrinting reports whether these copies say anything the lines above
// have not already said.
//
// One ACTIVE local copy is what local_path already printed, so repeating
// it as a block would be noise on every artifact of every deployment that
// never configured a medium. Anything else is worth a block: a copy
// somewhere other than local disk, a local copy that is no longer ACTIVE,
// or more than one copy at once, which is what an artifact mid-move looks
// like.
func worthPrinting(copies []app.ArtifactCopy) bool {
	if len(copies) == 0 {
		return false
	}
	if len(copies) > 1 {
		return true
	}
	only := copies[0]
	// A scrub or a recovery test has said something about it (#1147): the
	// one thing an ordinary local copy can have to add.
	if only.HasAssuranceRecord() {
		return true
	}
	return only.Medium != state.MediumLocal || only.Status != state.PlacementActive
}

// validationString renders state.Record.ValidationPassed as the same
// "passed"/"failed"/"pending" tri-state core/service.Artifact.Validation
// uses, so the two read surfaces agree on vocabulary as well as on which
// states exist.
func validationString(passed *bool) string {
	switch {
	case passed == nil:
		return "pending"
	case *passed:
		return "passed"
	default:
		return "failed"
	}
}

// quarantineFlags mirrors core/service's toServiceArtifact: quarantined is
// true for either quarantine state, and irrecoverable narrows that to
// QUARANTINED_LOST, the one with no remote source left to re-ingest from.
func quarantineFlags(st lifecycle.State) (quarantined, irrecoverable bool) {
	switch st {
	case lifecycle.Quarantined:
		return true, false
	case lifecycle.QuarantinedLost:
		return true, true
	default:
		return false, false
	}
}
