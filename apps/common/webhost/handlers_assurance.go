package webhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/retnd/retnd/core/service"
)

// EPIC Q, Q1.4 (#982): the assurance configuration and the scrub schedule.
//
// Three resources, all configuration or reads, none of them touching a
// backup datum, so the writes sit in the same CSRF-but-not-destructive tier
// as PATCH /settings and the workflow settings:
//
//	GET/PATCH        /settings/assurance
//	GET/PATCH/DELETE /backup-sets/{source}/{set}/assurance
//	GET              /assurance/due
//	POST             /backup-sets/{source}/{set}/recovery-test
//	GET              /backup-sets/{source}/{set}/recovery-test/output
//	POST             /backup-sets/{source}/{set}/scrub
//	POST             /assurance/operations/{op}/cancel
//
// The set resource is PATCH plus DELETE rather than PUT. A per-set override
// merges field by field with the deployment's (a field the set does not name
// is inherited, so a global change still reaches it), which is a patch, and
// "go back to inheriting everything" cannot be a value on a request where an
// absent field already means "leave this alone", which is the DELETE.

const maxAssuranceBodyBytes = 1 << 12 // 4 KiB

type assuranceScrubBody struct {
	CadenceSeconds            int64  `json:"cadence_seconds"`
	MaxReadRateBytesPerSecond int64  `json:"max_read_rate_bytes_per_second"`
	MaxReadRateWritten        bool   `json:"max_read_rate_written"`
	ReadBudgetPerDayBytes     int64  `json:"read_budget_per_day_bytes"`
	ReadBudgetPerDayWritten   bool   `json:"read_budget_per_day_written"`
	Strategy                  string `json:"strategy"`
}

type assuranceRecoveryTestBody struct {
	CadenceSeconds int64  `json:"cadence_seconds"`
	Mode           string `json:"mode"`
	ValidatorID    string `json:"validator_id"`
	// BuiltinCheck is structure or off, resolved (#1111).
	BuiltinCheck string `json:"builtin_check"`
	// EffectiveCheck and its reason are a backup set's answer only (#1111), like
	// ValidatorDeclared: which check a recovery test of the set would run now.
	EffectiveCheck       string `json:"effective_check,omitempty"`
	EffectiveCheckReason string `json:"effective_check_reason,omitempty"`
	// ValidatorDeclared is a backup set's answer only (#1108): the deployment's
	// own policy has no set to look in, so it stays nil there and is left out.
	ValidatorDeclared *bool `json:"validator_declared,omitempty"`
}

type assuranceHostKnobBody struct {
	Name   string `json:"name"`
	PerSet bool   `json:"per_set"`
	Reason string `json:"reason"`
	Value  string `json:"value"`
}

type assuranceSettingsResponse struct {
	Configured             bool                      `json:"configured"`
	HostKnobs              []assuranceHostKnobBody   `json:"host_knobs"`
	MaxConcurrentFullReads int64                     `json:"max_concurrent_full_reads"`
	MaxDownloadStreams     int64                     `json:"max_download_streams"`
	MaxPerDestination      int64                     `json:"max_per_destination"`
	Priority               string                    `json:"priority"`
	RecoveryTest           assuranceRecoveryTestBody `json:"recovery_test"`
	Scrub                  assuranceScrubBody        `json:"scrub"`
	StagingRoot            string                    `json:"staging_root"`
	StagingTTLSeconds      int64                     `json:"staging_ttl_seconds"`
}

type updateAssuranceSettingsRequest struct {
	Priority                   *string `json:"priority"`
	ScrubReadBudgetPerDayBytes *int64  `json:"scrub_read_budget_per_day_bytes"`
	ScrubMaxReadRateBytesPS    *int64  `json:"scrub_max_read_rate_bytes_per_second"`
	MaxConcurrentFullReads     *int64  `json:"max_concurrent_full_reads"`
	MaxPerDestination          *int64  `json:"max_per_destination"`
	RecoveryTestCadenceSeconds *int64  `json:"recovery_test_cadence_seconds"`
	RecoveryTestMode           *string `json:"recovery_test_mode"`
	RecoveryTestValidatorID    *string `json:"recovery_test_validator_id"`
	RecoveryTestBuiltinCheck   *string `json:"recovery_test_builtin_check"`
	ScrubCadenceSeconds        *int64  `json:"scrub_cadence_seconds"`
	ScrubStrategy              *string `json:"scrub_strategy"`
	StagingRoot                *string `json:"staging_root"`
	StagingTTLSeconds          *int64  `json:"staging_ttl_seconds"`
}

