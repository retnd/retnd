package webhost

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/retnd/retnd/core/service"
)

// Artifact recovery over HTTP (EPIC Q, #976, FR-67 and FR-68): a POST that
// mints a short-lived, single-use grant and a GET that redeems it.
//
// # Why a pair, and why not POST /operations
//
// POST /api/v1/operations is wrapped in requireCSRF and
// requireDestructiveGate, and the only gate this repository ships
// (NotYetImplementedGate) never passes. A recovery submitted there would
// be refused on every deployment this repository can build. A recovery
// reads: it deletes nothing and overwrites nothing. So the mint carries
// requireCSRF and NOT requireDestructiveGate, in the tier
// handlers_artifacts.go already uses for actions with no effect on backup
// data, and the redeem is a GET, which is why it carries neither.
//
// # Who may read
//
// There is no role on capabilities.AuthContext, so any authenticated
// caller can recover any artifact, as any authenticated caller can hold
// any backup set. The answer is audit and a bound grant, not a set of roles:
// the grant belongs to the session that minted it and the service writes a
// row for every mint and every served range.
//
// # The streaming response
//
// 200 or 206 with application/octet-stream, an attachment disposition,
// nosniff and no-store. One Range per request; several in one are refused,
// because the audit row names a range and a multipart answer has none.

// RecoveryClient is what the two recovery routes need from the backend.
// It is separate from BackupServiceClient so that a backend without
// recovery is a 501 on these two routes and not a compile error in every
// fake.
type RecoveryClient interface {
	MintRecovery(ctx context.Context, sess service.RecoverySession, req service.RecoveryRequest) (service.RecoveryGrant, error)
	RedeemRecovery(ctx context.Context, sess service.RecoverySession, token string) (service.RecoveryStream, *service.RecoveryResult, error)
}

var _ RecoveryClient = (*service.BackupService)(nil)

// recoveryWriteIdle is how long a download may go without the client
// accepting a write before the connection is cut. The server's own write
// timeout (30 seconds for a whole response) is right for JSON and wrong for
// a download, so the handler replaces it with this, rolling.
var recoveryWriteIdle = 60 * time.Second

// recoveryGrantPathPrefix is where a grant sits in a URL. Anything that logs
// a path must not log what follows it (refusal.go's routeOf).
const recoveryGrantPathPrefix = "/api/v1/recoveries/"

// maxRecoveryMintBodyBytes bounds the mint body: a copy id, a target and a
// flag, nothing that needs more than a few hundred bytes.
const maxRecoveryMintBodyBytes = 8 << 10

type recoveryTargetBody struct {
	Kind   string `json:"kind"`
	Path   string `json:"path,omitempty"`
	Medium string `json:"medium,omitempty"`
	Key    string `json:"key,omitempty"`
	// AcknowledgedDestination is, for the "source" kind (#1193), the
	// destination_id GET .../source-host returned, echoed as the yes to
	// writing onto exactly that host, account, path and folder. Requests
	// only: a response never carries it.
	AcknowledgedDestination string `json:"acknowledged_destination,omitempty"`
}

func (t recoveryTargetBody) service() service.RecoveryTarget {
	return service.RecoveryTarget{Kind: t.Kind, Path: t.Path, Medium: t.Medium, Key: t.Key, AcknowledgedDestination: t.AcknowledgedDestination}
}

type recoveryMintRequest struct {
	Copy            string             `json:"copy,omitempty"`
	AcknowledgeCost bool               `json:"acknowledged,omitempty"`
	Target          recoveryTargetBody `json:"target"`
}

// recoveryMintResponse is both answers to a mint: a grant (201) or, when
// the only copy is archive-class and the request acknowledged the cost, the
// provider restore that was started in its place (202). One shape, with the
// half that does not apply absent.
type recoveryMintResponse struct {
	ArtifactID  string                 `json:"artifact_id"`
	Copy        string                 `json:"copy"`
	Grant       string                 `json:"grant,omitempty"`
	DownloadURL string                 `json:"download_url,omitempty"`
	ExpiresAt   string                 `json:"expires_at,omitempty"`
	Target      *recoveryTargetBody    `json:"target,omitempty"`
	SizeBytes   *int64                 `json:"size_bytes,omitempty"`
	Restore     *recoveryRestoreStatus `json:"restore,omitempty"`
	// DestinationID and URL say where a source-host grant writes (#1193).
	DestinationID string `json:"destination_id,omitempty"`
	URL           string `json:"url,omitempty"`
}

