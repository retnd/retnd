package apiclient

import (
	"context"
	"net/url"
	"strconv"

	"github.com/retnd/retnd/core/apicontract"
)

// The typed calls.
//
// Each one names a contract operation id and hands over its path
// parameters in the order the contract declares them; none of them builds
// a URL, and none of them declares a request or response type. That is the
// point: the path, the method, whether a session is required, whether the
// double-submit token is required, which status counts as success and
// which error codes are legal all come from core/apicontract, so an
// operation that changes in api/v1/openapi.json changes here by
// regeneration rather than by somebody noticing.
//
// The set below is the surface the commands issue #543 and #544 route need
// - the mutating backup-set verbs, the two steps a create takes before
// them, and the five operations the reads `sources`, `status`, `artifacts`
// and the retention preview put their questions to - plus the
// session verbs. It is deliberately not all forty-six operations: an
// untested wrapper around an endpoint no command calls is a claim that
// this client works against it, and nothing here has watched that claim
// fail. Adding one is three lines and a contract id.
//
// setBackupSetEnabled and setBackupSetReadOnly were absent under that
// same rule and have a caller now (#788). `backup-set enabled` and
// `backup-set read-only` are the two post-creation toggles a terminal
// could not reach at all, and both rewrite config.yaml, so beside a
// serving engine they were refused with nothing on the other side of the
// refusal. These are that other side.

// ListBackupSets is GET /backup-sets: the configuration the ENGINE holds,
// which is the whole reason a CLI would ask over HTTP rather than read the
// file itself.
func (c *Client) ListBackupSets(ctx context.Context) (apicontract.ListBackupSetsResponse, error) {
	var out apicontract.ListBackupSetsResponse
	err := c.call(ctx, "listBackupSets", nil, nil, &out)
	return out, err
}

func (c *Client) GetNewBackupSetDefaults(ctx context.Context) (apicontract.NewBackupSetDefaultsResponse, error) {
	var out apicontract.NewBackupSetDefaultsResponse
	err := c.call(ctx, "getNewBackupSetDefaults", nil, nil, &out)
	return out, err
}

// GetBackupSet is GET /backup-sets/{source}/{set}.
//
// Two arguments rather than one composite id, because that is what the
// contract publishes and what the engine routes. It used to be one, back
// when the document spelled this path "/backup-sets/{id}": fillPath
// escapes a parameter, as it must, so "production/postgres" went out as
// "production%2Fpostgres" and every backup set that existed came back
// BACKUP_SET_NOT_FOUND (PR #546 review).
func (c *Client) GetBackupSet(ctx context.Context, source, set string) (apicontract.BackupSet, error) {
	var out apicontract.BackupSet
	err := c.call(ctx, "getBackupSet", []string{source, set}, nil, &out)
	return out, err
}

// CreateBackupSet is POST /backup-sets, the operation whose CLI twin
// wrote past a running engine in issue #535.
func (c *Client) CreateBackupSet(ctx context.Context, req apicontract.CreateBackupSetRequest) (apicontract.CreateBackupSetResponse, error) {
	var out apicontract.CreateBackupSetResponse
	err := c.call(ctx, "createBackupSet", nil, req, &out)
	return out, err
}

// ImportSSHKey is POST /ssh-keys: the private key this deployment will
// use to reach a source, handed over once so the engine can keep its own
// copy.
//
// It is here because `backup-set create --ssh-key-file` has to import
// before it can name a key id, and importing into whatever filesystem the
// CLI happens to be running on is importing into the wrong place when the
// key store belongs to the process being routed to. The request carries
// key material, which is the only body in this package that does; it is
// built by the caller from a file it read, sent once, and held nowhere
// else. Nothing here logs it, and the response deliberately carries a
// reference and a fingerprint rather than the key.
func (c *Client) ImportSSHKey(ctx context.Context, req apicontract.ImportSSHKeyRequest) (apicontract.ImportSSHKeyResponse, error) {
	var out apicontract.ImportSSHKeyResponse
	err := c.call(ctx, "importSSHKey", nil, req, &out)
	return out, err
}

// ProbeHostKey is POST /ssh/host-key-probe: open a connection to a source
// from where the ENGINE is, and report the host key that answered.
//
// Which end probes is the whole point. `--trust-host-key` is trust on
// first use, and the machine that has to be able to reach the source is
// the one that will be pulling backups off it. A CLI that probed from its
// own host would trust a key seen from somewhere the backups never travel,
// and would fail outright wherever the source is only reachable from the
// engine's network.
func (c *Client) ProbeHostKey(ctx context.Context, req apicontract.HostKeyProbeRequest) (apicontract.HostKeyProbeResponse, error) {
	var out apicontract.HostKeyProbeResponse
	err := c.call(ctx, "probeHostKey", nil, req, &out)
	return out, err
}

// TestConnection is POST /backup-sets/test-connection, in either of its
// two modes: name BackupSetID to re-check a set that already exists, or
// fill in the connection details to check a candidate before it is saved
// (issue #624 gave the CLI a caller for both).
//
// Which end runs the check is ProbeHostKey's point restated: the machine
// that has to be able to reach the source is the one that will be pulling
// backups off it, and it is also the one whose live feed the six steps
// belong on. A check run from this host would prove a route the backups
// never travel and would leave its result in a terminal nobody else can
// see.
//
// One method for both modes because it is one route and one response
// shape. The contract's own rule, exactly one mode per request, is the
// caller's to keep: engineroute.go builds one or the other and never both.
func (c *Client) TestConnection(ctx context.Context, req apicontract.TestConnectionRequest) (apicontract.TestConnectionResponse, error) {
	var out apicontract.TestConnectionResponse
	err := c.call(ctx, "testCandidateConnection", nil, req, &out)
	return out, err
}

// UpdateBackupSet is PATCH /backup-sets/{source}/{set}.
func (c *Client) UpdateBackupSet(ctx context.Context, source, set string, req apicontract.UpdateBackupSetRequest) (apicontract.BackupSet, error) {
	var out apicontract.BackupSet
	err := c.call(ctx, "updateBackupSet", []string{source, set}, req, &out)
	return out, err
}

// RemoveBackupSet is DELETE /backup-sets/{source}/{set}.
func (c *Client) RemoveBackupSet(ctx context.Context, source, set string) error {
	return c.call(ctx, "removeBackupSet", []string{source, set}, nil, nil)
}

// SetBackupSetEnabled is POST /backup-sets/{source}/{set}/enabled, and
// SetBackupSetReadOnly is POST /backup-sets/{source}/{set}/read-only.
//
// Both answer with the WHOLE backup set rather than with an
// acknowledgement, which is what lets the command print the posture the
// engine actually holds instead of the one it asked for. That
// distinction is the verb's own rule (backupsettoggle.go): a write that
// was coerced and a write that did exactly what was asked are different
// outcomes, and a caller that echoed its own request would report the
// second for both.
func (c *Client) SetBackupSetEnabled(ctx context.Context, source, set string, req apicontract.SetEnabledRequest) (apicontract.BackupSet, error) {
	var out apicontract.BackupSet
	err := c.call(ctx, "setBackupSetEnabled", []string{source, set}, req, &out)
	return out, err
}

func (c *Client) TwinBackupSet(ctx context.Context, source, set string, req apicontract.TwinBackupSetRequest) (apicontract.BackupSetTwin, error) {
	var out apicontract.BackupSetTwin
	err := c.call(ctx, "twinBackupSet", []string{source, set}, req, &out)
	return out, err
}

func (c *Client) SetBackupSetReadOnly(ctx context.Context, source, set string, req apicontract.SetReadOnlyRequest) (apicontract.BackupSet, error) {
	var out apicontract.BackupSet
	err := c.call(ctx, "setBackupSetReadOnly", []string{source, set}, req, &out)
	return out, err
}

// GetBackupSetRetention is GET /backup-sets/{source}/{set}/retention.
func (c *Client) GetBackupSetRetention(ctx context.Context, source, set string) (apicontract.BackupSetRetention, error) {
	var out apicontract.BackupSetRetention
	err := c.call(ctx, "getBackupSetRetention", []string{source, set}, nil, &out)
	return out, err
}

