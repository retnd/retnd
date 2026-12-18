package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/service"
)

// cmdBackupSetRetention is `retnd backup-set retention
// <source/backup-set> [flags]` (issue #333): read which retention policy
// one backup set is retained under, give that set a whole policy of its
// own, or take that policy back off so it inherits the deployment's
// again.
//
// # Three operations, one verb, and no fourth state
//
// With no policy flag at all this SHOWS: which policy is in force, where
// it came from, and, when the set overrides, the deployment's policy
// beside it so an operator can see what clearing would return them to.
//
// --inherit CLEARS. It is its own flag rather than "pass no chain",
// because passing no chain is the show case, and a surface where the
// operator expresses "remove this set's policy" by omitting something is
// the same confusion config.BackupSet.RetentionConfig's pointer exists to
// prevent, moved up to a command line.
//
// Anything else SETS, and what it sets is the WHOLE policy. There is no
// merge with what the set declared before and none with the deployment's
// chain, because merging two chains produces a policy nobody wrote and
// nobody can predict from reading either half.
//
// # What it refuses to guess
//
// Two spellings of a chain reach this command: the three scalars as
// flags, and --policy-file for a tiers chain, which is the only structured
// way to name one without inventing a second grammar for something this
// project already has exactly one grammar for. Passing both is a usage
// error rather than a precedence rule, on the same reasoning
// config.Validate already refuses a policy that writes both spellings at
// once: an operator who wrote both is asking two different questions, and
// picking one silently is how a retention policy ends up deleting on terms
// nobody wrote.
//
// Passing two of the three scalars is NOT refused here, and that is
// deliberate. It is refused by config.Validate, which names the ones that
// are missing, and that refusal is the same one a hand-edited config.yaml
// gets. A copy of the rule here would be a second rule that could
// disagree with the first, which is worse than no second rule.
func cmdBackupSetRetention(args []string) int {
	fs, cfgPath := newFlagSet("backup-set retention")
	asJSON := fs.Bool("json", false, "read only: print the API's BackupSetRetention object instead of text; a write prints text and refuses this flag")
	inherit := fs.Bool("inherit", false,
		"remove this backup set's own retention policy, so it is retained under the deployment's policy again")
	policyFile := fs.String("policy-file", "",
		`set this backup set's whole policy from a file holding the CONTENTS of a config.yaml "retention:" block (the key itself omitted); "-" reads standard input`)
	timezone := fs.String("timezone", "", "set: this policy's own IANA timezone; omitted inherits the deployment's")
	weekStartsOn := fs.String("week-starts-on", "", "set: this policy's own week start; omitted inherits the deployment's")
	dailyDays := fs.Int("daily-days", 0, "set: daily_days; all three of daily/weekly/monthly are needed to name a whole chain")
	weeklyMonths := fs.Int("weekly-months", 0, "set: weekly_months")
	monthlyMonths := fs.Int("monthly-months", 0, "set: monthly_months")
	protect := fs.Bool("protect-last-known-good", true,
		"set: this policy's own FR-19 protection; omitted inherits the deployment's, and an explicit =false is a materially more dangerous configuration")
	selection := fs.String("selection", "",
		"set: how this policy's chain is counted (#1699): overlapping, or additional, where each tier keeps its own backups. "+
			"additional needs a tiers chain, so it goes beside --policy-file (the one flag that may) and is refused beside "+
			"--daily-days, --weekly-months and --monthly-months, which are look-back windows rather than counts")
	acknowledge := fs.Bool("acknowledge-medium-disclosure", false,
		"set: acknowledge the storage-medium disclosure, which a policy needs the first time it sends one of this set's tiers to a non-local medium; without it that write is refused, and the refusal is the disclosure")

	operands, err := parseFlagsAroundOperands(fs, args)
	if err != nil {
		return 2
	}
	// The verb itself is operands[0], because cmdBackupSet hands every
	// handler the whole argument list: see backupSetVerbs' own doc for
	// why slicing it off would silently drop a flag written before it.
	if len(operands) != 2 || operands[0] != "retention" {
		return usageError(`backup-set retention: expected "retention <source/backup-set>" and exactly one backup set id`)
	}
	id := operands[1]
	if !isBackupSetID(id) {
		return usageError("backup-set retention: %q is not a backup set id; a backup set id is exactly source/name", id)
	}

	named := visitedRetentionPolicyFlags(fs)
	if *asJSON && (*inherit || len(named) > 0) {
		// A write logs its startup lines on stdout, so a document printed
		// after them would not be one document, and a flag accepted and then
		// ignored is the thing this binary refuses everywhere else.
		return usageError("backup-set retention: --json is the read's object (GET .../retention); a write answers in text, so run it again without --json, then read the result with --json")
	}
	if *inherit && len(named) > 0 {
		return usageError(
			"backup-set retention: --inherit removes this set's own policy and --%s writes one; pass one or the other",
			strings.Join(named, ", --"))
	}
	if contains(named, "policy-file") && *policyFile == "" {
		return usageError(`backup-set retention: --policy-file needs a path, or "-" to read the policy from standard input`)
	}
	if others := without(without(named, "policy-file"), "selection"); *policyFile != "" && len(others) > 0 {
		return usageError(
			"backup-set retention: --policy-file carries the whole policy, so it cannot be combined with --%s; "+
				"put those values in the file instead",
			strings.Join(others, ", --"))
	}
	// Checked here, in the command line's own words, before the config
	// layer refuses the same thing in a file's: weekly_months is a window
	// in months, not a number of weekly backups (#1699).
	if *selection == config.RetentionSelectionAdditional && (contains(named, "daily-days") || contains(named, "weekly-months") || contains(named, "monthly-months")) {
		return usageError("backup-set retention: --selection additional counts backups in a tiers chain, and --daily-days, --weekly-months and --monthly-months are look-back windows; " +
			"write the chain as tiers (for example daily day 7, weekly week 5, monthly month 12) in a --policy-file instead")
	}
	// The acknowledgment consents to a write. On a command line that
	// writes nothing it acknowledges nothing, and silently accepting it
	// would teach an operator that the flag did something.
	if *acknowledge && len(named) == 0 {
		return usageError("backup-set retention: --acknowledge-medium-disclosure acknowledges a policy write, and this command line writes no policy; pass it alongside --policy-file or the policy flags")
	}

	// The whole policy is assembled BEFORE anything is opened, and that
	// ordering is the point rather than tidiness. --policy-file "-" reads
	// standard input, which finishes whenever whatever is on the other
	// end finishes: on a fifo, or in a pipeline, that is whenever the
	// operator says. Doing it after the open put an operator-controlled
	// pause between the engine check and the write, and an engine that
	// started during that pause was written straight over (#535, through
	// the guard meant to stop it). Read first, then claim the deployment,
	// then write, with nothing that can block in between.
	var override service.RetentionOverride
	if len(named) > 0 {
		var code int
		override, code = buildRetentionOverride(fs, *policyFile, timezone, weekStartsOn, dailyDays, weeklyMonths, monthlyMonths, protect)
		if code != 0 {
			return code
		}
		if contains(named, "selection") {
			if override.Selection != "" && override.Selection != *selection {
				return usageError("backup-set retention: --selection %s contradicts the policy file's selection: %s; say it once", *selection, override.Selection)
			}
			override.Selection = *selection
		}
		// A consent, not a policy field, so it rides beside the policy
		// rather than inside the file: a policy file that could carry its
		// own acknowledgment would be a file that consents on the
		// operator's behalf every time it is applied.
		override.AcknowledgeMediumDisclosure = *acknowledge
	}

	ctx := context.Background()
	// The two writes go through openConfigWriteRoute (#1148), which hands
	// them to a serving engine when a route to it was named and writes
	// here when nothing serves. Showing the policy in force stays on this
	// host's own file through openBackupService, as it always has: only
	// the writes need to reach the process that would otherwise never
	// read them.
	if *inherit || len(named) > 0 {
		route, cleanup, err := openConfigWriteRoute(ctx, *cfgPath)
		if err != nil {
			return fail(err)
		}
		defer cleanup()

		logStartup(ctx, logger(), app.BuildVersionInfo(version, commit))
		var got service.BackupSetRetention
		if *inherit {
			got, err = route.ClearBackupSetRetention(ctx, id)
		} else {
			got, err = route.SetBackupSetRetention(ctx, id, override)
		}
		if err != nil {
			return fail(err)
		}
		return printBackupSetRetentionAs(got, false)
	}

	svc, cleanup, err := openBackupServiceForRead(ctx, *cfgPath, *asJSON)
	if err != nil {
		return fail(err)
	}
	defer cleanup()

	got, err := svc.BackupSetRetention(ctx, id)
	if err != nil {
		return fail(err)
	}
	return printBackupSetRetentionAs(got, *asJSON)
}