func (r updateAssuranceSettingsRequest) namesNothing() bool {
	return r == updateAssuranceSettingsRequest{}
}

type backupSetAssuranceResponse struct {
	BackupSetID  string                    `json:"backup_set_id"`
	IsOverride   bool                      `json:"is_override"`
	Priority     string                    `json:"priority"`
	RecoveryTest assuranceRecoveryTestBody `json:"recovery_test"`
	Scrub        assuranceScrubBody        `json:"scrub"`
}

type updateBackupSetAssuranceRequest struct {
	Priority                   *string `json:"priority"`
	RecoveryTestCadenceSeconds *int64  `json:"recovery_test_cadence_seconds"`
	RecoveryTestMode           *string `json:"recovery_test_mode"`
	RecoveryTestValidatorID    *string `json:"recovery_test_validator_id"`
	RecoveryTestBuiltinCheck   *string `json:"recovery_test_builtin_check"`
	ScrubCadenceSeconds        *int64  `json:"scrub_cadence_seconds"`
	ScrubStrategy              *string `json:"scrub_strategy"`
}

func (r updateBackupSetAssuranceRequest) namesNothing() bool {
	return r == updateBackupSetAssuranceRequest{}
}

type startRecoveryTestRequest struct {
	Acknowledged bool   `json:"acknowledged,omitempty"`
	ArtifactID   string `json:"artifact_id,omitempty"`
}

type recoveryTestStartedResponse struct {
	BackupSetID string `json:"backup_set_id"`
	Coalesced   bool   `json:"coalesced"`
	OperationID string `json:"operation_id"`
}

type scrubStartedResponse struct {
	BackupSetID string `json:"backup_set_id"`
	OperationID string `json:"operation_id"`
}

type assuranceOperationCancelledResponse struct {
	BackupSetID string `json:"backup_set_id"`
	Kind        string `json:"kind"`
	OperationID string `json:"operation_id"`
	Status      string `json:"status"`
}

// assuranceOperationResponse is one scrub or recovery test as the durable
// activity record holds it (#1200). The events are the feed's own shape, so a
// client draws them with the same code it draws the live feed with.
type assuranceOperationResponse struct {
	BackupSetID string                      `json:"backup_set_id"`
	BytesRead   int64                       `json:"bytes_read,omitempty"`
	EndedAt     string                      `json:"ended_at"`
	Events      []liveActivityEventResponse `json:"events"`
	Kind        string                      `json:"kind"`
	OperationID string                      `json:"operation_id"`
	Reason      string                      `json:"reason"`
	Stage       string                      `json:"stage"`
	StartedAt   string                      `json:"started_at"`
	State       string                      `json:"state"`
}

type recoveryTestOutputRecordBody struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type recoveryTestOutputResponse struct {
	ArtifactID  string                         `json:"artifact_id"`
	BackupSetID string                         `json:"backup_set_id"`
	Medium      string                         `json:"medium"`
	OperationID string                         `json:"operation_id"`
	Recorded    bool                           `json:"recorded"`
	RecordedAt  string                         `json:"recorded_at"`
	Records     []recoveryTestOutputRecordBody `json:"records"`
	State       string                         `json:"state"`
	Truncated   bool                           `json:"truncated"`
}

type assuranceDueItemBody struct {
	ArtifactID     string `json:"artifact_id"`
	ArtifactName   string `json:"artifact_name"`
	BackupSetID    string `json:"backup_set_id"`
	Basis          string `json:"basis"`
	CadenceSeconds int64  `json:"cadence_seconds"`
	Due            bool   `json:"due"`
	LastAssuredAt  string `json:"last_assured_at,omitempty"`
	NextDueAt      string `json:"next_due_at"`
	Overdue        bool   `json:"overdue"`
}