// SetBackupSetRetention is PUT /backup-sets/{source}/{set}/retention.
func (c *Client) SetBackupSetRetention(ctx context.Context, source, set string, req apicontract.RetentionOverride) (apicontract.BackupSetRetention, error) {
	var out apicontract.BackupSetRetention
	err := c.call(ctx, "setBackupSetRetention", []string{source, set}, req, &out)
	return out, err
}

// ClearBackupSetRetention is DELETE /backup-sets/{source}/{set}/retention,
// which answers with the policy the set falls back to rather than with
// nothing.
func (c *Client) ClearBackupSetRetention(ctx context.Context, source, set string) (apicontract.BackupSetRetention, error) {
	var out apicontract.BackupSetRetention
	err := c.call(ctx, "clearBackupSetRetention", []string{source, set}, nil, &out)
	return out, err
}

// GetSettings is GET /settings: the retention and capacity policy the
// ENGINE is deciding with, resolved, which is a different fact from what
// this host's config.yaml says and the whole reason to ask over HTTP.
func (c *Client) GetSettings(ctx context.Context) (apicontract.SettingsResponse, error) {
	var out apicontract.SettingsResponse
	err := c.call(ctx, "getSettings", nil, nil, &out)
	return out, err
}

// UpdateSettings is PATCH /settings, the other configuration write a
// terminal can make. It is here rather than left for later because
// `settings patch` is refused beside a running engine (#538) and this is
// the only thing that can replace that refusal with a change that lands.
func (c *Client) UpdateSettings(ctx context.Context, req apicontract.UpdateSettingsRequest) (apicontract.SettingsResponse, error) {
	var out apicontract.SettingsResponse
	err := c.call(ctx, "updateSettings", nil, req, &out)
	return out, err
}

// UpdateAssuranceSettings is PATCH /settings/assurance (EPIC Q, #982): the
// deployment-wide assurance policy, written by the engine that is deciding
// with it. It is here for UpdateSettings's reason: a change left in
// config.yaml beside a serving engine is one that process never reads.
func (c *Client) UpdateAssuranceSettings(ctx context.Context, req apicontract.UpdateAssuranceSettingsRequest) (apicontract.AssuranceSettingsResponse, error) {
	var out apicontract.AssuranceSettingsResponse
	err := c.call(ctx, "updateAssuranceSettings", nil, req, &out)
	return out, err
}

// UpdateObservabilitySettings is PATCH /settings/observability (EPIC O,
// #898): the deployment-wide observability block, written by the engine that
// is serving it, for UpdateSettings's reason: a change left in config.yaml
// beside a serving engine is one that process never reads.
func (c *Client) UpdateObservabilitySettings(ctx context.Context, req apicontract.UpdateObservabilitySettingsRequest) (apicontract.ObservabilitySettingsResponse, error) {
	var out apicontract.ObservabilitySettingsResponse
	err := c.call(ctx, "updateObservabilitySettings", nil, req, &out)
	return out, err
}

// MintScrapeToken is POST /settings/observability/scrape-token. The answer
// carries the credential itself, once; nothing afterwards returns it.
func (c *Client) MintScrapeToken(ctx context.Context) (apicontract.MintedScrapeToken, error) {
	var out apicontract.MintedScrapeToken
	err := c.call(ctx, "mintScrapeToken", nil, nil, &out)
	return out, err
}

// UpdateBackupSetAssurance is PATCH /backup-sets/{source}/{set}/assurance.
func (c *Client) UpdateBackupSetAssurance(ctx context.Context, source, set string, req apicontract.UpdateBackupSetAssuranceRequest) (apicontract.BackupSetAssurance, error) {
	var out apicontract.BackupSetAssurance
	err := c.call(ctx, "updateBackupSetAssurance", []string{source, set}, req, &out)
	return out, err
}

// ResetBackupSetAssurance is DELETE /backup-sets/{source}/{set}/assurance,
// which answers with the policy the set falls back to.
func (c *Client) ResetBackupSetAssurance(ctx context.Context, source, set string) (apicontract.BackupSetAssurance, error) {
	var out apicontract.BackupSetAssurance
	err := c.call(ctx, "resetBackupSetAssurance", []string{source, set}, nil, &out)
	return out, err
}

// UpdateWorkflowSettings is PATCH /settings/workflow (#1148): the
// deployment-wide hook configuration, written by the engine that is
// running the hooks. SetWorkflowEnvironment and UnsetWorkflowEnvironment
// are PUT and DELETE /settings/workflow/environment/{name}, and answer
// with the scope's whole list rather than the one entry.
func (c *Client) UpdateWorkflowSettings(ctx context.Context, req apicontract.UpdateWorkflowSettingsRequest) (apicontract.WorkflowSettingsResponse, error) {
	var out apicontract.WorkflowSettingsResponse
	err := c.call(ctx, "updateWorkflowSettings", nil, req, &out)
	return out, err
}

func (c *Client) SetWorkflowEnvironment(ctx context.Context, name string, req apicontract.WorkflowEnvironmentVariableRequest) (apicontract.ListWorkflowEnvironmentResponse, error) {
	var out apicontract.ListWorkflowEnvironmentResponse
	err := c.call(ctx, "setWorkflowEnvironment", []string{name}, req, &out)
	return out, err
}

func (c *Client) UnsetWorkflowEnvironment(ctx context.Context, name string) (apicontract.ListWorkflowEnvironmentResponse, error) {
	var out apicontract.ListWorkflowEnvironmentResponse
	err := c.call(ctx, "unsetWorkflowEnvironment", []string{name}, nil, &out)
	return out, err
}

// UpdateBackupSetWorkflow is PATCH /backup-sets/{source}/{set}/workflow
// (#1148), and the two environment calls below it are PUT and DELETE
// .../workflow/environment/{name} for one set's own layer.
func (c *Client) UpdateBackupSetWorkflow(ctx context.Context, source, set string, req apicontract.UpdateBackupSetWorkflowRequest) (apicontract.BackupSetWorkflowResponse, error) {
	var out apicontract.BackupSetWorkflowResponse
	err := c.call(ctx, "updateBackupSetWorkflow", []string{source, set}, req, &out)
	return out, err
}

func (c *Client) SetBackupSetWorkflowEnvironment(ctx context.Context, source, set, name string, req apicontract.WorkflowEnvironmentVariableRequest) (apicontract.ListWorkflowEnvironmentResponse, error) {
	var out apicontract.ListWorkflowEnvironmentResponse
	err := c.call(ctx, "setBackupSetWorkflowEnvironment", []string{source, set, name}, req, &out)
	return out, err
}

func (c *Client) UnsetBackupSetWorkflowEnvironment(ctx context.Context, source, set, name string) (apicontract.ListWorkflowEnvironmentResponse, error) {
	var out apicontract.ListWorkflowEnvironmentResponse
	err := c.call(ctx, "unsetBackupSetWorkflowEnvironment", []string{source, set, name}, nil, &out)
	return out, err
}

// SystemHealth is GET /system/health, half of what `status` reports.
func (c *Client) SystemHealth(ctx context.Context) (apicontract.HealthResponse, error) {
	var out apicontract.HealthResponse
	err := c.call(ctx, "getSystemHealth", nil, nil, &out)
	return out, err
}

// SystemVersion is GET /system/version. It carries the engine's own
// config_revision, which is what lets a command say WHICH configuration
// the answer came from rather than only what it said.
func (c *Client) SystemVersion(ctx context.Context) (apicontract.VersionResponse, error) {
	var out apicontract.VersionResponse
	err := c.call(ctx, "getSystemVersion", nil, nil, &out)
	return out, err
}

// SystemCapabilities is GET /system/capabilities: what the platform the
// engine runs on can do. A fact about the serving process and the host it is
// in, which is why only the engine can say it (#1152).
func (c *Client) SystemCapabilities(ctx context.Context) (apicontract.CapabilitiesResponse, error) {
	var out apicontract.CapabilitiesResponse
	err := c.call(ctx, "getSystemCapabilities", nil, nil, &out)
	return out, err
}

