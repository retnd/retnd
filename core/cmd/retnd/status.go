package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/cliecho"
	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/service"
)

// cmdStatus is `retnd status`: FR-24's health surface, rendered
// for a terminal (and, per container/Dockerfile's TODO(#26), for a
// container healthcheck: see this exit-code convention's own doc below).
//
// # Exit code
//
// status exits 0 only when every configured backup set reports HEALTHY
// (health.State.OK()); any DEGRADED, STALE or FAILING set, or an error
// computing the report at all, exits 1. This is deliberate, not
// incidental: it is exactly the signal container/Dockerfile's HEALTHCHECK
// needs once it stops running `version` (which only proves the binary can
// start) and starts running `status` instead (which proves backups are
// actually healthy, the distinction failure-safety invariant 14 insists
// on). See this PR's description for the precise HEALTHCHECK/CMD change
// this enables in container/Dockerfile and docs/deployment.md, both out
// of this PR's file scope.
func cmdStatus(args []string) int {
	fs, cfgPath := newFlagSet("status")
	asJSON := fs.Bool("json", false, "print the health report as JSON: the API's GET /system/health object, plus `process`, instead of as text")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	// openService refuses a deployment still mounted at its pre-0.5.0 path
	// before it opens anything (#1558, #1609), so that is never reported as
	// the fresh install below.
	ctx := context.Background()
	svc, cfg, cleanup, err := openService(ctx, *cfgPath, false)
	if err != nil {
		// A deployment nobody has configured yet has no backup set to be
		// unhealthy, so this is a first-run notice and not a failure
		// (retnd#1049).
		if errors.Is(err, service.ErrConfigAbsent) {
			return printFirstRunNotice(os.Stdout, *cfgPath, "status")
		}
		return fail(err)
	}
	defer cleanup()

	// Issue #544. A health report is per CONFIGURED backup set, so which
	// configuration is in force decides which sets appear at all; the
	// counts underneath come from the journal both processes share and
	// cannot diverge. So this is the one thing worth checking, and it is
	// checked before a line is printed, because `status` is the command an
	// operator runs to decide whether anything is wrong and a green report
	// about a configuration nobody is serving is worse than no report.
	mode, err := enterReadMode(ctx, *cfgPath, cfg, os.Stderr)
	if err != nil {
		return fail(err)
	}

	info := app.BuildVersionInfo(version, commit)
	report, err := svc.BuildHealthReport(ctx, info)
	if err != nil {
		return fail(err)
	}

	var mine []string
	for _, bs := range report.BackupSets {
		mine = append(mine, bs.Set.String()+" "+string(bs.State))
	}
	engine, err := mode.agreeOnHealth(ctx, mine)
	if err != nil {
		return fail(err)
	}
	adoptEnginePendingUnreadable(&report, engine)

	copyPath, copyProblem := engine.PreMigrationCopyPath, engine.PreMigrationCopyProblem

	if *asJSON {
		return printStatusJSON(report, copyPath, copyProblem)
	}

	fmt.Printf("process: "+cliecho.Binary+" %s (commit %s), go %s, rclone %s\n",
		report.Process.BinaryVersion, commit, info.GoVersion, report.Process.RcloneVersion)
	for _, line := range preMigrationCopyLines(copyPath, copyProblem) {
		fmt.Println(line)
	}

	healthy := true
	// A configuration with no backup set is the fresh install the engine
	// wrote its own default for (retnd#1049) only while the journal agrees.
	// With backups in the journal it is one of two other things. If the file
	// still names a source, the last set was removed through the product,
	// which is a state and not a failure (issue #418, pinned by
	// TestRun_Status_ReportsWhatIsRetainedOutsideEveryConfiguredSet). If it
	// names no source at all, it is the shape a botched edit or the wrong
	// file leaves, which Validate refused before #1049: that is unhealthy.
	lostEverySet := false
	if len(report.BackupSets) == 0 {
		unconf, uerr := svc.UnconfiguredSets(ctx)
		if uerr != nil {
			fmt.Fprintf(os.Stderr, "could not tell whether the journal holds backups for a configuration with no backup sets: %v\n", uerr)
		}
		switch populated := uerr != nil || len(unconf) > 0; {
		case populated && len(cfg.Sources) == 0:
			lostEverySet = true
		case populated:
			fmt.Println("\n" + cliecho.Binary + " has no backup set configured. Nothing new is being backed up.")
		default:
			fmt.Println("\n" + cliecho.Binary + " has no backup set configured yet (first run). Nothing is being backed up.")
			fmt.Println("Next step: add the first backup set in the web interface, or with `" + cliecho.Binary + " backup-set create ...`.")
			printEngineFirstRunSteps(os.Stdout)
		}
	}
	for _, bs := range report.BackupSets {
		if !bs.State.OK() {
			healthy = false
		}
		fmt.Printf("\n%s: %s\n  %s\n", bs.Set, bs.State, bs.Reason)
		printHalted(bs)
		fmt.Printf("  newest known-good backup: %s\n", ageOrNever(bs.NewestGoodBackupAge))
		fmt.Printf("  stale threshold: %s\n", bs.StaleThreshold)
		fmt.Printf("  current transfers: %d, pending deletes: %d, failures: %d\n", len(bs.CurrentTransfers), bs.PendingDeletes, bs.Failures)
		// Issue #662. "a FAILED artifact has no retry scheduled and needs
		// intervention" was the whole of what an operator got, above a
		// count of three, and it left them two questions to answer
		// elsewhere before they could type anything: which artifacts, and
		// with what. Both are known here.
		//
		// The verbs live in this file rather than in the health reason
		// because `retnd` command names are this binary's vocabulary and
		// not FR-24's. Which artifacts travels on the report instead
		// (health.BackupSetHealth.StuckFailures) rather than being
		// recomputed here, but that is CLI-only today: core/service's
		// toServiceBackupSetHealth does not copy the field into the API's
		// BackupSetHealth, so it never reaches the contract, and a Web UI
		// asking the same question has no field to read it from (issue
		// #663 review finding E).
		if len(bs.StuckFailures) > 0 {
			fmt.Printf("  needs intervention: %d artifact(s), no retry scheduled\n", len(bs.StuckFailures))
			for _, a := range bs.StuckFailures {
				fmt.Printf("    %s\n", a)
			}
			fmt.Println("    `" + cliecho.Binary + " retry <artifact-id>` re-attempts one. If its local copy is already good and a retry" +
				" keeps failing on a final-name collision, that retry verifies the copy against the remote and trusts it in place.")
			fmt.Println("    `" + cliecho.Binary + " quarantine reinstate <artifact-id>` is the same decision made by hand," +
				" and `" + cliecho.Binary + " artifacts <artifact-id>` shows what the last attempt refused.")
		}
		// FR-30's hold (issue #602), printed only when there is one, for
		// the same reason as the conditional lines below it. It comes
		// third from the top all the same, because unlike those it is not
		// a count to be aware of: retention for this set has stopped and
		// will not start again until somebody acts, and nothing else on
		// this screen would ever say so.
		if bs.RetentionHoldReason != "" {
			fmt.Printf("  retention held: %s\n", bs.RetentionHoldReason)
			fmt.Printf("    nothing in this set is being deleted, and nothing will be until a reconciliation settles what it holds.\n")
			fmt.Printf("    the backups themselves are fine; what is wrong is that this manager cannot confirm the newest one.\n")
		}
		// Issue #1541. Beside the retention hold for the same reason: it is
		// a condition next to the verdict that nothing else on this screen
		// would mention, and it never changes the exit code, because a
		// file waiting for its producer is not a failed backup.
		for _, line := range pendingUnreadableLines(bs) {
			fmt.Println(line)
		}
		fmt.Printf("  quarantined: %d (of which unrecoverable: %d)\n", bs.QuarantinedCount, bs.QuarantinedLostCount)
		// Issue #1528. Only when there are any, like the counts below: a
		// retired backup is a failure nobody needs to act on, and saying how
		// many there are is what keeps retiring one from hiding it.
		if bs.RetiredCount > 0 {
			fmt.Printf("  retired: %d (failed backups whose source is gone, kept on record; `%s artifacts --state RETIRED` lists them)\n",
				bs.RetiredCount, cliecho.Binary)
		}
		// Issue #227. Printed only when there are any, because for most
		// deployments this is permanently zero and a line that always
		// reads zero is a line an operator stops seeing. When it is not
		// zero it needs a sentence, not a number: the count means storage
		// is accumulating on a machine this manager does not measure, and
		// the reader has to be told both that this manager will never
		// reclaim it and that nobody here knows how much it is.
		if bs.ReinstatedRemoteRetainedCount > 0 {
			fmt.Printf("  reinstated, remote source kept: %d\n", bs.ReinstatedRemoteRetainedCount)
			fmt.Printf("    these were re-trusted after quarantine, so this manager will never delete their remote copies.\n")
			fmt.Printf("    how much they occupy on the source is not known here; releasing them is your decision, made there.\n")
		}
		// Issue #282. Printed only when there are any, for the same reason
		// as the reinstated line above: most deployments never set
		// read_only and this stays permanently zero. When it is not zero,
		// this manager is doing exactly what a read-only source was
		// declared for, and the line says so rather than looking like an
		// oddly-stalled pending-delete count.
		if bs.ReadOnlyRetainedCount > 0 {
			fmt.Printf("  remote retained, read-only source: %d\n", bs.ReadOnlyRetainedCount)
			fmt.Printf("    this backup set is declared read-only: this manager will never delete these remote copies.\n")
		}
		// Issue #444, FR-24's placement half. Printed only when there is
		// something to say, for the reason the two lines above are: most
		// deployments declare no storage medium at all and a line that
		// permanently reads zero is a line an operator stops seeing.
		//
		// When there IS something, the failing relocation comes first and
		// gets the age, because the count on its own is the half of the
		// sentence that was already visible for one pass in the cycle
		// report. How long it has been failing is the half that was not,
		// and it is what separates a transient upload error from a bucket
		// policy nobody has looked at since a Tuesday in July.
		if bs.Placement.FailedMoves > 0 {
			fmt.Printf("  relocations failing: %d, the oldest for %s\n",
				bs.Placement.FailedMoves, bs.Placement.OldestFailedMoveAge.Round(time.Minute))
			fmt.Printf("    %s\n", bs.Placement.FailedMoveReason)
			fmt.Printf("    the backups themselves are fine; they are not on the medium your retention chain asks for.\n")
		}
		if bs.Placement.RefusedCopies > 0 {
			fmt.Printf("  offsite copies refused: %d, the oldest for %s\n",
				bs.Placement.RefusedCopies, ageOrUnknown(bs.Placement.OldestRefusedAge))
			fmt.Printf("    %s\n", bs.Placement.RefusedReason)
			fmt.Printf("    the local copy is the only one of each. Run 'retnd artifacts <id>' on the artifact for the next step.\n")
		}
		if bs.Placement.AwayFromHome > 0 {
			fmt.Printf("  away from home: %d (oldest copy %s)\n",
				bs.Placement.AwayFromHome, ageOrUnknown(bs.Placement.OldestAwayFromHomeAge))
		}
		if bs.Placement.OpenMoves > 0 {
			fmt.Printf("  relocations open: %d, the oldest for %s\n",
				bs.Placement.OpenMoves, ageOrUnknown(bs.Placement.OldestOpenMoveAge))
		}
		if bs.Placement.UnconfirmedLocation > 0 {
			fmt.Printf("  location not confirmed: %d\n", bs.Placement.UnconfirmedLocation)
			fmt.Printf("    these are mid-move or have no durable copy recorded yet; neither is a claim that they are where they belong.\n")
		}
		if bs.FreeBytes != nil {
			fmt.Printf("  free space: %d bytes\n", *bs.FreeBytes)
		}
	}

	// Issue #418: the backup sets no configuration names, which FR-24's
	// report cannot carry because health is computed per configured set
	// and a removed set has no freshness to assess.
	//
	// It belongs on this screen anyway. `status` is where an operator
	// asks "is anything wrong here", and a category of backup that is
	// growing, ungoverned and invisible to every maintenance pass is the
	// kind of thing that answer should mention. It does NOT change the
	// exit code: nothing has failed, and a healthcheck that started
	// flapping because an operator removed a backup set would teach
	// people to ignore it. Same reasoning, and the same shape, as the
	// reinstated and read-only lines above.
	unconfigured, err := svc.UnconfiguredSets(ctx)
	if err != nil {
		// Said out loud rather than swallowed, and still not fatal. This
		// read is an addition to a report that has already been built
		// successfully, so failing the whole command over it would turn
		// a healthy deployment's healthcheck red for a question nobody
		// asked before this issue existed.
		fmt.Fprintf(os.Stderr, "could not check for backups outside every configured set: %v\n", err)
	}
	if len(unconfigured) > 0 {
		fmt.Printf("\nretained outside every backup set this configuration names: %d set(s)\n", len(unconfigured))
		for _, u := range unconfigured {
			fmt.Printf("  %s: %d artifact(s), %d byte(s), under no retention policy\n", u.Set, u.Artifacts, u.Bytes)
		}
		fmt.Println("  nothing collects, retains, reconciles or deletes these; `" + cliecho.Binary + " unconfigured` says what to do about it.")
	}

	if lostEverySet {
		fmt.Println("\n" + cliecho.Binary + ": this configuration names no backup set, but the journal holds backups. The configuration has lost its sources, or the wrong one is mounted.")
		healthy = false
	}

	if !healthy {
		return 1
	}
	return 0
}