// retentionPolicyFlagNames lists every flag that WRITES a policy, shared
// by the "did the operator ask for a write at all" check and by the
// builder, so the two cannot drift on which flags are writes. --inherit
// is deliberately not here: it is the other write, and the two are
// mutually exclusive.
var retentionPolicyFlagNames = []string{
	"policy-file", "timezone", "week-starts-on",
	"daily-days", "weekly-months", "monthly-months", "protect-last-known-good",
	"selection",
}

// visitedRetentionPolicyFlags returns the policy-writing flags actually
// passed, in the order fs.Visit reports them.
//
// fs.Visit rather than each flag's own zero value, for the reason
// buildSettingsPatch reads its flags that way: an explicitly passed
// --daily-days=0 or --protect-last-known-good=false (whose zero value is
// already true) is a value an operator can type and has to count as
// named. A zero here is not a legal policy and config.Validate will say
// so, which is the point: it has to REACH config.Validate to be refused.
func visitedRetentionPolicyFlags(fs *flag.FlagSet) []string {
	writes := make(map[string]bool, len(retentionPolicyFlagNames))
	for _, name := range retentionPolicyFlagNames {
		writes[name] = true
	}
	var named []string
	fs.Visit(func(f *flag.Flag) {
		if writes[f.Name] {
			named = append(named, f.Name)
		}
	})
	return named
}