// StagingDirectories is GET /system/staging-directories (issue #1179): the sub-folders
// of one folder under the staging root of the machine the engine runs on. An
// empty path is the root, and sends no query.
func (c *Client) StagingDirectories(ctx context.Context, path string) (apicontract.StagingDirectoryResponse, error) {
	var out apicontract.StagingDirectoryResponse
	var query url.Values
	if path != "" {
		query = url.Values{"path": []string{path}}
	}
	err := c.callQuery(ctx, "listStagingDirectories", nil, query, nil, &out)
	return out, err
}

// FirstRunStatus is GET /system/first-run: which of the guided setup steps
// the engine counts as done, pending or skipped. The administrator and the
// mail server live in the web host, not in this process, so only the engine
// can answer (#1152).
func (c *Client) FirstRunStatus(ctx context.Context) (apicontract.FirstRunStatusResponse, error) {
	var out apicontract.FirstRunStatusResponse
	err := c.call(ctx, "getFirstRunStatus", nil, nil, &out)
	return out, err
}

// CompleteFirstRun is POST /system/first-run: the first configuration a
// fresh install is given, written by the engine still serving its setup
// flow. It is how `backup-set create` finishes a first run from a terminal
// (#1254), with the same spec the wizard sends.
func (c *Client) CompleteFirstRun(ctx context.Context, spec apicontract.BackupSetSpec) (apicontract.CompleteFirstRunResponse, error) {
	var out apicontract.CompleteFirstRunResponse
	err := c.call(ctx, "completeFirstRun", nil, spec, &out)
	return out, err
}

// DrivesSettings is GET /settings/drives.
func (c *Client) DrivesSettings(ctx context.Context) (apicontract.DrivesSettings, error) {
	var out apicontract.DrivesSettings
	err := c.call(ctx, "getDrivesSettings", nil, nil, &out)
	return out, err
}

// UpdateDrivesSettings is PATCH /settings/drives.
func (c *Client) UpdateDrivesSettings(ctx context.Context, req apicontract.UpdateDrivesSettingsRequest) (apicontract.DrivesSettings, error) {
	var out apicontract.DrivesSettings
	err := c.call(ctx, "updateDrivesSettings", nil, req, &out)
	return out, err
}

// ListDrives is GET /drives.
func (c *Client) ListDrives(ctx context.Context) (apicontract.DrivesResponse, error) {
	var out apicontract.DrivesResponse
	err := c.call(ctx, "listDrives", nil, nil, &out)
	return out, err
}

// StorageStatus is GET /system/storage, the other half of `status`.
func (c *Client) StorageStatus(ctx context.Context) (apicontract.ListStorageStatusResponse, error) {
	var out apicontract.ListStorageStatusResponse
	err := c.call(ctx, "listStorageStatus", nil, nil, &out)
	return out, err
}

// ListArtifacts is GET /backups: every artifact the ENGINE's journal holds
// at the moment it is asked, optionally narrowed to one backup set.
//
// setID is a "source/set" id and goes in the QUERY rather than the path,
// which is why this is the one call in this package that sends one at all.
// An empty setID sends no query, and that is not the same request as
// ?setId=: the contract refuses an id naming no configured backup set
// rather than answering it with an empty list, so an empty filter sent as
// a filter would turn "show me everything" into a 404.
//
// The unfiltered listing includes the artifacts of backup sets whose
// configuration was removed (issue #391), and every artifact carries
// retention_policy so a caller can tell those apart (issue #523).
func (c *Client) ListArtifacts(ctx context.Context, setID string) (apicontract.ListArtifactsResponse, error) {
	var query url.Values
	if setID != "" {
		query = url.Values{"setId": []string{setID}}
	}
	var out apicontract.ListArtifactsResponse
	err := c.callQuery(ctx, "listArtifacts", nil, query, nil, &out)
	return out, err
}

// GetArtifact is GET /backups/{source}/{set}/{name}.
//
// Three arguments rather than one composite id, for GetBackupSet's reason
// one level deeper: the contract used to spell this "/backups/{id}", and
// an artifact id is three segments, so fillPath escaped two slashes into
// one unroutable parameter and this operation could not be called at all
// (PR #546 review).
func (c *Client) GetArtifact(ctx context.Context, source, set, name string) (apicontract.Artifact, error) {
	var out apicontract.Artifact
	err := c.call(ctx, "getArtifact", []string{source, set, name}, nil, &out)
	return out, err
}

// PreviewRetention is GET /backup-sets/{source}/{set}/retention/preview:
// the plan the ENGINE would apply, derived from the configuration that
// engine holds rather than from the file on disk.
//
// It issues a plan_id and deletes nothing. FR-20's deletion runs through
// applyRetention, which refuses unless the plan it re-derives still
// fingerprints as the one that id was issued for, and this package
// deliberately has no method for that: `retnd retention` is a
// preview in both its modes (retention.go's own doc) and a CLI apply would
// be a second authorisation path beside the one an administrator reviews.
func (c *Client) PreviewRetention(ctx context.Context, source, set string) (apicontract.RetentionPlan, error) {
	var out apicontract.RetentionPlan
	err := c.call(ctx, "previewRetention", []string{source, set}, nil, &out)
	return out, err
}

// The storage-destination surface (G2.2, issue #594), which is what makes
// `retnd medium add|edit|remove|import-credentials` work beside a
// running engine instead of being refused.
//
// They are here under this file's own rule and not in spite of it: each
// one has a command that drives it (core/cmd/retnd/medium.go),
// so none of them is an untested wrapper claiming this client works
// against a route nothing calls.

// ImportStorageCredentials is POST /storage-credentials: the one call on
// this client that ever carries S3 credential material, and it carries it
// once, in one direction.
//
// The material arrives on this process's STDIN (`medium
// import-credentials --stdin`) and leaves in a request body over the
// session this client already holds. It is never a command-line argument,
// so it is not in the process table and not in shell history, and the
// response is an id, so there is nothing to redact in anything printed
// afterwards.
func (c *Client) ImportStorageCredentials(ctx context.Context, req apicontract.ImportStorageCredentialsRequest) (apicontract.ImportStorageCredentialsResponse, error) {
	var out apicontract.ImportStorageCredentialsResponse
	err := c.call(ctx, "importStorageCredentials", nil, req, &out)
	return out, err
}

// ListStorageMediums is GET /storage-mediums: the destinations the ENGINE
// holds, which is why a terminal would ask over HTTP rather than read the
// file itself.
func (c *Client) ListStorageMediums(ctx context.Context) (apicontract.ListStorageMediumsResponse, error) {
	var out apicontract.ListStorageMediumsResponse
	err := c.call(ctx, "listStorageMediums", nil, nil, &out)
	return out, err
}

// GetStorageMedium is GET /storage-mediums/{id}.
func (c *Client) GetStorageMedium(ctx context.Context, id string) (apicontract.StorageMediumSummary, error) {
	var out apicontract.StorageMediumSummary
	err := c.call(ctx, "getStorageMedium", []string{id}, nil, &out)
	return out, err
}

// PreflightStorageMedium is POST /storage-mediums/{id}/preflight: the
// check by id, against a destination this deployment already declares.
//
// The candidate form beside it has been here since #594 because `medium
// add` verifies before it writes and the check and the write have to
// happen in one world. This one is here for a reason of its own, and it
// arrived with #636: a check that PASSES now clears that destination's
// unverified mark, which is a configuration write, so it belongs on the
// door configuration writes go through rather than beside the reads. The
// process that clears the mark has to be the process whose configuration
// the mark is in.
//
// "local" is a legal id: the engine answers it with the local hard
// drive's own check (#622), which is why nothing here filters the id.
func (c *Client) PreflightStorageMedium(ctx context.Context, id string) (apicontract.MediumPreflightResponse, error) {
	var out apicontract.MediumPreflightResponse
	err := c.call(ctx, "preflightStorageMedium", []string{id}, nil, &out)
	return out, err
}