type assuranceDueResponse struct {
	GeneratedAt string                 `json:"generated_at"`
	Items       []assuranceDueItemBody `json:"items"`
}

func (h *handlers) getAssuranceSettings(w http.ResponseWriter, r *http.Request) {
	s, err := h.backend.AssuranceSettings(r.Context())
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to read the assurance configuration")
		return
	}
	writeJSON(w, http.StatusOK, toAssuranceSettingsBody(s))
}

func (h *handlers) updateAssuranceSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAssuranceBodyBytes)
	var body updateAssuranceSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeDecodeError(w, err, maxAssuranceBodyBytes)
		return
	}
	if body.namesNothing() {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "an assurance settings write must name at least one setting to change")
		return
	}
	req, err := toUpdateAssuranceSettingsRequest(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	s, err := h.backend.UpdateAssuranceSettings(r.Context(), req)
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to write the assurance configuration")
		return
	}
	writeJSON(w, http.StatusOK, toAssuranceSettingsBody(s))
}

func (h *handlers) getBackupSetAssurance(w http.ResponseWriter, r *http.Request) {
	s, err := h.backend.BackupSetAssurance(r.Context(), backupSetIDFromRoute(r))
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to read the backup set's assurance policy")
		return
	}
	writeJSON(w, http.StatusOK, toBackupSetAssuranceBody(s))
}

func (h *handlers) updateBackupSetAssurance(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAssuranceBodyBytes)
	var body updateBackupSetAssuranceRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeDecodeError(w, err, maxAssuranceBodyBytes)
		return
	}
	if body.namesNothing() {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "an assurance write must name at least one setting to change")
		return
	}
	cad, err := assuranceSeconds(body.ScrubCadenceSeconds, "scrub_cadence_seconds")
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	rcad, err := assuranceSeconds(body.RecoveryTestCadenceSeconds, "recovery_test_cadence_seconds")
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	s, err := h.backend.UpdateBackupSetAssurance(r.Context(), backupSetIDFromRoute(r), service.UpdateBackupSetAssuranceRequest{
		Priority:                 body.Priority,
		ScrubCadence:             cad,
		ScrubStrategy:            body.ScrubStrategy,
		RecoveryTestMode:         body.RecoveryTestMode,
		RecoveryTestCadence:      rcad,
		RecoveryTestValidatorID:  body.RecoveryTestValidatorID,
		RecoveryTestBuiltinCheck: body.RecoveryTestBuiltinCheck,
	})
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to write the backup set's assurance policy")
		return
	}
	writeJSON(w, http.StatusOK, toBackupSetAssuranceBody(s))
}

func (h *handlers) resetBackupSetAssurance(w http.ResponseWriter, r *http.Request) {
	s, err := h.backend.ResetBackupSetAssurance(r.Context(), backupSetIDFromRoute(r))
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to reset the backup set's assurance policy")
		return
	}
	writeJSON(w, http.StatusOK, toBackupSetAssuranceBody(s))
}

func (h *handlers) listAssuranceDue(w http.ResponseWriter, r *http.Request) {
	filter := service.AssuranceDueFilter{BackupSetID: r.URL.Query().Get("backup_set")}
	switch status := r.URL.Query().Get("status"); status {
	case "", "all":
	case "due":
		filter.DueOnly = true
	case "overdue":
		filter.OverdueOnly = true
	default:
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", fmt.Sprintf("status %q is not one of all, due or overdue", status))
		return
	}
	items, err := h.backend.AssuranceDue(r.Context(), filter)
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to compute the scrub schedule")
		return
	}
	out := assuranceDueResponse{GeneratedAt: time.Now().UTC().Format(time.RFC3339), Items: make([]assuranceDueItemBody, 0, len(items))}
	for _, it := range items {
		b := assuranceDueItemBody{
			ArtifactID: it.ArtifactID, ArtifactName: it.ArtifactName, BackupSetID: it.BackupSetID, Basis: it.Basis,
			CadenceSeconds: durationSeconds(it.Cadence), Due: it.Due, NextDueAt: it.NextDueAt.UTC().Format(time.RFC3339), Overdue: it.Overdue,
		}
		if !it.LastAssuredAt.IsZero() {
			b.LastAssuredAt = it.LastAssuredAt.UTC().Format(time.RFC3339)
		}
		out.Items = append(out.Items, b)
	}
	writeJSON(w, http.StatusOK, out)
}