func contains(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func without(names []string, drop string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n != drop {
			out = append(out, n)
		}
	}
	return out
}

// buildRetentionOverride turns the passed flags into the whole policy
// that will be written. It returns an exit code rather than an error for
// the one failure it owns, reading the policy file, which is a usage
// problem and not a service refusal.
func buildRetentionOverride(
	fs *flag.FlagSet, policyFile string,
	timezone, weekStartsOn *string, dailyDays, weeklyMonths, monthlyMonths *int, protect *bool,
) (service.RetentionOverride, int) {
	if policyFile != "" {
		data, err := readPolicyFile(policyFile)
		if err != nil {
			return service.RetentionOverride{}, fail(err)
		}
		// Parsed by core/service through config's own schema, strictly:
		// this command never learns what a retention block may contain,
		// so a key added there needs no change here.
		override, err := service.ParseRetentionOverride(data)
		if err != nil {
			return service.RetentionOverride{}, fail(err)
		}
		return override, 0
	}

	var o service.RetentionOverride
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "timezone":
			o.Timezone = *timezone
		case "week-starts-on":
			o.WeekStartsOn = *weekStartsOn
		case "daily-days":
			o.DailyDays = *dailyDays
		case "weekly-months":
			o.WeeklyMonths = *weeklyMonths
		case "monthly-months":
			o.MonthlyMonths = *monthlyMonths
		case "protect-last-known-good":
			v := *protect
			o.ProtectLastKnownGood = &v
		}
	})
	return o, 0
}

