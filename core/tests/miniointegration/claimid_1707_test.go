package miniointegration_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
	"github.com/retnd/retnd/core/internal/transport/rclone"
	"github.com/retnd/retnd/core/tests/machines"
)

type flakyProxy struct {
	*httptest.Server
	mu                sync.Mutex
	loseNextPut       bool
	refuseConditional bool
	blockPuts         bool
	putBytes          int64
	lost              int
	loseNextComplete  bool
	completes         int
	putRequests       int
}

type countingBody struct {
	io.ReadCloser
	p *flakyProxy
}

func (c countingBody) Read(b []byte) (int, error) {
	n, err := c.ReadCloser.Read(b)
	c.p.mu.Lock()
	c.p.putBytes += int64(n)
	c.p.mu.Unlock()
	return n, err
}

func newFlakyProxy(t *testing.T, target string) *flakyProxy {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	p := &flakyProxy{}
	rp := httputil.NewSingleHostReverseProxy(u)
	rp.ModifyResponse = func(resp *http.Response) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		if resp.Request.Method == http.MethodPost && resp.Request.URL.Query().Get("uploadId") != "" {
			p.completes++
			if p.loseNextComplete && resp.StatusCode/100 == 2 {
				p.loseNextComplete = false
				p.lost++
				return errors.New("the answer to the multipart completion was lost on its way back")
			}
		}
		if resp.Request.Method == http.MethodPut && p.loseNextPut && resp.StatusCode/100 == 2 {
			p.loseNextPut = false
			p.lost++
			return errors.New("the answer was lost on its way back")
		}
		return nil
	}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isObjectPut := r.Method == http.MethodPut && strings.Count(strings.Trim(r.URL.Path, "/"), "/") >= 1 && r.URL.Query().Get("uploadId") == ""
		if isObjectPut {
			p.mu.Lock()
			p.putRequests++
			block, refuse := p.blockPuts, p.refuseConditional && r.Header.Get("If-None-Match") != ""
			p.mu.Unlock()
			if block {
				_, _ = io.Copy(io.Discard, countingBody{r.Body, p})
				http.Error(w, "<Error><Code>ServiceUnavailable</Code><Message>try later</Message></Error>", http.StatusServiceUnavailable)
				return
			}
			if refuse {
				_, _ = io.Copy(io.Discard, countingBody{r.Body, p})
				w.WriteHeader(http.StatusNotImplemented)
				_, _ = w.Write([]byte("<Error><Code>NotImplemented</Code><Message>A header you provided implies functionality that is not implemented</Message></Error>"))
				return
			}
			r.Body = countingBody{r.Body, p}
		}
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *flakyProxy) bytes() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.putBytes
}

func viaProxy(m transport.Medium, p *flakyProxy) transport.Medium {
	m.Endpoint = p.URL
	return m
}

func TestALostAnswerToTheFirstUploadIsNotRefusedAsAStrangersObject_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	for _, suite := range []struct {
		name      string
		encrypted bool
	}{{"plaintext", false}, {"encrypted", true}} {
		t.Run(suite.name, func(t *testing.T) {
			proxy := newFlakyProxy(t, fixture.Endpoint)
			proxy.loseNextPut = true
			medium := viaProxy(fixture.NewBucket(t), proxy)
			content := []byte("an artifact whose first upload landed and whose answer never came back, " + suite.name)
			in := newInstallation(t, medium, t.TempDir(), "lost.dump", content, suite.encrypted, nil)

			in.cycle()
			proxy.mu.Lock()
			lost := proxy.lost
			proxy.mu.Unlock()
			if lost != 1 {
				t.Fatalf("the proxy lost %d answers, want exactly 1: this test proved nothing", lost)
			}
			for i := 0; i < 3 && len(in.moves()) > 0 && placement.Phase(in.moves()[0].Phase) != placement.Done; i++ {
				in.resume()
			}

			moves := in.moves()
			if len(moves) != 1 || placement.Phase(moves[0].Phase) != placement.Done {
				t.Fatalf("a lost answer ended the copy: %+v", moves)
			}
			got := objectDigest(t, medium, in.key())
			if !suite.encrypted && got != sha256HexOf(content) {
				t.Errorf("the object is %s, want the artifact's %s", got, sha256HexOf(content))
			}
			if suite.encrypted && got == "absent" {
				t.Error("nothing is on the medium")
			}
			assertPlacement(t, in.journal, in.artifact, medium.ID, state.PlacementActive, state.VerificationContent)
		})
	}
}

