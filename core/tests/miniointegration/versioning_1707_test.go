package miniointegration_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/tests/machines"
)

type signedS3 struct {
	t *testing.T
	f *machines.Medium
}

type s3Answer struct {
	status int
	header http.Header
	body   []byte
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func (c signedS3) do(method, path string, query url.Values, headers map[string]string, body []byte) s3Answer {
	c.t.Helper()
	host := strings.TrimPrefix(c.f.Endpoint, "http://")
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	day := now.Format("20060102")
	payload := sha256.Sum256(body)
	payloadHex := hex.EncodeToString(payload[:])

	all := map[string]string{"host": host, "x-amz-date": amzDate, "x-amz-content-sha256": payloadHex}
	for k, v := range headers {
		all[strings.ToLower(k)] = v
	}
	names := make([]string, 0, len(all))
	for k := range all {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonHeaders strings.Builder
	for _, k := range names {
		canonHeaders.WriteString(k + ":" + strings.TrimSpace(all[k]) + "\n")
	}
	signed := strings.Join(names, ";")

	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var canonQuery []string
	for _, k := range keys {
		canonQuery = append(canonQuery, url.QueryEscape(k)+"="+url.QueryEscape(query.Get(k)))
	}
	rawQuery := strings.Join(canonQuery, "&")
	canonical := strings.Join([]string{method, path, rawQuery, canonHeaders.String(), signed, payloadHex}, "\n")
	scope := day + "/us-east-1/s3/aws4_request"
	canonicalHash := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(canonicalHash[:])
	key := hmacSHA256([]byte("AWS4"+c.f.SecretAccessKey), day)
	key = hmacSHA256(key, "us-east-1")
	key = hmacSHA256(key, "s3")
	key = hmacSHA256(key, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, toSign))

	target := c.f.Endpoint + path
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	req, err := http.NewRequest(method, target, bytes.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	for k, v := range all {
		if k != "host" {
			req.Header.Set(k, v)
		}
	}
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.f.AccessKeyID+"/"+scope+", SignedHeaders="+signed+", Signature="+signature)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return s3Answer{status: resp.StatusCode, header: resp.Header, body: out}
}

func (c signedS3) must(method, path string, query url.Values, headers map[string]string, body []byte) s3Answer {
	c.t.Helper()
	a := c.do(method, path, query, headers, body)
	if a.status/100 != 2 {
		c.t.Fatalf("%s %s: %d %s", method, path, a.status, a.body)
	}
	return a
}

type versionListing struct {
	Versions []struct {
		Key       string `xml:"Key"`
		VersionID string `xml:"VersionId"`
		IsLatest  bool   `xml:"IsLatest"`
	} `xml:"Version"`
	DeleteMarkers []struct {
		Key       string `xml:"Key"`
		VersionID string `xml:"VersionId"`
	} `xml:"DeleteMarker"`
}

func (c signedS3) versions(bucket, key string) versionListing {
	c.t.Helper()
	a := c.must("GET", "/"+bucket, url.Values{"versions": {""}, "prefix": {key}}, nil, nil)
	var l versionListing
	if err := xml.Unmarshal(a.body, &l); err != nil {
		c.t.Fatalf("reading the version listing: %v\n%s", err, a.body)
	}
	return l
}

func TestVersionedAndLockedBucketsKeepEveryVersionAndTheRefusal_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	theirs := []byte("an older backup that lives in a versioned bucket, and is the only copy of it")
	ours := []byte("this installation's three.dump, other bytes and another length than theirs")

	t.Run("versioning: a current object is refused, a delete marker leaves the older version readable", func(t *testing.T) {
		c := signedS3{t: t, f: fixture}
		bucket := "versioned-" + randomSuffix(t)
		c.must("PUT", "/"+bucket, nil, nil, nil)
		c.must("PUT", "/"+bucket, url.Values{"versioning": {""}}, nil,
			[]byte("<VersioningConfiguration xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\"><Status>Enabled</Status></VersioningConfiguration>"))
		medium := fixture.MediumForBucket(bucket)

		in := newInstallation(t, medium, t.TempDir(), "three.dump", ours, false, nil)
		key := in.key()
		put := c.must("PUT", "/"+bucket+"/"+key, nil, nil, theirs)
		theirVersion := put.header.Get("X-Amz-Version-Id")
		if theirVersion == "" {
			t.Fatal("the bucket did not answer with a version id, so it is not versioned")
		}

		requireRefused(t, in, in.cycle(), sha256HexOf(theirs))
		listing := c.versions(bucket, key)
		if len(listing.Versions) != 1 || listing.Versions[0].VersionID != theirVersion {
			t.Fatalf("a refused move changed the versions of the key: %+v", listing.Versions)
		}

		c.must("DELETE", "/"+bucket+"/"+key, nil, nil, nil)
		next := newInstallation(t, medium, t.TempDir(), "three.dump", ours, false, nil)
		report := next.cycle()
		t.Logf("with a delete marker as the current version the move reported %+v", report)

		got := c.must("GET", "/"+bucket+"/"+key, url.Values{"versionId": {theirVersion}}, nil, nil)
		if !bytes.Equal(got.body, theirs) {
			t.Fatalf("the older version is no longer readable: %q", got.body)
		}
		after := c.versions(bucket, key)
		t.Logf("versions after: %d, delete markers after: %d", len(after.Versions), len(after.DeleteMarkers))
		if len(after.Versions) != 2 {
			t.Errorf("want the older version plus the new one, got %d versions", len(after.Versions))
		}
	})

	t.Run("object lock: a locked object is refused and stays locked", func(t *testing.T) {
		c := signedS3{t: t, f: fixture}
		bucket := "locked-" + randomSuffix(t)
		c.must("PUT", "/"+bucket, nil, map[string]string{"x-amz-bucket-object-lock-enabled": "true"}, nil)
		medium := fixture.MediumForBucket(bucket)
		in := newInstallation(t, medium, t.TempDir(), "three.dump", ours, false, nil)
		key := in.key()
		c.must("PUT", "/"+bucket+"/"+key, nil, map[string]string{
			"x-amz-object-lock-mode":              "COMPLIANCE",
			"x-amz-object-lock-retain-until-date": time.Now().Add(24 * time.Hour).UTC().Format("2006-01-02T15:04:05Z"),
		}, theirs)

		requireRefused(t, in, in.cycle(), sha256HexOf(theirs))

		head := c.must("HEAD", "/"+bucket+"/"+key, nil, nil, nil)
		if got := head.header.Get("X-Amz-Object-Lock-Mode"); got != "COMPLIANCE" {
			t.Errorf("the object's lock is %q after the refused move", got)
		}
	})
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	return sha256HexOf([]byte(t.Name() + time.Now().String()))[:10]
}