// startRecoveryTest is the operator's way to run a recovery test now. It is a
// write in the same tier as the rest of this file (CSRF, no destructive gate):
// it reads one copy through the recovery engine and writes a claim on that
// copy, and deletes and overwrites nothing. It answers 202 at once, because
// a test reads a whole artifact and runs an operator's script, and the
// operation id in the answer is how the activity feed is followed.
func (h *handlers) startRecoveryTest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAssuranceBodyBytes)
	var body startRecoveryTestRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeDecodeError(w, err, maxAssuranceBodyBytes)
		return
	}
	started, err := h.backend.StartRecoveryTest(r.Context(), backupSetIDFromRoute(r), service.RecoveryTestOptions{
		ArtifactID: body.ArtifactID, AcknowledgeCost: body.Acknowledged, Actor: actorFromContext(r.Context()),
	})
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to start the recovery test")
		return
	}
	writeJSON(w, http.StatusAccepted, recoveryTestStartedResponse{BackupSetID: started.BackupSetID, OperationID: started.OperationID, Coalesced: started.Coalesced})
}

// startScrub is the operator's "scrub this set now". Like the recovery test it
// is CSRF and not the destructive gate: it reads the set's copies and writes
// a verdict on each, and deletes nothing. It answers 202 at once with the
// operation id POST /assurance/operations/{op}/cancel takes.
func (h *handlers) startScrub(w http.ResponseWriter, r *http.Request) {
	started, err := h.backend.StartScrub(r.Context(), backupSetIDFromRoute(r), service.ScrubOptions{Actor: actorFromContext(r.Context())})
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to start the scrub")
		return
	}
	writeJSON(w, http.StatusAccepted, scrubStartedResponse{BackupSetID: started.BackupSetID, OperationID: started.OperationID})
}

// cancelAssuranceOperation stops a running scrub or recovery test. It is not
// under /operations, which the destructive gate owns: stopping a read deletes
// nothing, so it has to work on a deployment whose gate is shut.
func (h *handlers) cancelAssuranceOperation(w http.ResponseWriter, r *http.Request) {
	got, err := h.backend.CancelAssuranceOperation(r.Context(), chi.URLParam(r, "op"))
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to cancel the operation")
		return
	}
	writeJSON(w, http.StatusAccepted, assuranceOperationCancelledResponse{
		BackupSetID: got.BackupSetID, Kind: got.Kind, OperationID: got.OperationID, Status: got.Status,
	})
}

// getAssuranceOperation reads one scrub or recovery test back by its id
// (#1200): its lines, oldest first, and what they add up to. An id with
// nothing on record (never one, or pruned past the record's retention) is
// OPERATION_NOT_FOUND, in words that say both.
func (h *handlers) getAssuranceOperation(w http.ResponseWriter, r *http.Request) {
	rec, err := h.backend.AssuranceOperation(r.Context(), chi.URLParam(r, "op"))
	if errors.Is(err, service.ErrOperationNotFound) {
		writeError(w, http.StatusNotFound, "OPERATION_NOT_FOUND", service.NotOnRecordWords())
		return
	}
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to read the operation")
		return
	}
	body := assuranceOperationResponse{
		BackupSetID: rec.BackupSetID, BytesRead: rec.BytesRead, Events: liveActivityEventsOf(rec.Events), Kind: rec.Kind,
		OperationID: rec.OperationID, Reason: rec.Reason, Stage: rec.Stage, State: rec.State,
	}
	if !rec.StartedAt.IsZero() {
		body.StartedAt = formatTime(rec.StartedAt)
	}
	if !rec.EndedAt.IsZero() {
		body.EndedAt = formatTime(rec.EndedAt)
	}
	writeJSON(w, http.StatusOK, body)
}