type recoveryRestoreStatus struct {
	OperationID string `json:"operation_id"`
	Wait        string `json:"wait,omitempty"`
	Billing     string `json:"billing,omitempty"`
}

type recoveryResultResponse struct {
	ArtifactID string             `json:"artifact_id"`
	Copy       string             `json:"copy"`
	Target     recoveryTargetBody `json:"target"`
	Path       string             `json:"path,omitempty"`
	Key        string             `json:"key,omitempty"`
	Bytes      int64              `json:"bytes"`
	SHA256     string             `json:"sha256"`
	// For a source target (#1193).
	DestinationID string `json:"destination_id,omitempty"`
	URL           string `json:"url,omitempty"`
	Verified      string `json:"verified,omitempty"`
}

func (h *handlers) recoveryBackend(w http.ResponseWriter) (RecoveryClient, bool) {
	rc, ok := h.backend.(RecoveryClient)
	if !ok {
		writeError(w, http.StatusNotImplemented, "RECOVERY_UNAVAILABLE", "this deployment cannot recover backups")
		return nil, false
	}
	return rc, true
}

// mintRecovery is POST /api/v1/backups/{source}/{set}/{name}/recovery.
func (h *handlers) mintRecovery(w http.ResponseWriter, r *http.Request) {
	rc, ok := h.recoveryBackend(w)
	if !ok {
		return
	}
	// Decoded once: the source-host gate in front of this handler read this
	// same value (recovery_source.go).
	parsed, r := recoveryRequest[recoveryMintRequest](w, r, maxRecoveryMintBodyBytes)
	if parsed.err != nil {
		writeDecodeError(w, parsed.err, maxRecoveryMintBodyBytes)
		return
	}
	body := parsed.body

	id := artifactIDFrom(r)
	// MintRecovery writes the action-log row itself (it knows the copy and
	// the code), so the generic one is not written as well.
	markSelfAudited(r.Context())
	grant, err := rc.MintRecovery(r.Context(), recoverySessionFrom(r), service.RecoveryRequest{
		ArtifactID:      id,
		Copy:            body.Copy,
		AcknowledgeCost: body.AcknowledgeCost,
		Target:          body.Target.service(),
	})
	if err != nil {
		h.writeRecoveryError(w, r, err)
		return
	}
	if grant.Thaw != nil {
		writeJSON(w, http.StatusAccepted, recoveryMintResponse{
			ArtifactID: grant.ArtifactID, Copy: grant.Copy,
			Restore: &recoveryRestoreStatus{OperationID: grant.Thaw.OperationID, Wait: grant.Thaw.Wait, Billing: grant.Thaw.Billing},
		})
		return
	}
	writeJSON(w, http.StatusCreated, recoveryMintResponse{
		ArtifactID:  grant.ArtifactID,
		Copy:        grant.Copy,
		Grant:       grant.Token,
		DownloadURL: "/api/v1/recoveries/" + url.PathEscape(grant.Token),
		ExpiresAt:   grant.ExpiresAt.UTC().Format(time.RFC3339),
		Target:      &recoveryTargetBody{Kind: grant.Target.Kind, Path: grant.Target.Path, Medium: grant.Target.Medium, Key: grant.Target.Key},
		SizeBytes:   grant.SizeBytes,
		// Never the consent: where it writes, as the engine worked it out.
		DestinationID: grant.DestinationID,
		URL:           grant.URL,
	})
}