func preMigrationCopyLines(path, problem string) []string {
	switch {
	case problem != "":
		return []string{"pre-migration copy of the journal: not kept, " + problem}
	case path != "":
		return []string{"pre-migration copy of the journal: kept at " + path}
	}
	return nil
}

// ageOrUnknown is ageOrNever's counterpart for an age that is missing
// because this pass could not read it, rather than because the thing it
// would measure has never happened. "never" and "unknown" are different
// claims and only one of them is available here (see
// health.PlacementHealth.OldestAwayFromHomeAge, which is nil in a race
// between two reads of a live database).
func ageOrUnknown(age *time.Duration) string {
	if age == nil {
		return "age unknown"
	}
	return age.Round(time.Minute).String()
}

// ageOrNever renders an age whose absence means the thing never happened,
// which is a different absence from ageOrUnknown's above.
//
// Nil here is a fact about the deployment and not about the read: nothing has
// ever been verified, or nothing has ever been backed up. Rendering it as
// "age unknown" would tell an operator the number could not be obtained when
// what is true is that there is no number to obtain.
func ageOrNever(age *time.Duration) string {
	if age == nil {
		return "never"
	}
	return age.String()
}

// pendingUnreadableLines is what `status` prints under a set about source
// files that are complete and not readable yet (issue #1541): nothing when
// there are none, a quiet count while the oldest is inside stale_after, and
// health's warning once it is not.
func pendingUnreadableLines(bs health.BackupSetHealth) []string {
	switch {
	case bs.PendingUnreadableCount == 0:
		return nil
	case bs.PendingUnreadableWarning != "":
		return []string{
			"  warning: " + bs.PendingUnreadableWarning,
			"    they wait and are checked again every pass; none of them is a failed backup, and each is taken the first time it can be read.",
		}
	default:
		return []string{fmt.Sprintf("  waiting to be published: %d complete source file(s) not readable yet, the oldest %s for %s",
			bs.PendingUnreadableCount, bs.PendingUnreadableOldestPath, ageOrUnknown(bs.PendingUnreadableOldestAge))}
	}
}