// StorageMediumUsage is GET /storage-mediums/{id}/usage: FR-30's report of
// what is actually on a destination, per backup set.
func (c *Client) StorageMediumUsage(ctx context.Context, id string) (apicontract.StorageMediumUsageResponse, error) {
	var out apicontract.StorageMediumUsageResponse
	err := c.call(ctx, "getStorageMediumUsage", []string{id}, nil, &out)
	return out, err
}

// PreflightStorageMediumCandidate is POST /storage-mediums/preflight:
// prove a destination that has not been saved. It writes nothing whatever
// the report says.
func (c *Client) PreflightStorageMediumCandidate(ctx context.Context, req apicontract.StorageMediumRequest) (apicontract.MediumPreflightResponse, error) {
	var out apicontract.MediumPreflightResponse
	err := c.call(ctx, "preflightStorageMediumCandidate", nil, req, &out)
	return out, err
}

// CreateStorageMedium is POST /storage-mediums.
func (c *Client) CreateStorageMedium(ctx context.Context, req apicontract.StorageMediumRequest) (apicontract.StorageMediumSummary, error) {
	var out apicontract.StorageMediumSummary
	err := c.call(ctx, "createStorageMedium", nil, req, &out)
	return out, err
}

// UpdateStorageMedium is PUT /storage-mediums/{id}.
func (c *Client) UpdateStorageMedium(ctx context.Context, id string, req apicontract.StorageMediumRequest) (apicontract.StorageMediumSummary, error) {
	var out apicontract.StorageMediumSummary
	err := c.call(ctx, "updateStorageMedium", []string{id}, req, &out)
	return out, err
}

// RemoveStorageMedium is DELETE /storage-mediums/{id}, which the engine
// refuses while any copy names the destination (FR-30), and since H2.2
// (#622) also when the destination is the local hard drive or is the one
// a newly created retention tier starts on.
func (c *Client) RemoveStorageMedium(ctx context.Context, id string) error {
	return c.call(ctx, "removeStorageMedium", []string{id}, nil, nil)
}

// SetDefaultStorageMedium is PUT /storage-mediums/{id}/default: make this
// the destination a NEWLY CREATED retention tier starts on (H2.2, #622).
//
// It carries no body. The whole content of the request is which
// destination, and that is in the path, so a body would be a second place
// for the same fact to be written and a second thing for the engine to
// have to reconcile against the path.
func (c *Client) SetDefaultStorageMedium(ctx context.Context, id string) (apicontract.StorageMediumSummary, error) {
	var out apicontract.StorageMediumSummary
	err := c.call(ctx, "setDefaultStorageMedium", []string{id}, nil, &out)
	return out, err
}

// ConfigureStorageMedium is PUT /storage-mediums/{id}/configuration
// (#1154): create or replace a destination in its backend's own field ids.
// The engine proves the configuration in front of the write and refuses
// when it fails, and answers with the destination as it now stands.
func (c *Client) ConfigureStorageMedium(ctx context.Context, id string, req apicontract.MediumConfigurationRequest) (apicontract.StorageMediumSummary, error) {
	var out apicontract.StorageMediumSummary
	err := c.call(ctx, "configureStorageMedium", []string{id}, req, &out)
	return out, err
}

// PreflightStorageMediumConfiguration is POST
// /storage-mediums/{id}/configuration/preflight: prove a configuration that
// has not been written. It writes nothing whatever the report says.
func (c *Client) PreflightStorageMediumConfiguration(ctx context.Context, id string, req apicontract.MediumConfigurationRequest) (apicontract.MediumPreflightResponse, error) {
	var out apicontract.MediumPreflightResponse
	err := c.call(ctx, "preflightStorageMediumConfiguration", []string{id}, req, &out)
	return out, err
}

// CreateRepositoryDomain is POST /repositories (issue #862): declare a
// repository security boundary.
//
// It answers with the domain's HEALTH rather than with an echo of the
// declaration, because that is the shape the route answers with -- but
// NOT a probe: declaring opens no storage and resolves no passphrase
// reference, so what comes back is built from the declaration (the id,
// the co-tenancy posture, DEGRADED, and a detail saying the store is
// written by the first backup run into the domain) with every access
// boolean false because nothing was measured. GET /repositories is what
// probes, and a domain nothing has run into yet reads there as reachable
// and not yet readable.
func (c *Client) CreateRepositoryDomain(ctx context.Context, req apicontract.CreateRepositoryDomainRequest) (apicontract.RepositoryHealth, error) {
	var out apicontract.RepositoryHealth
	err := c.call(ctx, "createRepositoryDomain", nil, req, &out)
	return out, err
}

func (c *Client) ExportRepositoryPassphrase(ctx context.Context, domain string, req apicontract.ExportRepositoryPassphraseRequest) (apicontract.RepositoryPassphraseCustody, error) {
	var out apicontract.RepositoryPassphraseCustody
	err := c.call(ctx, "exportRepositoryPassphrase", []string{domain}, req, &out)
	return out, err
}

func (c *Client) ConfirmRepositoryPassphraseExport(ctx context.Context, domain string) (apicontract.RepositoryPassphraseCustody, error) {
	var out apicontract.RepositoryPassphraseCustody
	err := c.call(ctx, "confirmRepositoryPassphraseExport", []string{domain}, nil, &out)
	return out, err
}

// ListActivity is GET /activity: the deployment-wide lifecycle feed, newest
// first.
//
// limit is advisory in both directions and matches the route's own
// handling: zero or less sends no query at all and takes the engine's
// default, and a number above the engine's maximum is clamped there rather
// than refused. A caller asking for a feed gets a feed.
//
// This is the one read in this package whose answer is RENDERED rather
// than compared. readmode.go's doc explains why the other four are
// comparisons: each of those commands prints something the contract cannot
// express, so re-rendering from the wire would print less than the direct
// route does. This feed has no such gap. Every column `activity` shows is
// a field of ActivityEvent, so beside a live engine the honest thing is to
// print the engine's own answer, and a set comparison would be worse than
// useless here anyway: the log grows while the two reads happen, so two
// truthful answers taken a round trip apart legitimately differ at the
// newest end.
func (c *Client) ListActivity(ctx context.Context, limit int) (apicontract.ListActivityResponse, error) {
	return c.ListActivityBefore(ctx, limit, "")
}

// ListActivityBefore is ListActivity for the page behind a cursor (#1152):
// before is a next_cursor an earlier answer named, sent back as ?before=. An
// empty one sends none and reads the newest page, which is what ListActivity
// is.
func (c *Client) ListActivityBefore(ctx context.Context, limit int, before string) (apicontract.ListActivityResponse, error) {
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if before != "" {
		query.Set("before", before)
	}
	if len(query) == 0 {
		query = nil
	}
	var out apicontract.ListActivityResponse
	err := c.callQuery(ctx, "listActivity", nil, query, nil, &out)
	return out, err
}

// LiveActivity is GET /activity/live: what every configured backup set is
// doing right now, plus the tail of events behind it.
//
// A different feed from ListActivity above and deliberately not a
// variation on it. That one reads the durable, append-only transition log
// and survives a restart; this one is a bounded in-memory tail of the
// SERVING PROCESS's own event stream, so it exists only where that process
// does. A caller with no route to it has nothing to read, which is why
// `retnd activity --follow` refuses rather than falling back to
// the journal: the two feeds answer different questions and quietly
// swapping one for the other would be this repository's own recurring
// defect, two surfaces telling an operator different things.
//
// since is the highest sequence the caller has already seen, and zero
// means "whatever is still held". It travels in the query rather than a
// body because this is a GET, and it is what keeps polling cheap.
//
// The response's Epoch names the process that answered. A caller MUST drop
// its cursor and everything it is holding when that changes, or after a
// restart it goes on showing a dead process's log with a cursor the new
// one cannot honour (#573).
//
// scope is the half of the set/deployment split that backupSetID cannot
// express, because naming no set already means "every set" (#593). The
// contract takes exactly one value, "deployment", and narrows the reading
// to the log that belongs to no single backup set: the reading a terminal
// following the deployment's own log wants, and the only reading a fresh
// install with nothing configured has. Sent together with a backupSetID
// the narrower question wins and the answer is about that set alone, so
// the two are never a contradiction the engine has to refuse. Empty means
// the whole reading.
func (c *Client) LiveActivity(ctx context.Context, backupSetID, scope string, since int64, limit int) (apicontract.LiveActivityResponse, error) {
	query := url.Values{}
	if backupSetID != "" {
		query.Set("backup_set", backupSetID)
	}
	if scope != "" {
		query.Set("scope", scope)
	}
	if since > 0 {
		query.Set("since", strconv.FormatInt(since, 10))
	}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if len(query) == 0 {
		query = nil
	}
	var out apicontract.LiveActivityResponse
	err := c.callQuery(ctx, "getLiveActivity", nil, query, nil, &out)
	return out, err
}