func TestARetryThatMeetsItsOwnObjectIsASuccessAndOneThatMeetsAnotherClaimIsAConflict_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	medium := fixture.NewBucket(t)
	adapter := rclone.New()
	src := filepath.Join(t.TempDir(), "artifact.bin")
	if err := os.WriteFile(src, []byte("the artifact, sent once and then sent again by a retry"), 0o600); err != nil {
		t.Fatal(err)
	}
	const key = "retnd/production/pg/a.dump"
	ctx := context.Background()
	conditional := func(claim string) error {
		_, err := adapter.UploadFromLocal(ctx, medium, src, key, transport.UploadOptions{OnlyIfAbsent: true, ClaimID: claim})
		return err
	}

	if err := conditional("claim-a"); err != nil {
		t.Fatalf("the first write: %v", err)
	}
	if err := conditional("claim-a"); err != nil {
		t.Fatalf("a retry that meets the object its own first attempt wrote must succeed: %v", err)
	}
	err := conditional("claim-b")
	if category, ok := transport.CategoryOf(err); !ok || category != transport.Conflict {
		t.Fatalf("a write that meets an object carrying another claim answered %v, want a Conflict", err)
	}
	info, err := adapter.StatObject(ctx, medium, key)
	if err != nil || info.ClaimID != "claim-a" {
		t.Fatalf("StatObject = %+v, %v, want the first claim's id still on the object", info, err)
	}
}

func TestAnEndpointThatAnswers501IsSentTheWholeBodyTwiceOnlyOnce_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	proxy := newFlakyProxy(t, fixture.Endpoint)
	proxy.refuseConditional = true
	bucket := viaProxy(fixture.NewBucket(t), proxy)
	body := func(tag string) []byte { return []byte(strings.Repeat(tag, 64*1024)) }
	size := int64(64 * 1024)

	first := newInstallation(t, bucket, t.TempDir(), "one.dump", body("a"), false, nil)
	if report := first.cycle(); report.Completed != 1 {
		t.Fatalf("the first move did not complete: %+v", report.Outcomes)
	}
	afterFirst := proxy.bytes()
	second := newInstallation(t, bucket, t.TempDir(), "two.dump", body("b"), false, nil)
	if report := second.cycle(); report.Completed != 1 {
		t.Fatalf("the second move did not complete: %+v", report.Outcomes)
	}
	secondCost := proxy.bytes() - afterFirst

	if afterFirst < 2*size {
		t.Errorf("the first upload sent %d bytes, want the body twice (%d): the header was refused after the body", afterFirst, 2*size)
	}
	if secondCost >= size+size/2 {
		t.Errorf("the second upload sent %d bytes for a %d byte object: the medium's 501 was not remembered", secondCost, size)
	}
	if got := objectDigest(t, bucket, second.key()); got != sha256HexOf(body("b")) {
		t.Errorf("the second object is %s, want %s", got, sha256HexOf(body("b")))
	}
}