// redeemRecovery is GET /api/v1/recoveries/{grant}.
func (h *handlers) redeemRecovery(w http.ResponseWriter, r *http.Request) {
	rc, ok := h.recoveryBackend(w)
	if !ok {
		return
	}
	// One range per request. Checked before the grant is touched, so a
	// request the audit row could not describe does not spend anything.
	if strings.Contains(r.Header.Get("Range"), ",") {
		writeError(w, http.StatusRequestedRangeNotSatisfiable, "INVALID_REQUEST", "ask for one byte range at a time")
		return
	}

	stream, result, err := rc.RedeemRecovery(r.Context(), recoverySessionFrom(r), chi.URLParam(r, "grant"))
	if err != nil {
		h.writeRecoveryError(w, r, err)
		return
	}
	if result != nil {
		writeJSON(w, http.StatusOK, recoveryResultResponse{
			ArtifactID: result.ArtifactID, Copy: result.Copy,
			Target: recoveryTargetBody{Kind: result.Target.Kind, Path: result.Target.Path, Medium: result.Target.Medium, Key: result.Target.Key},
			Path:   result.Path, Key: result.Key, Bytes: result.Bytes, SHA256: result.SHA256,
			DestinationID: result.DestinationID, URL: result.URL, Verified: result.Verified,
		})
		return
	}
	defer stream.Close()

	hd := w.Header()
	hd.Set("Content-Type", "application/octet-stream")
	hd.Set("Content-Disposition", contentDisposition(stream.FileName()))
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "no-store")

	// A strong validator and the recorded digest, so a client can resume
	// (Range with If-Range) and can compare what it received with what the
	// journal says without another call. The ETag is the same for every
	// grant of the artifact, which is what makes a resume after a crash or
	// a new sign-in safe.
	if v, ok := stream.(service.RecoveryValidator); ok {
		if tag := v.ETag(); tag != "" {
			hd.Set("ETag", tag)
		}
		if d := reprDigest(v.SHA256()); d != "" {
			hd.Set("Repr-Digest", d)
		}
	}

	// Read and verify the first chunk this request will send BEFORE any
	// header goes out, so a copy that fails on its first chunk is an error
	// response and not a 200 followed by a broken body.
	if p, ok := stream.(service.RecoveryPrimer); ok {
		if perr := p.Prime(firstByteRequested(r.Header.Get("Range"), stream.Length())); perr != nil {
			stream.Served(0, 0, 0, perr)
			h.writeRecoveryError(w, r, service.RecoveryErrorFor(perr))
			return
		}
	}

	cw := &recoveryResponseWriter{ResponseWriter: w, status: http.StatusOK, rc: http.NewResponseController(w)}
	cw.extendDeadline()
	http.ServeContent(cw, r, "", time.Time{}, stream.Reader())
	// The next request on this connection gets the server's own deadline
	// back; a deadline left extended would outlive this download.
	_ = cw.rc.SetWriteDeadline(time.Time{})

	// A request that asks for no bytes (a conditional GET answered 304, or a
	// HEAD should the route ever answer one) has no range to account for.
	// Reported as "the whole file, nothing written" it either spends the
	// grant as a failed download or, worse, as a complete and verified one.
	// The stream's Close, deferred above, restarts the grant's idle clock and
	// that is all it needs.
	if noBodyAsked(r, cw) {
		return
	}

	size := stream.Length()
	start, end := int64(0), size-1
	if cw.status == http.StatusPartialContent {
		start, end = parseContentRange(cw.Header().Get("Content-Range"), start, end)
	}
	var serr error
	var failure error
	if f, ok := stream.(service.RecoveryFailer); ok {
		failure = f.Failure()
	}
	switch {
	case failure != nil:
		// The copy stopped being trustworthy mid-stream (a chunk did not
		// match, the copy lost bytes). That is the cause, whatever the
		// write side then saw.
		serr = failure
	case cw.err != nil:
		serr = cw.err
	case r.Context().Err() != nil:
		serr = r.Context().Err()
	case cw.status == http.StatusRequestedRangeNotSatisfiable:
		// The client asked for bytes the copy does not have. That is its
		// mistake, not the download failing, and it must not spend the
		// grant: a remote copy would be read and billed again.
		serr = service.ErrRecoveryRangeNotSatisfiable
	case cw.status >= 400:
		serr = errors.New("the range could not be served")
	case cw.status != http.StatusNotModified && cw.written != end-start+1:
		serr = io.ErrShortWrite
	}
	stream.Served(start, end, cw.written, serr)

	// A body that stopped short of the Content-Length it promised must be
	// seen by the client as cut, never as a short file that ended. The
	// connection (HTTP/1) or the stream (HTTP/2) is aborted. This is the
	// documented way for a handler to do it: ServeContent has already sent
	// the header and cannot take it back, and a clean return here would let
	// the server finish the response as if it were complete.
	if serr != nil && cw.status >= 200 && cw.status < 300 && cw.written != end-start+1 {
		panic(http.ErrAbortHandler)
	}
}