// GetBackupSetEditHold is GET /backup-sets/{source}/{set}/edit-hold: what
// entering edit mode for this set would interrupt, and whether a hold is
// already in force.
//
// Two arguments rather than a composite id, for GetBackupSet's reason: the
// contract routes source and set as separate path parameters, and an id
// pasted whole would be escaped into one unroutable segment.
func (c *Client) GetBackupSetEditHold(ctx context.Context, source, set string) (apicontract.BackupSetEditHoldState, error) {
	var out apicontract.BackupSetEditHoldState
	err := c.call(ctx, "getBackupSetEditHold", []string{source, set}, nil, &out)
	return out, err
}

// ReleaseBackupSetEditHold is POST
// /backup-sets/{source}/{set}/edit-hold/release: give the lease back, so
// the scheduler may run this set again without waiting for the hold to
// lapse. With a token it gives back that holder alone and leaves any other
// holder of the set in force; with "" it gives back every hold (#1606).
func (c *Client) ReleaseBackupSetEditHold(ctx context.Context, source, set, token string) error {
	var body any
	if token != "" {
		body = apicontract.BackupSetEditHoldRequest{Token: token}
	}
	return c.call(ctx, "releaseBackupSetEditHold", []string{source, set}, body, nil)
}

// RenewBackupSetEditHold is the take route with a holder token in the
// body (#1606): it extends that holder's lease and nothing else, and the
// engine refuses it with EDIT_HOLD_GONE once that holder was released or
// lapsed, rather than taking the set again.
func (c *Client) RenewBackupSetEditHold(ctx context.Context, source, set, token string) (apicontract.BackupSetEditHold, error) {
	var out apicontract.BackupSetEditHold
	err := c.call(ctx, "takeBackupSetEditHold", []string{source, set}, apicontract.BackupSetEditHoldRequest{Token: token}, &out)
	return out, err
}

// TakeBackupSetEditHold is POST /backup-sets/{source}/{set}/edit-hold:
// take a new lease that stops a cycle running against this set while it
// is edited, and learn its holder token and what taking it interrupted.
//
// It was deliberately absent until #1253, on the reasoning that a CLI
// edit is one `backup-set patch` with no session to protect. A scripted
// edit of several steps is a session, and `backup-set edit-hold --take`
// is its caller.
func (c *Client) TakeBackupSetEditHold(ctx context.Context, source, set string) (apicontract.BackupSetEditHold, error) {
	var out apicontract.BackupSetEditHold
	err := c.call(ctx, "takeBackupSetEditHold", []string{source, set}, nil, &out)
	return out, err
}

// CancelAssuranceOperation is POST /assurance/operations/{op}/cancel: tell a
// running scrub or recovery test to stop. The operation runs in the engine's
// own memory, so this is the only way a terminal can reach it.
func (c *Client) CancelAssuranceOperation(ctx context.Context, operationID string) (apicontract.AssuranceOperationCancelled, error) {
	var out apicontract.AssuranceOperationCancelled
	err := c.call(ctx, "cancelAssuranceOperation", []string{operationID}, nil, &out)
	return out, err
}

// GetAssuranceOperation is GET /assurance/operations/{op}: one scrub or
// recovery test read back by its id, from the durable activity record (#1200).
func (c *Client) GetAssuranceOperation(ctx context.Context, operationID string) (apicontract.AssuranceOperationRecord, error) {
	var out apicontract.AssuranceOperationRecord
	err := c.call(ctx, "getAssuranceOperation", []string{operationID}, nil, &out)
	return out, err
}

// ListOperations is GET /operations: every operation the engine holds,
// newest first. The API takes no filter, so a caller narrows the answer itself.
func (c *Client) ListOperations(ctx context.Context) (apicontract.ListOperationsResponse, error) {
	var out apicontract.ListOperationsResponse
	err := c.call(ctx, "listOperations", nil, nil, &out)
	return out, err
}

// GetOperation is GET /operations/{id}.
func (c *Client) GetOperation(ctx context.Context, id string) (apicontract.Operation, error) {
	var out apicontract.Operation
	err := c.call(ctx, "getOperation", []string{id}, nil, &out)
	return out, err
}

// SubmitOperation is POST /operations: ask the engine to start durable work,
// which `operation run` uses for run_cycle and run_backup_set (#1250). The
// route requires an Idempotency-Key, so a submission without one is refused
// here, before sign-in, rather than sent for the engine to answer with a 400
// an operator cannot act on. The caller mints the key: this package cannot
// know whether a second call is the same submission retried or a new one.
func (c *Client) SubmitOperation(ctx context.Context, idempotencyKey string, req apicontract.SubmitOperationRequest) (apicontract.Operation, error) {
	if idempotencyKey == "" {
		return apicontract.Operation{}, &ContractViolation{
			Operation: "submitOperation",
			Method:    "POST",
			Reason:    "the contract requires an Idempotency-Key on this operation and none was given",
		}
	}
	var out apicontract.Operation
	err := c.call(withIdempotencyKey(ctx, idempotencyKey), "submitOperation", nil, req, &out)
	return out, err
}

// EPIC L's four routed workflow operations (#813), and the reason they
// are four rather than eighteen.
//
// This file's rule is that a method exists because a command drives it,
// and for the workflow surface the line between what a terminal can
// answer on its own and what only a serving engine can is sharp. A CLI
// process opens the configuration and the journal, so it answers the
// configuration reads, the run reads and `validate workflow` in its own
// process, and its configuration WRITES go through the same
// *BackupService door every other configuration write does. Those
// therefore have no wrapper here, deliberately, and adding one would be
// a claim that this client works against a route nothing calls.
//
// These four are the ones that structurally cannot be answered anywhere
// but in the process that holds the workflow engine. core/service reports
// ErrWorkflowsNotWired for every one of them when there is no engine, and
// a CLI process never builds one: the step-log tail needs the engine's
// broker to wait on, the recovery holds are the engine's own set, and a
// resume or an acknowledgement is a state transition the engine owns. So
// beside a serving engine these have to travel over HTTP, which is what
// this client is for.

// WorkflowStepLogs is GET /workflow-runs/{run}/steps/{step}/logs: one
// page of one step's captured output, from a cursor.
//
// The cursor is the CALLER's, which is the whole protocol: `after` is the
// last sequence this caller PROCESSED, and the page's own cursor is what
// to send next time. That makes resume after a dropped connection the
// ordinary read rather than a special case, and it makes every page a
// separately authenticated request -- so a session that has expired is
// refused on the next page instead of a stream outliving its
// authorization.
//
// waitSeconds asks the engine to hold the request briefly for output
// newer than the cursor, which is what keeps a follow of a quiet hook
// from being a poll loop choosing between latency and load. It is
// BOUNDED: the engine clamps it to its own ceiling, so a caller asking
// for an hour gets an answer in seconds. Zero never waits.
//
// after is uint64 because the sequence is: it is run-monotonic, never
// negative and never zero for a real record, so a signed cursor would
// have a range of values that cannot name a position.
func (c *Client) WorkflowStepLogs(ctx context.Context, runID, stepID string, after uint64, limit, waitSeconds int) (apicontract.WorkflowStepLogPage, error) {
	query := url.Values{}
	if after > 0 {
		query.Set("after", strconv.FormatUint(after, 10))
	}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if waitSeconds > 0 {
		query.Set("wait", strconv.Itoa(waitSeconds))
	}
	if len(query) == 0 {
		// No query at all rather than three empty parameters, matching
		// ListActivity's own handling: the route reads an absent value as
		// its own default, and sending "after=0" would be naming a
		// position rather than declining to.
		query = nil
	}

	var out apicontract.WorkflowStepLogPage
	err := c.callQuery(ctx, "getWorkflowStepLogs", []string{runID, stepID}, query, nil, &out)
	return out, err
}