// adoptEnginePendingUnreadable copies the running engine's count of
// complete but unreadable source files onto this process's report (issue
// #1541). The engine keeps it in memory from its own discovery passes, so
// a `status` that has not run discovery would otherwise always say none.
// Only those four fields are taken: every other figure this process read
// from the shared journal itself, and agreeOnHealth has already checked
// the two agree on every verdict.
func adoptEnginePendingUnreadable(report *health.Report, engine apicontract.HealthResponse) {
	byID := make(map[string]apicontract.BackupSetHealth, len(engine.BackupSets))
	for _, bs := range engine.BackupSets {
		byID[bs.BackupSetID] = bs
	}
	for i := range report.BackupSets {
		theirs, ok := byID[report.BackupSets[i].Set.String()]
		if !ok || theirs.PendingUnreadable == 0 {
			continue
		}
		age := time.Duration(theirs.PendingUnreadableOldestAgeSeconds) * time.Second
		report.BackupSets[i].PendingUnreadableCount = theirs.PendingUnreadable
		report.BackupSets[i].PendingUnreadableOldestAge = &age
		report.BackupSets[i].PendingUnreadableOldestPath = theirs.PendingUnreadableOldestPath
		report.BackupSets[i].PendingUnreadableWarning = theirs.PendingUnreadableWarning
	}
}