// noBodyAsked is true when the response was always going to carry no body
// and nothing went wrong writing it. A write error or a failed stream is
// never "no body asked": those still reach the service.
func noBodyAsked(r *http.Request, cw *recoveryResponseWriter) bool {
	if cw.err != nil || cw.written != 0 {
		return false
	}
	return r.Method == http.MethodHead || cw.status == http.StatusNotModified
}

// reprDigest renders the recorded SHA-256 as an RFC 9530 Repr-Digest value:
// the digest of the whole representation, which is what it means on a 206
// as well as on a 200.
func reprDigest(hexSum string) string {
	raw, err := hex.DecodeString(hexSum)
	if err != nil || len(raw) != sha256.Size {
		return ""
	}
	return "sha-256=:" + base64.StdEncoding.EncodeToString(raw) + ":"
}

// firstByteRequested is the offset the first byte of this request will be
// read from, according to its Range header, or 0 when there is none or it
// is not one the cheap parse below understands (ServeContent then decides,
// and the only cost of a wrong guess is that the priming did not help).
func firstByteRequested(rangeHeader string, size int64) int64 {
	spec, ok := strings.CutPrefix(strings.TrimSpace(rangeHeader), "bytes=")
	if !ok {
		return 0
	}
	first, _, _ := strings.Cut(spec, ",")
	a, b, ok := strings.Cut(strings.TrimSpace(first), "-")
	if !ok {
		return 0
	}
	if a == "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 || n > size {
			return 0
		}
		return size - n
	}
	n, err := strconv.ParseInt(a, 10, 64)
	if err != nil || n < 0 || n >= size {
		return 0
	}
	return n
}

// recoveryResponseWriter counts what was written and keeps the first write
// error, which is how a client that went away is told apart from one that
// received everything. http.ServeContent swallows write errors.
type recoveryResponseWriter struct {
	http.ResponseWriter
	status  int
	written int64
	err     error

	rc       *http.ResponseController
	extended time.Time
}

// extendDeadline pushes the connection's write deadline to recoveryWriteIdle
// from now, at most about once a second. The server's write timeout covers a
// whole response, which a multi-gigabyte download will not fit in; this turns
// it into a bound on how long the client may go without accepting a write,
// so a slow link finishes and a stalled one is still cut off.
func (c *recoveryResponseWriter) extendDeadline() {
	now := time.Now()
	if now.Sub(c.extended) < time.Second && !c.extended.IsZero() && recoveryWriteIdle >= 4*time.Second {
		return
	}
	c.extended = now
	_ = c.rc.SetWriteDeadline(now.Add(recoveryWriteIdle))
}

