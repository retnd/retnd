package compat

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/retnd/retnd/core/internal/config"
)

// FR-35 clause 1: every config fixture under testdata/configs put through
// the exact load-then-validate path a daemon boots with, with both
// possible answers written down.
//
// A refusal is recorded as its literal text and an acceptance as the
// policy it resolved to, and neither choice is cosmetic. The words a
// refusal comes in are what an operator's runbook is written against, and
// what an acceptance is worth is the defaults Validate filled in, since
// "it validated" is the one thing about a valid config that cannot regress
// in an interesting way.
//
// The fixture directory is the unit of coverage here: a config shape
// nobody wrote a fixture for is a shape this cell says nothing about, so
// adding a fixture is how this clause grows.

// captureConfigValidation runs every fixture under testdata/configs
// through the exact path the daemon uses (config.Load, then Validate) and
// writes down what came back.
//
// For a refusal that is the error text, because the words a refusal comes
// in are the surface: an operator upgrading into a build that still
// refuses, but refuses differently, has had their runbook changed under
// them.
//
// For an acceptance it is the resolved policy, per backup set, not the
// word "ok". Validate's whole job on this struct is filling in defaults,
// so "it validated" is the one thing about it that could not regress
// interestingly, and #111's promise is specifically about what those
// defaults resolve TO.
func captureConfigValidation(fixtureDir string) (Cell, error) {
	names, err := filepath.Glob(filepath.Join(fixtureDir, "*.yaml"))
	if err != nil {
		return Cell{}, err
	}
	sort.Strings(names)
	if len(names) == 0 {
		return Cell{}, fmt.Errorf("no config fixtures under %s", fixtureDir)
	}

	var lines []string
	for _, path := range names {
		base := filepath.Base(path)
		cfg, err := config.Load(path)
		if err != nil {
			lines = append(lines, fmt.Sprintf("%s load: REFUSED %s", base, oneLine(err.Error())))
			continue
		}
		if err := cfg.Validate(); err != nil {
			lines = append(lines, fmt.Sprintf("%s validate: REFUSED %s", base, oneLine(err.Error())))
			continue
		}
		lines = append(lines, fmt.Sprintf("%s validate: accepted", base))
		lines = append(lines, fmt.Sprintf("%s   deployment policy: %s", base, policyLine(cfg.Retention)))
		for _, src := range cfg.Sources {
			for _, bs := range src.BackupSets {
				lines = append(lines, fmt.Sprintf("%s   set %s/%s: %s local_path=%s read_only=%v",
					base, src.Name, bs.Name, policyLine(bs.Retention), bs.LocalPath, bs.ReadOnly))
			}
		}
		lines = append(lines, fmt.Sprintf("%s   storage_mediums declared: %d", base, len(cfg.StorageMediums)))
		// Retained-copy encryption (EPIC N, #989), same rule: only the
		// fixtures about it print it, so every earlier fixture's lines
		// stay exactly as captured. The provider prints as its kind and
		// its source description, never anything resolved.
		if strings.Contains(base, "encryption") {
			e := cfg.RetainedCopyEncryption
			lines = append(lines, fmt.Sprintf("%s   deployment retained_copy_encryption: mode=%s provider=%s",
				base, e.Mode, providerLine(e.KeyProvider)))
			// The suite policy (EPIC T, #1314), printed only for the fixtures
			// named for it, so 09- and 10- keep the lines they were captured
			// with.
			if strings.Contains(base, "suite") {
				lines = append(lines, fmt.Sprintf("%s   deployment retained_copy_encryption suite=%s deprecated=%v", base, e.Suite, e.SuiteDeprecated))
			}
			for _, src := range cfg.Sources {
				for _, bs := range src.BackupSets {
					e := bs.RetainedCopyEncryption
					lines = append(lines, fmt.Sprintf("%s   set %s/%s retained_copy_encryption: mode=%s provider=%s override=%v",
						base, src.Name, bs.Name, e.Mode, providerLine(e.KeyProvider), bs.RetainedCopyEncryptionIsOverride()))
				}
			}
		}
		// The agents block (EPIC U, #1347), same rule: only the fixtures
		// named for it print it.
		if strings.Contains(base, "agent") {
			a := cfg.Agents
			lines = append(lines, fmt.Sprintf("%s   deployment agents: http_transport=%s rate_limit_per_minute=%d confirmation_ttl=%s audit_retention_days=%d max_pending_confirmations=%d",
				base, a.HTTPTransport, a.RateLimitPerMinute, a.ConfirmationTTL, a.AuditRetentionDays, a.MaxPendingConfirmations))
		}
		// The observability block (EPIC O, #903), same rule: only the
		// fixtures named for it print it, and 14 prints it for a config that
		// never wrote the block, so the all-off defaults an upgrade lands on
		// are a captured line rather than an assumption.
		if strings.Contains(base, "observability") {
			o := cfg.Observability
			w := o.Alerts.Webhook
			ref := "none"
			switch {
			case w.URLRef.File != "":
				ref = "file"
			case w.URLRef.Env != "":
				ref = "env"
			case len(w.URLRef.Command) > 0:
				ref = "command"
			}
			lines = append(lines, fmt.Sprintf("%s   deployment observability: metrics.enabled=%v min_rebuild_interval=%s logs.level=%s alerts.delivery=%s webhook.dialect=%s url_ref=%s allow_insecure_http=%v refresh_interval=%s resolve_ttl=%s",
				base, o.Metrics.Enabled, o.Metrics.MinRebuildInterval, o.Logs.Level, o.Alerts.Delivery, w.Dialect, ref, w.AllowInsecureHTTP, w.RefreshInterval, w.ResolveTTL))
		}
		if strings.Contains(base, "repository-maintenance") {
			lines = append(lines, fmt.Sprintf("%s   deployment repository_maintenance: enabled=%v", base, cfg.RepositoryMaintenanceEnabled(config.RepositoryDomainConfig{})))
			for _, d := range cfg.RepositoryDomains {
				lines = append(lines, fmt.Sprintf("%s   domain %s repository_maintenance: enabled=%v override=%v", base, d.ID, cfg.RepositoryMaintenanceEnabled(d), d.Maintenance.Enabled != nil))
			}
		}
		if strings.Contains(base, "repository-domain") {
			for _, d := range cfg.RepositoryDomains {
				lines = append(lines, fmt.Sprintf("%s   domain %s medium=%q", base, d.ID, d.Medium))
			}
		}
		// Assurance (EPIC Q, #982) is printed only for the fixtures that are
		// about it, so every earlier fixture's lines stay exactly as they
		// were captured.
		if strings.Contains(base, "assurance") {
			d := cfg.Assurance
			lines = append(lines, fmt.Sprintf("%s   deployment assurance: scrub=%s/%s recovery_test=%s/%s/%q staging_ttl=%s reads=%d per_destination=%d",
				base, d.Scrub.Cadence, d.Scrub.Strategy, d.RecoveryTest.Mode, d.RecoveryTest.Cadence, d.RecoveryTest.ValidatorID,
				d.StagingTTL, d.MaxConcurrentFullReads, d.MaxPerDestination))
			for _, src := range cfg.Sources {
				for _, bs := range src.BackupSets {
					a := bs.Assurance
					lines = append(lines, fmt.Sprintf("%s   set %s/%s assurance: scrub=%s/%s recovery_test=%s/%s/%q override=%v",
						base, src.Name, bs.Name, a.Scrub.Cadence, a.Scrub.Strategy, a.RecoveryTest.Mode, a.RecoveryTest.Cadence, a.RecoveryTest.ValidatorID, bs.AssuranceIsOverride()))
				}
			}
		}
	}
	return Cell{
		Certifies: "FR-35 clause 1: a medium-free config validates to the same outcome, with the same resolved policy per backup set, and the refusals it can hit still come in the same words.",
		Rule:      RuleIdentical,
		Lines:     lines,
	}, nil
}