// getRecoveryTestOutput is what the newest recovery test of a set printed.
// The records are the runner's sanitised, bounded ones, so the body holds no
// control byte; a client shows the text as text.
func (h *handlers) getRecoveryTestOutput(w http.ResponseWriter, r *http.Request) {
	out, err := h.backend.RecoveryTestOutput(r.Context(), backupSetIDFromRoute(r))
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to read the recovery test's output")
		return
	}
	body := recoveryTestOutputResponse{
		BackupSetID: out.BackupSetID, Recorded: out.Recorded, Truncated: out.Truncated,
		Records: make([]recoveryTestOutputRecordBody, 0, len(out.Records)),
	}
	if out.Recorded {
		body.OperationID, body.ArtifactID, body.Medium, body.State = out.OperationID, out.ArtifactID, out.Medium, out.State
		body.RecordedAt = out.RecordedAt.UTC().Format(time.RFC3339)
	}
	for _, rec := range out.Records {
		body.Records = append(body.Records, recoveryTestOutputRecordBody{Kind: rec.Kind, Text: rec.Text})
	}
	writeJSON(w, http.StatusOK, body)
}

func (h *handlers) writeAssuranceError(w http.ResponseWriter, r *http.Request, err error, internal string) {
	switch {
	case errors.Is(err, service.ErrBackupSetNotFound):
		h.logRefusal(r, http.StatusNotFound, "BACKUP_SET_NOT_FOUND",
			writeError(w, http.StatusNotFound, "BACKUP_SET_NOT_FOUND", "no such backup set"), err)
	case errors.Is(err, service.ErrArtifactNotFound):
		h.logRefusal(r, http.StatusNotFound, "ARTIFACT_NOT_FOUND",
			writeError(w, http.StatusNotFound, "ARTIFACT_NOT_FOUND", "no such backup"), err)
	case errors.Is(err, service.ErrRecoveryTestRunning):
		writeError(w, http.StatusConflict, "OPERATION_ALREADY_RUNNING", "a recovery test of this backup set is already running")
	case errors.Is(err, service.ErrScrubRunning):
		writeError(w, http.StatusConflict, "OPERATION_ALREADY_RUNNING", "a scrub of this backup set is already running")
	case errors.Is(err, service.ErrOperationNotFound):
		writeError(w, http.StatusNotFound, "OPERATION_NOT_FOUND", "operation not found: no scrub or recovery test with that id is running on this engine (it may have finished)")
	case errors.Is(err, service.ErrInvalidRequest):
		// Safe to echo, on core/service's standing guarantee for this
		// sentinel: the text is built from config's own field descriptions
		// and the caller's own submitted values.
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
	case errors.Is(err, service.ErrConfigNotFileBacked):
		h.internalError(w, r, "INTERNAL", "this deployment has no configuration file to persist to", err)
	default:
		h.internalError(w, r, "INTERNAL", internal, err)
	}
}

// assuranceSeconds converts a whole-seconds request field, refusing a
// value too large to be a duration rather than letting it wrap.
func assuranceSeconds(v *int64, field string) (*time.Duration, error) {
	return checkedSecondsPointerToDurationFromInt64(v, field)
}

func toUpdateAssuranceSettingsRequest(b updateAssuranceSettingsRequest) (service.UpdateAssuranceSettingsRequest, error) {
	cad, err := assuranceSeconds(b.ScrubCadenceSeconds, "scrub_cadence_seconds")
	if err != nil {
		return service.UpdateAssuranceSettingsRequest{}, err
	}
	rcad, err := assuranceSeconds(b.RecoveryTestCadenceSeconds, "recovery_test_cadence_seconds")
	if err != nil {
		return service.UpdateAssuranceSettingsRequest{}, err
	}
	ttl, err := assuranceSeconds(b.StagingTTLSeconds, "staging_ttl_seconds")
	if err != nil {
		return service.UpdateAssuranceSettingsRequest{}, err
	}
	toInt := func(v *int64) *int {
		if v == nil {
			return nil
		}
		n := int(*v)
		return &n
	}
	return service.UpdateAssuranceSettingsRequest{
		Priority:                 b.Priority,
		ScrubReadBudgetPerDay:    b.ScrubReadBudgetPerDayBytes,
		ScrubMaxReadRate:         b.ScrubMaxReadRateBytesPS,
		ScrubCadence:             cad,
		ScrubStrategy:            b.ScrubStrategy,
		RecoveryTestMode:         b.RecoveryTestMode,
		RecoveryTestCadence:      rcad,
		RecoveryTestValidatorID:  b.RecoveryTestValidatorID,
		RecoveryTestBuiltinCheck: b.RecoveryTestBuiltinCheck,
		StagingRoot:              b.StagingRoot,
		StagingTTL:               ttl,
		MaxConcurrentFullReads:   toInt(b.MaxConcurrentFullReads),
		MaxPerDestination:        toInt(b.MaxPerDestination),
	}, nil
}