// WorkflowRecovery is GET /workflow-recovery: every run whose cleanup
// this deployment could not finish, and which is therefore holding its
// backup set.
//
// It asks the ENGINE rather than reading the journal for rows that look
// blocking, because the holds are what the next run will actually be
// refused against, and a second derivation of "is this set blocked" would
// be a second answer that can disagree with the one the scheduler acts
// on.
func (c *Client) WorkflowRecovery(ctx context.Context) (apicontract.WorkflowRecoveryResponse, error) {
	var out apicontract.WorkflowRecoveryResponse
	err := c.call(ctx, "listWorkflowRecovery", nil, nil, &out)
	return out, err
}

// ResumeWorkflowCleanup is POST
// /workflow-recovery/{run}/resume-cleanup: run the "after" hooks an
// interrupted run still owes, out of that run's own captured bytes.
//
// It answers with the run as the journal holds it AFTERWARDS, which is
// what a caller has to print: a resume that left the run still blocked
// has to say so from the row the next backup will be refused against,
// rather than from this call's own idea of how it went.
func (c *Client) ResumeWorkflowCleanup(ctx context.Context, runID string) (apicontract.WorkflowRun, error) {
	var out apicontract.WorkflowRun
	err := c.call(ctx, "resumeWorkflowCleanup", []string{runID}, nil, &out)
	return out, err
}

// AcknowledgeWorkflowRecovery is POST
// /workflow-recovery/{run}/acknowledge: record that a person dealt with
// an interrupted run by hand, and unblock its backup set.
//
// The request carries a reason and nothing else. The ACTOR is the
// engine's answer rather than this caller's claim -- it comes from the
// authenticated session on the far side -- which is what makes the record
// worth having six months later.
func (c *Client) AcknowledgeWorkflowRecovery(ctx context.Context, runID string, req apicontract.WorkflowAcknowledgementRequest) error {
	return c.call(ctx, "acknowledgeWorkflowRecovery", []string{runID}, req, nil)
}

// The administrator's own account (issue #1155). All of these are /auth
// operations, served by apps/common/auth/local on the engine's behalf, and
// every one that carries a secret takes it as an argument, uses it for the
// one request and keeps nothing: this package logs no body.

// RotatePassword is POST /auth/password. It needs a session AND the current
// password in the body, because holding a cookie is not enough to change
// the credential that minted it.
func (c *Client) RotatePassword(ctx context.Context, req apicontract.RotatePasswordRequest) error {
	return c.call(ctx, "rotatePassword", nil, req, nil)
}

// GetRecoverySettings is GET /auth/recovery: the recovery address, the two
// proofs about it and the SMTP endpoint without its password.
func (c *Client) GetRecoverySettings(ctx context.Context) (apicontract.RecoverySettingsResponse, error) {
	var out apicontract.RecoverySettingsResponse
	err := c.call(ctx, "getRecoverySettings", nil, nil, &out)
	return out, err
}

// UpdateRecoverySettings is PATCH /auth/recovery. The engine proves a changed
// address or endpoint by sending a message over it before it keeps the
// change, so a refusal here can be a mail server that said no.
func (c *Client) UpdateRecoverySettings(ctx context.Context, req apicontract.RecoverySettingsUpdate) (apicontract.RecoverySettingsResponse, error) {
	var out apicontract.RecoverySettingsResponse
	err := c.call(ctx, "updateRecoverySettings", nil, req, &out)
	return out, err
}

// SendRecoveryTestEmail is POST /auth/recovery/test.
func (c *Client) SendRecoveryTestEmail(ctx context.Context) error {
	return c.call(ctx, "sendRecoveryTestEmail", nil, nil, nil)
}

// VerifyRecoveryEmail is POST /auth/verify-email: redeem the token out of
// the emailed link.
//
// The operation is declared unauthenticated, because the browser opens the
// link in a window that may hold no session, and call() therefore signs in
// for nothing. This client has credentials and the double-submit cookie
// only arrives with a response, so it establishes the session first: the
// sign-in is what seeds the cookie the request has to echo.
func (c *Client) VerifyRecoveryEmail(ctx context.Context, req apicontract.VerifyEmailRequest) error {
	if _, err := c.ensureSession(ctx); err != nil {
		return err
	}
	return c.call(ctx, "verifyRecoveryEmail", nil, req, nil)
}

// ResendRecoveryEmailVerification is POST /auth/verify-email/resend.
func (c *Client) ResendRecoveryEmailVerification(ctx context.Context) error {
	return c.call(ctx, "resendRecoveryEmailVerification", nil, nil, nil)
}

// The three account acts a browser performs with no session (#1253).
//
// Each is declared unauthenticated and CSRF-required, so none goes through
// call(): there is no account to sign in as before enrollment, and the
// reset flow exists precisely because the password is not known. The
// cookie the double-submit check wants is seeded with one read first
// (seedCSRF), and the request goes out through do() as a stranger.

// Enroll is POST /auth/enroll: the first administrator, authorised by the
// single-use bootstrap token out of the enrollment link. The token is used
// for this one request and kept nowhere.
//
// The engine opens a session for the account it just made, the way the
// enrollment page is signed in afterwards, and this client does not
// remember it: the caller has no credentials for it, and a session this
// process holds without being able to re-establish it is the belief
// ensureSession exists to avoid.
func (c *Client) Enroll(ctx context.Context, req apicontract.EnrollRequest, bootstrapToken string) error {
	if err := c.seedCSRF(ctx); err != nil {
		return err
	}
	ep, err := endpoint("enrollAdministrator")
	if err != nil {
		return err
	}
	return c.do(withBootstrapToken(ctx, bootstrapToken), ep, nil, nil, req, nil)
}

// RequestPasswordReset is POST /auth/forgot-password. It answers 204 for
// every username by design, so a nil error says the engine took the
// request and nothing about whether a message was sent.
func (c *Client) RequestPasswordReset(ctx context.Context, req apicontract.ForgotPasswordRequest) error {
	if err := c.seedCSRF(ctx); err != nil {
		return err
	}
	ep, err := endpoint("requestPasswordReset")
	if err != nil {
		return err
	}
	return c.do(ctx, ep, nil, nil, req, nil)
}

// ResetPassword is POST /auth/reset-password: the token out of the emailed
// link and the password to set. Redeeming it revokes every session and
// opens none, so whatever this client believed about a session is dropped.
func (c *Client) ResetPassword(ctx context.Context, req apicontract.ResetPasswordRequest) error {
	if err := c.seedCSRF(ctx); err != nil {
		return err
	}
	ep, err := endpoint("resetPassword")
	if err != nil {
		return err
	}
	err = c.do(ctx, ep, nil, nil, req, nil)
	if err == nil {
		c.remember(false)
	}
	return err
}

// The SSH key store (issue #1153). The store belongs to the process serving
// the deployment, which is why a terminal reaches it through here.

// ListSSHKeys is GET /ssh-keys: every key in the engine's own store, as the
// public half only.
func (c *Client) ListSSHKeys(ctx context.Context) (apicontract.ListSSHKeysResponse, error) {
	var out apicontract.ListSSHKeysResponse
	err := c.call(ctx, "listSSHKeys", nil, nil, &out)
	return out, err
}