// providerLine renders a resolved key provider as its kind and, for an
// external one, the source description secretref.Ref.String gives (the
// executable only for a command, never its arguments).
func providerLine(p config.RetainedCopyKeyProvider) string {
	switch p.Kind() {
	case config.KeyProviderExternal:
		return "external(" + p.ExternalRef().String() + ")"
	case "":
		return "-"
	default:
		return p.Kind()
	}
}

// policyLine renders a resolved config.Retention as one deterministic
// line: the chain it decides with, spelled tier by tier, plus the
// calendar and the last-known-good switch.
//
// Every field a tier carries is printed, the medium included. On a
// medium-free config that prints as "-" for every tier, and it is here
// precisely so that a build which starts resolving an absent medium to
// something other than the implicit local one is a red cell rather than a
// silent behavior change.
func policyLine(r config.Retention) string {
	tiers := r.EffectiveTiers()
	parts := make([]string, 0, len(tiers))
	for _, t := range tiers {
		medium := t.EffectiveMedium()
		if medium == "" {
			medium = "-"
		}
		window := t.WindowUnit
		if window == "" {
			window = "-"
		}
		parts = append(parts, fmt.Sprintf("%s(gran=%s,keep=%d,period_days=%d,window=%s,medium=%s)",
			t.Name, t.Granularity, t.Keep, t.PeriodDays, window, medium))
	}
	protect := "unset"
	if r.ProtectLastKnownGood != nil {
		protect = fmt.Sprintf("%v", *r.ProtectLastKnownGood)
	}
	line := fmt.Sprintf("tz=%s week_starts=%s protect_lkg=%s chain=[%s]",
		r.Timezone, r.WeekStartsOn, protect, strings.Join(parts, " "))
	// Only when the policy names one (#1699), so every policy that does
	// not keeps the exact line it had before the field existed.
	if r.Selection != "" {
		line += " selection=" + r.Selection
	}
	return line
}

// oneLine folds a multi-line error into one line. Validate reports every
// problem it found at once, and a multi-line value in a line-oriented
// corpus turns one changed message into a shapeless diff.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " | ")), " ")
}

// writeConfig materialises a config for the CLI cells, with the backup
// set's local_path and the state database pointed at a real directory.
func writeConfig(path, body string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
}