// Unwrap lets http.ResponseController reach the real writer.
func (c *recoveryResponseWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (c *recoveryResponseWriter) WriteHeader(status int) {
	c.status = status
	c.ResponseWriter.WriteHeader(status)
}

func (c *recoveryResponseWriter) Write(p []byte) (int, error) {
	c.extendDeadline()
	n, err := c.ResponseWriter.Write(p)
	c.written += int64(n)
	if err != nil && c.err == nil {
		c.err = err
	}
	return n, err
}

// parseContentRange reads "bytes a-b/n" and falls back to the given
// values when it cannot.
func parseContentRange(v string, fallbackStart, fallbackEnd int64) (int64, int64) {
	v = strings.TrimPrefix(v, "bytes ")
	span, _, _ := strings.Cut(v, "/")
	a, b, ok := strings.Cut(span, "-")
	if !ok {
		return fallbackStart, fallbackEnd
	}
	s, err1 := strconv.ParseInt(a, 10, 64)
	e, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil {
		return fallbackStart, fallbackEnd
	}
	return s, e
}

// contentDisposition builds an attachment header from an artifact's name
// without ever letting that name reach the header unescaped: an ASCII
// fallback with anything unusual replaced, and the exact name as RFC 5987
// percent-encoding.
func contentDisposition(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= 0x20 && r < 0x7f && r != '"' && r != '\\' && r != ';' && r != '%' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return `attachment; filename="` + b.String() + `"; filename*=UTF-8''` + url.PathEscape(name)
}

// recoverySessionFrom is who is asking, from the authentication the
// request already passed.
func recoverySessionFrom(r *http.Request) service.RecoverySession {
	auth := authContextFrom(r.Context())
	sess := service.RecoverySession{Actor: auth.Username}
	if auth.SessionExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, auth.SessionExpiresAt); err == nil {
			sess.Expires = t
		}
	}
	return sess
}