func toAssurancePolicyBodies(p service.AssurancePolicy) (assuranceScrubBody, assuranceRecoveryTestBody) {
	return assuranceScrubBody{
			CadenceSeconds: durationSeconds(p.Scrub.Cadence), Strategy: p.Scrub.Strategy,
			ReadBudgetPerDayBytes: p.Scrub.ReadBudgetPerDay, ReadBudgetPerDayWritten: p.Scrub.ReadBudgetPerDayWritten,
			MaxReadRateBytesPerSecond: p.Scrub.MaxReadRate, MaxReadRateWritten: p.Scrub.MaxReadRateWritten,
		},
		assuranceRecoveryTestBody{CadenceSeconds: durationSeconds(p.RecoveryTest.Cadence), Mode: p.RecoveryTest.Mode, ValidatorID: p.RecoveryTest.ValidatorID, BuiltinCheck: p.RecoveryTest.BuiltinCheck}
}

func toAssuranceSettingsBody(s service.AssuranceSettings) assuranceSettingsResponse {
	scrub, rt := toAssurancePolicyBodies(s.Policy)
	knobs := make([]assuranceHostKnobBody, 0, len(s.HostKnobs))
	for _, k := range s.HostKnobs {
		knobs = append(knobs, assuranceHostKnobBody{Name: k.Name, PerSet: k.PerSet, Reason: k.Reason, Value: k.Value})
	}
	return assuranceSettingsResponse{
		Configured: s.Configured, HostKnobs: knobs, Priority: s.Policy.Priority,
		MaxConcurrentFullReads: int64(s.MaxConcurrentFullReads), MaxPerDestination: int64(s.MaxPerDestination),
		MaxDownloadStreams: int64(s.MaxDownloadStreams),
		RecoveryTest:       rt, Scrub: scrub, StagingRoot: s.StagingRoot, StagingTTLSeconds: durationSeconds(s.StagingTTL),
	}
}

func toBackupSetAssuranceBody(s service.BackupSetAssurance) backupSetAssuranceResponse {
	scrub, rt := toAssurancePolicyBodies(s.Policy)
	declared := s.ValidatorDeclared
	rt.ValidatorDeclared = &declared
	rt.EffectiveCheck, rt.EffectiveCheckReason = s.EffectiveCheck, s.EffectiveCheckReason
	return backupSetAssuranceResponse{BackupSetID: s.BackupSetID, IsOverride: s.Override, Priority: s.Policy.Priority, RecoveryTest: rt, Scrub: scrub}
}

type assuranceReadByOpBody struct {
	Bytes int64  `json:"bytes"`
	Op    string `json:"op"`
}

type assuranceReadsModeBody struct {
	BytesPerDay                      int64  `json:"bytes_per_day"`
	BytesPerDayIsUpperBound          bool   `json:"bytes_per_day_is_upper_bound"`
	LongestUndetectedIsLowerBound    bool   `json:"longest_undetected_is_lower_bound"`
	LongestUndetectedSeconds         int64  `json:"longest_undetected_seconds"`
	MetadataChangeFoundWithinSeconds int64  `json:"metadata_change_found_within_seconds"`
	MostBytesPerDay                  int64  `json:"most_bytes_per_day"`
	Priority                         string `json:"priority"`
}

type assuranceReadsSetBody struct {
	BackupSetID        string `json:"backup_set_id"`
	CoverageAgeSeconds int64  `json:"coverage_age_seconds,omitempty"`
	LocalBytes         int64  `json:"local_bytes"`
	Priority           string `json:"priority"`
}