// ListSSHKeyCandidates is GET /ssh/key-candidates: the keys the engine can
// see on its own machine, and every place it looked.
func (c *Client) ListSSHKeyCandidates(ctx context.Context) (apicontract.ListSSHKeyCandidatesResponse, error) {
	var out apicontract.ListSSHKeyCandidatesResponse
	err := c.call(ctx, "listSSHKeyCandidates", nil, nil, &out)
	return out, err
}

// ImportSSHKeyFromCandidate is POST /ssh-keys/from-candidate: an opaque
// handle and no key material at all.
func (c *Client) ImportSSHKeyFromCandidate(ctx context.Context, req apicontract.ImportSSHKeyFromCandidateRequest) (apicontract.ImportSSHKeyResponse, error) {
	var out apicontract.ImportSSHKeyResponse
	err := c.call(ctx, "importSSHKeyFromCandidate", nil, req, &out)
	return out, err
}

// Custom recovery-test validators (#1203). The writes have to reach the
// engine that would otherwise never read the change; the reads are here for
// the same reason from the other side: a list or a script read from this
// host's own files, beside a serving engine, is a list of a deployment that
// process may not be serving.

// ListCustomValidators is GET /assurance/validators. Empty arguments send no
// query, which is the unfiltered list.
func (c *Client) ListCustomValidators(ctx context.Context, backupSet, artifact string) (apicontract.ListCustomValidatorsResponse, error) {
	query := url.Values{}
	if backupSet != "" {
		query.Set("backup_set", backupSet)
	}
	if artifact != "" {
		query.Set("artifact", artifact)
	}
	if len(query) == 0 {
		query = nil
	}
	var out apicontract.ListCustomValidatorsResponse
	err := c.callQuery(ctx, "listCustomValidators", nil, query, nil, &out)
	return out, err
}

// CustomValidatorScript is GET /assurance/validators/{name}/script.
func (c *Client) CustomValidatorScript(ctx context.Context, name string) (apicontract.ValidatorScriptResponse, error) {
	var out apicontract.ValidatorScriptResponse
	err := c.call(ctx, "getCustomValidatorScript", []string{name}, nil, &out)
	return out, err
}

// CustomValidatorPatterns is GET /assurance/validator-patterns.
func (c *Client) CustomValidatorPatterns(ctx context.Context, backupSet string) (apicontract.CustomValidatorPatternsResponse, error) {
	var query url.Values
	if backupSet != "" {
		query = url.Values{"backup_set": []string{backupSet}}
	}
	var out apicontract.CustomValidatorPatternsResponse
	err := c.callQuery(ctx, "listCustomValidatorPatterns", nil, query, nil, &out)
	return out, err
}

// PreviewCustomValidator is POST /assurance/validator-preview. It writes
// nothing and asks no password, so it is not in stepUpOperations.
func (c *Client) PreviewCustomValidator(ctx context.Context, req apicontract.PreviewCustomValidatorRequest) (apicontract.CustomValidatorPreview, error) {
	var out apicontract.CustomValidatorPreview
	err := c.call(ctx, "previewCustomValidator", nil, req, &out)
	return out, err
}

// CreateCustomValidator is POST /assurance/validators. It answers the
// password step-up with this client's own password (stepUpOperations).
func (c *Client) CreateCustomValidator(ctx context.Context, req apicontract.CreateCustomValidatorRequest) (apicontract.CustomValidator, error) {
	var out apicontract.CustomValidator
	err := c.call(ctx, "createCustomValidator", nil, req, &out)
	return out, err
}

// UpdateCustomValidator is PUT /assurance/validators/{name}.
func (c *Client) UpdateCustomValidator(ctx context.Context, name string, req apicontract.UpdateCustomValidatorRequest) (apicontract.CustomValidator, error) {
	var out apicontract.CustomValidator
	err := c.call(ctx, "updateCustomValidator", []string{name}, req, &out)
	return out, err
}

// RemoveCustomValidator is DELETE /assurance/validators/{name}.
func (c *Client) RemoveCustomValidator(ctx context.Context, name string) (apicontract.CustomValidator, error) {
	var out apicontract.CustomValidator
	err := c.call(ctx, "removeCustomValidator", []string{name}, nil, &out)
	return out, err
}

// Retained-copy encryption (#993). The writes reach the engine that holds the
// configuration and the key directory; the reads are here for the same reason
// from the other side. Nothing returned here carries key material except
// ExportRecoveryBundle, which is the one explicit carrier.

// GetEncryptionPolicy is GET /encryption/policy.
func (c *Client) GetEncryptionPolicy(ctx context.Context) (apicontract.EncryptionPolicy, error) {
	var out apicontract.EncryptionPolicy
	err := c.call(ctx, "getEncryptionPolicy", nil, nil, &out)
	return out, err
}

// PatchEncryptionPolicy is PATCH /encryption/policy.
func (c *Client) PatchEncryptionPolicy(ctx context.Context, req apicontract.EncryptionPolicyPatch) (apicontract.EncryptionPolicy, error) {
	var out apicontract.EncryptionPolicy
	err := c.call(ctx, "patchEncryptionPolicy", nil, req, &out)
	return out, err
}

// ResetEncryptionPolicy is POST /encryption/policy/reset.
func (c *Client) ResetEncryptionPolicy(ctx context.Context, req apicontract.EncryptionPolicyReset) (apicontract.EncryptionPolicy, error) {
	var out apicontract.EncryptionPolicy
	err := c.call(ctx, "resetEncryptionPolicy", nil, req, &out)
	return out, err
}

// SetBackupSetEncryption is PUT /backup-sets/{source}/{set}/encryption.
func (c *Client) SetBackupSetEncryption(ctx context.Context, source, set string, req apicontract.EncryptionOverride) (apicontract.EncryptionSetPolicy, error) {
	var out apicontract.EncryptionSetPolicy
	err := c.call(ctx, "setBackupSetEncryption", []string{source, set}, req, &out)
	return out, err
}

// ClearBackupSetEncryption is DELETE /backup-sets/{source}/{set}/encryption.
func (c *Client) ClearBackupSetEncryption(ctx context.Context, source, set string) (apicontract.EncryptionSetPolicy, error) {
	var out apicontract.EncryptionSetPolicy
	err := c.call(ctx, "clearBackupSetEncryption", []string{source, set}, nil, &out)
	return out, err
}

// MintAgentToken is POST /agent/tokens. The answer carries the token itself,
// once; nothing afterwards returns it.
func (c *Client) MintAgentToken(ctx context.Context, req apicontract.MintAgentTokenRequest) (apicontract.MintedAgentToken, error) {
	var out apicontract.MintedAgentToken
	err := c.call(ctx, "mintAgentToken", nil, req, &out)
	return out, err
}

// ListAgentTokens is GET /agent/tokens.
func (c *Client) ListAgentTokens(ctx context.Context) (apicontract.ListAgentTokensResponse, error) {
	var out apicontract.ListAgentTokensResponse
	err := c.call(ctx, "listAgentTokens", nil, nil, &out)
	return out, err
}

// RevokeAgentToken is POST /agent/tokens/{id}/revoke.
func (c *Client) RevokeAgentToken(ctx context.Context, id string) (apicontract.AgentToken, error) {
	var out apicontract.AgentToken
	err := c.call(ctx, "revokeAgentToken", []string{id}, nil, &out)
	return out, err
}

// ListAgentAudit is GET /agent/audit: a page of the agent audit trail, newest
// first. before is a next_cursor an earlier answer named; empty arguments send
// nothing, so a filter that was not asked for is not sent as an empty one.
func (c *Client) ListAgentAudit(ctx context.Context, tokenID, since, before string, limit int) (apicontract.ListAgentAuditResponse, error) {
	query := url.Values{}
	for k, v := range map[string]string{"token": tokenID, "since": since, "before": before} {
		if v != "" {
			query.Set(k, v)
		}
	}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if len(query) == 0 {
		query = nil
	}
	var out apicontract.ListAgentAuditResponse
	err := c.callQuery(ctx, "listAgentAudit", nil, query, nil, &out)
	return out, err
}