func (h *handlers) writeRecoveryError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, service.ErrArtifactNotFound) {
		writeError(w, http.StatusNotFound, "ARTIFACT_NOT_FOUND", "no such backup")
		return
	}
	if re, ok := service.AsRecoveryError(err); ok {
		// One literal per code, each with its own status, rather than a
		// table: the contract test that holds the registry to what the
		// handlers emit reads this package's source for exactly this
		// shape, and a test here holds the set to service.RecoveryCodes.
		switch re.Code {
		case "RECOVERY_COST_NOT_ACKNOWLEDGED":
			writeError(w, http.StatusConflict, "RECOVERY_COST_NOT_ACKNOWLEDGED", re.Message)
		case "RECOVERY_NO_COPY":
			writeError(w, http.StatusConflict, "RECOVERY_NO_COPY", re.Message)
		case "RECOVERY_COPY_NOT_FOUND":
			writeError(w, http.StatusNotFound, "RECOVERY_COPY_NOT_FOUND", re.Message)
		case "RECOVERY_NOT_READABLE":
			writeError(w, http.StatusConflict, "RECOVERY_NOT_READABLE", re.Message)
		case "RECOVERY_COPY_ENCRYPTED":
			writeError(w, http.StatusConflict, "RECOVERY_COPY_ENCRYPTED", re.Message)
		case "RECOVERY_LOCAL_COPY_CORRUPT":
			id := writeError(w, http.StatusInternalServerError, "RECOVERY_LOCAL_COPY_CORRUPT", re.Message)
			h.logRefusal(r, http.StatusInternalServerError, "RECOVERY_LOCAL_COPY_CORRUPT", id, re.Cause)
		case "RECOVERY_REMOTE_COPY_CORRUPT":
			writeError(w, http.StatusBadGateway, "RECOVERY_REMOTE_COPY_CORRUPT", re.Message)
		case "RECOVERY_NO_DIGEST":
			writeError(w, http.StatusConflict, "RECOVERY_NO_DIGEST", re.Message)
		case "RECOVERY_NO_SPACE":
			writeError(w, http.StatusInsufficientStorage, "RECOVERY_NO_SPACE", re.Message)
		case "RECOVERY_BELOW_RESERVE":
			writeError(w, http.StatusInsufficientStorage, "RECOVERY_BELOW_RESERVE", re.Message)
		case "RECOVERY_GRANT_UNKNOWN":
			writeError(w, http.StatusNotFound, "RECOVERY_GRANT_UNKNOWN", re.Message)
		case "RECOVERY_GRANT_USED":
			writeError(w, http.StatusGone, "RECOVERY_GRANT_USED", re.Message)
		case "RECOVERY_GRANT_EXPIRED":
			writeError(w, http.StatusGone, "RECOVERY_GRANT_EXPIRED", re.Message)
		case "RECOVERY_GRANT_SESSION_ENDED":
			writeError(w, http.StatusForbidden, "RECOVERY_GRANT_SESSION_ENDED", re.Message)
		case "RECOVERY_TOO_MANY_GRANTS":
			writeError(w, http.StatusTooManyRequests, "RECOVERY_TOO_MANY_GRANTS", re.Message)
		case "RECOVERY_READS_BUSY":
			w.Header().Set("Retry-After", "30")
			writeError(w, http.StatusTooManyRequests, "RECOVERY_READS_BUSY", re.Message)
		case "RECOVERY_DESTINATION_BUSY":
			w.Header().Set("Retry-After", "30")
			writeError(w, http.StatusTooManyRequests, "RECOVERY_DESTINATION_BUSY", re.Message)
		case "RECOVERY_DOWNLOADS_BUSY":
			w.Header().Set("Retry-After", "30")
			writeError(w, http.StatusTooManyRequests, "RECOVERY_DOWNLOADS_BUSY", re.Message)
		case "RECOVERY_TARGET_INVALID":
			writeError(w, http.StatusBadRequest, "RECOVERY_TARGET_INVALID", re.Message)
		case "RECOVERY_TARGET_EXISTS":
			writeError(w, http.StatusConflict, "RECOVERY_TARGET_EXISTS", re.Message)
		case "RECOVERY_SOURCE_HOST_UNAVAILABLE":
			writeError(w, http.StatusConflict, "RECOVERY_SOURCE_HOST_UNAVAILABLE", re.Message)
		case "RECOVERY_SOURCE_HOST_READ_ONLY":
			writeError(w, http.StatusConflict, "RECOVERY_SOURCE_HOST_READ_ONLY", re.Message)
		case "RECOVERY_SOURCE_HOST_NOT_ACKNOWLEDGED":
			writeError(w, http.StatusConflict, "RECOVERY_SOURCE_HOST_NOT_ACKNOWLEDGED", re.Message)
		case "RECOVERY_SOURCE_HOST_PROBE_LEFT_FILE":
			writeError(w, http.StatusConflict, "RECOVERY_SOURCE_HOST_PROBE_LEFT_FILE", re.Message)
		case "RECOVERY_SOURCE_HOST_NO_SPACE":
			writeError(w, http.StatusInsufficientStorage, "RECOVERY_SOURCE_HOST_NO_SPACE", re.Message)
		case "RECOVERY_SOURCE_HOST_UNREACHABLE":
			// Transient: the host did not answer, and trying again is the
			// right move, so it says when (#1193).
			w.Header().Set("Retry-After", strconv.Itoa(sourceHostRetryAfterSeconds))
			writeError(w, http.StatusServiceUnavailable, "RECOVERY_SOURCE_HOST_UNREACHABLE", re.Message)
		case "RECOVERY_USE_SNAPSHOT_RESTORE":
			writeError(w, http.StatusConflict, "RECOVERY_USE_SNAPSHOT_RESTORE", re.Message)
		case "RECOVERY_UNAVAILABLE":
			writeError(w, http.StatusServiceUnavailable, "RECOVERY_UNAVAILABLE", re.Message)
		case "RECOVERY_BUSY":
			writeError(w, http.StatusConflict, "RECOVERY_BUSY", re.Message)
		case "RECOVERY_INTERRUPTED":
			writeError(w, http.StatusServiceUnavailable, "RECOVERY_INTERRUPTED", re.Message)
		case "RECOVERY_FAILED":
			id := writeError(w, http.StatusInternalServerError, "RECOVERY_FAILED", re.Message)
			h.logRefusal(r, http.StatusInternalServerError, "RECOVERY_FAILED", id, re.Cause)
		default:
			id := writeError(w, http.StatusInternalServerError, "RECOVERY_FAILED", "the recovery failed")
			h.logRefusal(r, http.StatusInternalServerError, "RECOVERY_FAILED", id, re.Cause)
		}
		return
	}
	h.internalError(w, r, "INTERNAL", "the recovery failed", err)
}