func TestAClaimThatOutlivesAFailedUploadDoesNotLetAStrangerBeOverwritten_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	for _, suite := range []struct {
		name      string
		encrypted bool
	}{{"plaintext", false}, {"encrypted", true}} {
		t.Run(suite.name, func(t *testing.T) {
			proxy := newFlakyProxy(t, fixture.Endpoint)
			proxy.blockPuts = true
			bucket := fixture.NewBucket(t)
			medium := viaProxy(bucket, proxy)
			content := []byte("this installation's artifact, whose first upload never got through, " + suite.name)
			in := newInstallation(t, medium, t.TempDir(), "outlived.dump", content, suite.encrypted, nil)

			in.cycle()
			stranger := []byte("an older backup that landed on this key while the network was down")
			signedS3{t: t, f: fixture}.must("PUT", "/"+bucket.Bucket+"/"+in.key(), nil, nil, stranger)
			proxy.mu.Lock()
			proxy.blockPuts = false
			proxy.mu.Unlock()

			report := in.resume()

			if report.Completed != 0 {
				t.Fatalf("the move completed over a stranger's object: %+v", report.Outcomes)
			}
			if got := objectDigest(t, medium, in.key()); got != sha256HexOf(stranger) {
				t.Fatalf("the stranger's object was replaced: sha256 %s", got)
			}
			moves := in.moves()
			if len(moves) != 1 || placement.Phase(moves[0].Phase) != placement.Abandoned || !strings.Contains(moves[0].Error, placement.OccupiedAdvice) {
				t.Fatalf("want one ABANDONED move carrying the advice, got %+v", moves)
			}
			if in.localHash() != sha256HexOf(content) {
				t.Error("the local copy was touched")
			}
		})
	}
}

const multipartBytes = 210 << 20

func multipartContent() []byte {
	b := make([]byte, multipartBytes)
	for i := range b {
		b[i] = byte(i*7 + i>>12)
	}
	return b
}

func TestAMultipartUploadWhoseCompletionAnswerIsLostIsOursAndNotDuplicated_1707(t *testing.T) {
	if os.Getenv("RETND_TEST_MULTIPART") == "" {
		t.Skip("uploads 210 MiB to force a multipart upload; set RETND_TEST_MULTIPART=1")
	}
	fixture := machines.Start(t).Medium(t)
	proxy := newFlakyProxy(t, fixture.Endpoint)
	proxy.loseNextComplete = true
	bucket := fixture.NewBucket(t)
	medium := viaProxy(bucket, proxy)
	content := multipartContent()
	in := newInstallation(t, medium, t.TempDir(), "big.dump", content, false, nil)

	in.cycle()
	for i := 0; i < 3 && len(in.moves()) > 0 && placement.Phase(in.moves()[0].Phase) != placement.Done; i++ {
		in.resume()
	}

	proxy.mu.Lock()
	lost, completes := proxy.lost, proxy.completes
	proxy.mu.Unlock()
	if completes == 0 {
		t.Fatal("no multipart upload happened, so this proved nothing")
	}
	if lost != 1 {
		t.Fatalf("the proxy lost %d completion answers, want 1", lost)
	}
	moves := in.moves()
	if len(moves) != 1 || placement.Phase(moves[0].Phase) != placement.Done {
		t.Fatalf("a lost completion answer ended the copy: %+v", moves)
	}
	if got := objectDigest(t, bucket, in.key()); got != sha256HexOf(content) {
		t.Errorf("the object is %s, want %s", got, sha256HexOf(content))
	}
}

func TestAConditionalMultipartUploadOverAStrangersObject_1707(t *testing.T) {
	if os.Getenv("RETND_TEST_MULTIPART") == "" {
		t.Skip("uploads 210 MiB to force a multipart upload; set RETND_TEST_MULTIPART=1")
	}
	fixture := machines.Start(t).Medium(t)
	bucket := fixture.NewBucket(t)
	stranger := []byte("an older backup")
	const key = "retnd/production/pg/big.dump"
	signedS3{t: t, f: fixture}.must("PUT", "/"+bucket.Bucket+"/"+key, nil, nil, stranger)
	src := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(src, multipartContent(), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := rclone.New().UploadFromLocal(context.Background(), bucket, src, key, transport.UploadOptions{OnlyIfAbsent: true, ClaimID: "claim-m"})
	got := objectDigest(t, bucket, key)
	t.Logf("a conditional multipart upload over an existing object answered %v; the object now has sha256 %s (stranger: %s)", err, got, sha256HexOf(stranger))
	if err == nil && got != sha256HexOf(stranger) {
		t.Errorf("the stranger's object was replaced by a conditional multipart upload: this is the case the provider table must call unenforced")
	}
}