// ListAgentConfirmations is GET /agent/confirmations.
func (c *Client) ListAgentConfirmations(ctx context.Context) (apicontract.ListAgentConfirmationsResponse, error) {
	var out apicontract.ListAgentConfirmationsResponse
	err := c.call(ctx, "listAgentConfirmations", nil, nil, &out)
	return out, err
}

// GetAgentConfirmation is GET /agent/confirmations/{id}.
func (c *Client) GetAgentConfirmation(ctx context.Context, id string) (apicontract.AgentConfirmation, error) {
	var out apicontract.AgentConfirmation
	err := c.call(ctx, "getAgentConfirmation", []string{id}, nil, &out)
	return out, err
}

// ApproveAgentConfirmation is POST /agent/confirmations/{id}/approve. It sends
// no body, because the request that runs is the one that was recorded, and the
// password step-up goes in its header (stepUpOperations).
func (c *Client) ApproveAgentConfirmation(ctx context.Context, id string) (apicontract.AgentConfirmation, error) {
	var out apicontract.AgentConfirmation
	err := c.call(ctx, "approveAgentConfirmation", []string{id}, nil, &out)
	return out, err
}

// DenyAgentConfirmation is POST /agent/confirmations/{id}/deny.
func (c *Client) DenyAgentConfirmation(ctx context.Context, id string) (apicontract.AgentConfirmation, error) {
	var out apicontract.AgentConfirmation
	err := c.call(ctx, "denyAgentConfirmation", []string{id}, nil, &out)
	return out, err
}

// ListEncryptionKeys is GET /encryption/keys.
func (c *Client) ListEncryptionKeys(ctx context.Context) (apicontract.ListEncryptionKeysResponse, error) {
	var out apicontract.ListEncryptionKeysResponse
	err := c.call(ctx, "listEncryptionKeys", nil, nil, &out)
	return out, err
}

// suiteQuery is the ?suite= a key create or rotate carries, or nil when no
// suite is named, so the request is the one it was before EPIC T.
func suiteQuery(suite string) url.Values {
	if suite == "" {
		return nil
	}
	return url.Values{"suite": {suite}}
}

// CreateEncryptionKey is POST /encryption/keys[?suite=].
func (c *Client) CreateEncryptionKey(ctx context.Context, suite string) (apicontract.EncryptionKeyStatus, error) {
	var out apicontract.EncryptionKeyStatus
	err := c.callQuery(ctx, "createEncryptionKey", nil, suiteQuery(suite), nil, &out)
	return out, err
}

// RotateEncryptionKey is POST /encryption/keys/rotate[?suite=].
func (c *Client) RotateEncryptionKey(ctx context.Context, suite string) (apicontract.EncryptionKeyStatus, error) {
	var out apicontract.EncryptionKeyStatus
	err := c.callQuery(ctx, "rotateEncryptionKey", nil, suiteQuery(suite), nil, &out)
	return out, err
}

// ListEncryptionSuites is GET /encryption/suites.
func (c *Client) ListEncryptionSuites(ctx context.Context) (apicontract.ListEncryptionSuitesResponse, error) {
	var out apicontract.ListEncryptionSuitesResponse
	err := c.call(ctx, "listEncryptionSuites", nil, nil, &out)
	return out, err
}

// RetireEncryptionKey is POST /encryption/keys/{id}/retire.
func (c *Client) RetireEncryptionKey(ctx context.Context, id string) (apicontract.EncryptionKeyStatus, error) {
	var out apicontract.EncryptionKeyStatus
	err := c.call(ctx, "retireEncryptionKey", []string{id}, nil, &out)
	return out, err
}

func (c *Client) SupersedeEncryptionKey(ctx context.Context, id string) (apicontract.EncryptionKeyStatus, error) {
	var out apicontract.EncryptionKeyStatus
	err := c.call(ctx, "supersedeEncryptionKey", []string{id}, nil, &out)
	return out, err
}

// ExportRecoveryBundle is POST /encryption/keys/{id}/export. The answer is
// the one object in the contract that carries key material; the caller writes
// it to a file and nowhere else. It answers the password step-up with this
// client's own password (stepUpOperations).
func (c *Client) ExportRecoveryBundle(ctx context.Context, id string) (apicontract.RecoveryBundle, error) {
	var out apicontract.RecoveryBundle
	err := c.call(ctx, "exportRecoveryBundle", []string{id}, nil, &out)
	return out, err
}

// ConfirmRecoveryBundle is POST /encryption/keys/{id}/confirm.
func (c *Client) ConfirmRecoveryBundle(ctx context.Context, id string, req apicontract.ConfirmRecoveryBundleRequest) (apicontract.EncryptionKeyStatus, error) {
	var out apicontract.EncryptionKeyStatus
	err := c.call(ctx, "confirmRecoveryBundle", []string{id}, req, &out)
	return out, err
}

// TestEncryptionProvider is POST /encryption/providers/test.
func (c *Client) TestEncryptionProvider(ctx context.Context, req apicontract.EncryptionProviderTestRequest) (apicontract.EncryptionProviderProbe, error) {
	var out apicontract.EncryptionProviderProbe
	err := c.call(ctx, "testEncryptionProvider", nil, req, &out)
	return out, err
}

// ListEncryptionCopies is GET /encryption/copies?artifact=.
func (c *Client) ListEncryptionCopies(ctx context.Context, artifact string) (apicontract.ListEncryptionCopiesResponse, error) {
	var out apicontract.ListEncryptionCopiesResponse
	err := c.callQuery(ctx, "listEncryptionCopies", nil, url.Values{"artifact": {artifact}}, nil, &out)
	return out, err
}

// StartDecryptVerify is POST /encryption/verify.
func (c *Client) StartDecryptVerify(ctx context.Context, req apicontract.StartDecryptVerifyRequest) (apicontract.ScrubStarted, error) {
	var out apicontract.ScrubStarted
	err := c.call(ctx, "startDecryptVerify", nil, req, &out)
	return out, err
}

// PlanEncryptExisting is GET /encryption/encrypt-existing, the dry run of
// encrypting a set's existing plaintext copies. artifact may be empty.
func (c *Client) PlanEncryptExisting(ctx context.Context, set, artifact, destination string) (apicontract.EncryptExistingPlan, error) {
	q := url.Values{"set": {set}, "destination": {destination}}
	if artifact != "" {
		q.Set("artifact", artifact)
	}
	var out apicontract.EncryptExistingPlan
	err := c.callQuery(ctx, "planEncryptExisting", nil, q, nil, &out)
	return out, err
}

// StartEncryptExisting is POST /encryption/encrypt-existing.
func (c *Client) StartEncryptExisting(ctx context.Context, req apicontract.StartEncryptExistingRequest) (apicontract.ScrubStarted, error) {
	var out apicontract.ScrubStarted
	err := c.call(ctx, "startEncryptExisting", nil, req, &out)
	return out, err
}

// PlanReencrypt is GET /encryption/reencrypt, the dry run of re-encrypting
// the selected copies under the active suite and key. Exactly one of the
// request's selectors is set; the destination may be empty.
func (c *Client) PlanReencrypt(ctx context.Context, req apicontract.StartReencryptRequest) (apicontract.ReencryptPlan, error) {
	q := url.Values{}
	if req.SuiteID != "" {
		q.Set("suite", req.SuiteID)
	}
	if req.KeyID != "" {
		q.Set("key", req.KeyID)
	}
	if req.Deprecated {
		q.Set("deprecated", "true")
	}
	if req.DestinationMedium != "" {
		q.Set("destination", req.DestinationMedium)
	}
	if req.FromLocal {
		q.Set("from_local", "true")
	}
	var out apicontract.ReencryptPlan
	err := c.callQuery(ctx, "planReencrypt", nil, q, nil, &out)
	return out, err
}

// StartReencrypt is POST /encryption/reencrypt.
func (c *Client) StartReencrypt(ctx context.Context, req apicontract.StartReencryptRequest) (apicontract.ScrubStarted, error) {
	var out apicontract.ScrubStarted
	err := c.call(ctx, "startReencrypt", nil, req, &out)
	return out, err
}