// readPolicyFile reads the policy from a path, or from standard input
// when the path is "-", so a policy can be piped in without ever touching
// the filesystem.
func readPolicyFile(path string) ([]byte, error) {
	if path == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return nil, fmt.Errorf("reading the policy from standard input: %w", err)
		}
		return data, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading the policy file: %w", err)
	}
	return data, nil
}

// printBackupSetRetention renders which policy is in force and where it
// came from.
//
// The attribution line is printed for BOTH cases, not only for an
// override. `retention --dry-run`'s own itemisation still names the
// policy only when a set overrides, with absence standing in for "the
// deployment's", and that asymmetry is a recorded limitation of a line
// pinned by a black-box contract suite rather than a design (see
// cmdRetention's own note). This command is new, nothing pins its output
// yet, and the question it exists to answer is exactly the one that
// asymmetry leaves half-answered, so it says the whole thing every time.
//
// The chain is rendered in printSettings' format on purpose: an operator
// moving between `settings` and this command reads one layout for one
// kind of thing.
// printBackupSetRetentionAs prints the state either as the API's object or as
// the text, so the read, the set and the clear answer in one voice.
func printBackupSetRetentionAs(r service.BackupSetRetention, asJSON bool) int {
	if asJSON {
		return emitWireJSON(service.BackupSetRetentionWire(r))
	}
	printBackupSetRetention(r)
	return 0
}

func printBackupSetRetention(r service.BackupSetRetention) {
	fmt.Printf("backup set: %s\n", r.BackupSetID)
	if r.IsOverride {
		fmt.Println("  retained under: this backup set's own policy")
	} else {
		fmt.Println("  retained under: the deployment's policy (inherited)")
	}
	printRetentionPolicyBlock("  ", r.Effective)

	if r.IsOverride {
		// What clearing would return this set to. Printed only for an
		// overriding set, because for an inheriting one it is the same
		// policy twice, and a surface that shows one policy under two
		// headings teaches an operator that the two headings mean the
		// same thing.
		fmt.Println("  the deployment's policy, which --inherit would return this set to:")
		printRetentionPolicyBlock("    ", r.Deployment)
	}
}

func printRetentionPolicyBlock(indent string, p service.RetentionSettings) {
	fmt.Printf("%stimezone: %s\n", indent, p.Timezone)
	fmt.Printf("%sweek_starts_on: %s\n", indent, p.WeekStartsOn)
	fmt.Printf("%sprotect_last_known_good: %v\n", indent, p.ProtectLastKnownGood)
	printSelectionLine(indent, p.Selection)
	fmt.Printf("%stiers:\n", indent)
	for _, t := range p.Tiers {
		fmt.Printf("%s  - name=%s granularity=%s keep=%d", indent, t.Name, t.Granularity, t.Keep)
		if t.PeriodDays != 0 {
			fmt.Printf(" period_days=%d", t.PeriodDays)
		}
		if t.WindowUnit != "" {
			fmt.Printf(" window_unit=%s", t.WindowUnit)
		}
		// The local hard drive is not spelled out, for printSettings'
		// reason at the identical line: it is what every deployment
		// already has, so naming it on every tier is a column an operator
		// reads past, and the two commands have to render one chain one
		// way. #622 made every tier name a destination on this boundary,
		// so this names the reserved local id where it used to test for
		// absence; where a tier actually points is settled once, in
		// core/service/storagedestinations.go, and never here.
		if t.Medium != "" && t.Medium != service.StorageMediumLocalID {
			fmt.Printf(" medium=%s", t.Medium)
		}
		fmt.Println()
	}
}

// printSelectionLine names the selection a chain is counted under, and
// only when it is additional (#1699). Overlapping is what every policy
// written before the field existed means, so it prints nothing: that keeps
// the output an existing deployment gets exactly what it was, which the
// black-box CLI suite pins, the same asymmetry the medium column uses.
func printSelectionLine(indent, selection string) {
	if selection == config.RetentionSelectionAdditional {
		fmt.Printf("%sselection: %s (each tier keeps its own backups)\n", indent, selection)
	}
}