type assuranceReadsResponse struct {
	BytesToday                  []assuranceReadByOpBody  `json:"bytes_today"`
	GeneratedAt                 string                   `json:"generated_at"`
	Since                       string                   `json:"since"`
	LastFullCoverageAt          string                   `json:"last_full_coverage_at,omitempty"`
	LocalBytes                  int64                    `json:"local_bytes"`
	Modes                       []assuranceReadsModeBody `json:"modes"`
	PollIntervalSeconds         int64                    `json:"poll_interval_seconds"`
	ReadBudgetPerDayBytes       int64                    `json:"read_budget_per_day_bytes"`
	ReadBudgetRemainingBytes    int64                    `json:"read_budget_remaining_bytes,omitempty"`
	ReadRateLimitBytesPerSecond int64                    `json:"read_rate_limit_bytes_per_second"`
	ScrubCadenceSeconds         int64                    `json:"scrub_cadence_seconds"`
	Sets                        []assuranceReadsSetBody  `json:"sets"`
	budgetSpent                 bool                     `json:"-"`
}

func (r assuranceReadsResponse) MarshalJSON() ([]byte, error) {
	type plain assuranceReadsResponse
	if !r.budgetSpent {
		return json.Marshal(plain(r))
	}
	return json.Marshal(struct {
		plain
		ReadBudgetRemainingBytes int64 `json:"read_budget_remaining_bytes"`
	}{plain: plain(r)})
}

func (h *handlers) getAssuranceReads(w http.ResponseWriter, r *http.Request) {
	reads, err := h.backend.AssuranceReads(r.Context(), r.URL.Query().Get("backup_set"))
	if err != nil {
		h.writeAssuranceError(w, r, err, "failed to compute the read plan")
		return
	}
	writeJSON(w, http.StatusOK, toAssuranceReadsBody(reads))
}

func toAssuranceReadsBody(a service.AssuranceReads) assuranceReadsResponse {
	out := assuranceReadsResponse{
		GeneratedAt: a.GeneratedAt.UTC().Format(time.RFC3339), Since: a.Since.UTC().Format(time.RFC3339), LocalBytes: a.LocalBytes,
		BytesToday:                  make([]assuranceReadByOpBody, 0, len(a.BytesToday)),
		Modes:                       make([]assuranceReadsModeBody, 0, len(a.Modes)),
		Sets:                        make([]assuranceReadsSetBody, 0, len(a.Sets)),
		PollIntervalSeconds:         durationSeconds(a.PollInterval),
		ScrubCadenceSeconds:         durationSeconds(a.ScrubCadence),
		ReadBudgetPerDayBytes:       a.ReadBudgetPerDay,
		ReadRateLimitBytesPerSecond: a.ReadRateLimit,
	}
	if a.ReadBudgetRemaining != nil {
		out.ReadBudgetRemainingBytes = *a.ReadBudgetRemaining
		out.budgetSpent = *a.ReadBudgetRemaining == 0
	}
	for _, o := range a.BytesToday {
		out.BytesToday = append(out.BytesToday, assuranceReadByOpBody{Op: o.Op, Bytes: o.Bytes})
	}
	for _, s := range a.Sets {
		set := assuranceReadsSetBody{BackupSetID: s.BackupSetID, Priority: s.Priority, LocalBytes: s.LocalBytes}
		if s.CoverageAge != nil {
			set.CoverageAgeSeconds = durationSeconds(*s.CoverageAge)
		}
		out.Sets = append(out.Sets, set)
	}
	if a.LastFullCoverageAt != nil {
		out.LastFullCoverageAt = a.LastFullCoverageAt.UTC().Format(time.RFC3339)
	}
	for _, m := range a.Modes {
		out.Modes = append(out.Modes, assuranceReadsModeBody{
			Priority: m.Priority, BytesPerDay: m.BytesPerDay, BytesPerDayIsUpperBound: m.BytesPerDayIsUpperBound,
			MostBytesPerDay: m.MostBytesPerDay, LongestUndetectedSeconds: durationSeconds(m.LongestUndetected),
			LongestUndetectedIsLowerBound:    m.LongestUndetectedIsLowerBound,
			MetadataChangeFoundWithinSeconds: durationSeconds(m.MetadataChangeFoundWithin),
		})
	}
	return out
}
