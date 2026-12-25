package privacygate_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.work above the test's directory")
		}
		dir = parent
	}
}

var dialingMembers = map[string]map[string]bool{
	"net": {
		"Dial": true, "DialTimeout": true, "Dialer": true, "DefaultResolver": true, "Listen": true, "ListenPacket": true,
		"LookupHost": true, "LookupIP": true, "LookupAddr": true, "LookupCNAME": true, "LookupMX": true, "LookupNS": true,
		"LookupPort": true, "LookupSRV": true, "LookupTXT": true, "ListenTCP": true, "ListenUDP": true, "DialTCP": true, "DialUDP": true,
	},
	"net/http": {
		"Client": true, "DefaultClient": true, "DefaultTransport": true, "Transport": true,
		"Get": true, "Post": true, "Head": true, "PostForm": true,
	},
	"net/http/httputil": {"ReverseProxy": true, "NewSingleHostReverseProxy": true},
	"os/exec":           {"Command": true, "CommandContext": true},
	"github.com/retnd/retnd/core/internal/procseam": {"Command": true, "CommandContext": true},
	"github.com/pkg/sftp":                           {"NewClient": true, "NewClientPipe": true},
}

var dialingImports = []string{
	"golang.org/x/crypto/ssh",
	"net/smtp",
	"github.com/rclone/rclone/backend/",
	"github.com/kopia/kopia/repo/blob/s3",
}

var dialingMethods = map[string]bool{"DialContext": true}

func goPackagesThatDial(t *testing.T, root string) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	fset := token.NewFileSet()
	for _, top := range []string{"core", "apps"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			if d.IsDir() {
				if d.Name() == "node_modules" || d.Name() == "testdata" || rel == "core/tests" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				t.Errorf("parsing %s: %v", rel, err)
				return nil
			}
			local := map[string]string{}
			var reasons []string
			for _, imp := range file.Imports {
				ipath := strings.Trim(imp.Path.Value, "\"")
				for _, prefix := range dialingImports {
					if strings.HasPrefix(ipath, prefix) {
						reasons = append(reasons, "imports "+ipath)
					}
				}
				name := path.Base(ipath)
				if imp.Name != nil {
					name = imp.Name.Name
				}
				local[name] = ipath
			}
			ast.Inspect(file, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if dialingMethods[sel.Sel.Name] {
					reasons = append(reasons, "calls ."+sel.Sel.Name)
				}
				if id, ok := sel.X.(*ast.Ident); ok {
					if members, known := dialingMembers[local[id.Name]]; known && members[sel.Sel.Name] {
						reasons = append(reasons, local[id.Name]+"."+sel.Sel.Name)
					}
				}
				return true
			})
			if len(reasons) > 0 {
				dir := filepath.ToSlash(filepath.Dir(rel))
				found[dir] = append(found[dir], filepath.Base(rel)+": "+strings.Join(reasons[:1], ""))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

var tableRow = regexp.MustCompile(`(?m)^\| ((?:OUT|UI)-\d+) \|(.*)$`)
var backticked = regexp.MustCompile("`([^`]+)`")

type outboundRecord struct {
	goPackages map[string]string
	uiFiles    map[string]string
}

func readRecord(t *testing.T, root string) outboundRecord {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "docs/compliance/outbound-data.md"))
	if err != nil {
		t.Fatal(err)
	}
	rec := outboundRecord{goPackages: map[string]string{}, uiFiles: map[string]string{}}
	for _, m := range tableRow.FindAllStringSubmatch(string(b), -1) {
		id := m[1]
		cells := strings.Split(m[2], "|")
		if strings.HasPrefix(id, "OUT-") {
			for _, c := range backticked.FindAllStringSubmatch(cells[len(cells)-2], -1) {
				rec.goPackages[c[1]] = id
			}
			continue
		}
		for _, c := range backticked.FindAllStringSubmatch(cells[0], -1) {
			rec.uiFiles[c[1]] = id
		}
	}
	return rec
}

func TestEveryPackageThatDialsOutHasAnEntryInTheOutboundRecord_1559(t *testing.T) {
	root := repoRoot(t)
	rec := readRecord(t, root)
	if len(rec.goPackages) < 15 || len(rec.uiFiles) < 10 {
		t.Fatalf("read %d packages and %d UI files out of docs/compliance/outbound-data.md; an empty read is not a clean one", len(rec.goPackages), len(rec.uiFiles))
	}
	found := goPackagesThatDial(t, root)
	if len(found) < 15 {
		t.Fatalf("found %d packages that dial out; an empty scan is not a clean one", len(found))
	}
	var dirs []string
	for dir := range found {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		if _, listed := rec.goPackages[dir]; !listed {
			t.Errorf("%s reaches out (%s) and docs/compliance/outbound-data.md has no entry for it", dir, strings.Join(found[dir], "; "))
		}
	}
	var listed []string
	for dir := range rec.goPackages {
		listed = append(listed, dir)
	}
	sort.Strings(listed)
	for _, dir := range listed {
		if _, still := found[dir]; !still {
			t.Errorf("docs/compliance/outbound-data.md lists %s as %s, and nothing in it dials out any more", dir, rec.goPackages[dir])
		}
	}
}

func stripComments(src string) string {
	var out strings.Builder
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '/' && i+1 < len(src) && src[i+1] == '/' && (i == 0 || src[i-1] != ':'):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return out.String()
			}
			i += end + 4
		case c == '"' || c == '\'' || c == '`':
			quote := c
			out.WriteByte(c)
			i++
			for i < len(src) && src[i] != quote {
				if src[i] == '\\' && i+1 < len(src) {
					out.WriteByte(src[i])
					i++
				}
				if src[i] == '\n' && quote != '`' {
					break
				}
				out.WriteByte(src[i])
				i++
			}
			if i < len(src) && src[i] == quote {
				out.WriteByte(quote)
				i++
			}
		default:
			out.WriteByte(c)
			i++
		}
	}
	return out.String()
}

var (
	fetchCall      = regexp.MustCompile(`\bfetch\(`)
	otherTransport = regexp.MustCompile(`new WebSocket|new EventSource|sendBeacon|XMLHttpRequest|importScripts|new Worker\(|serviceWorker|new Image\(`)
	absoluteURL    = regexp.MustCompile("https?://[^\\s\"'`)<>]+")
)

func uiFilesThatReachOut(t *testing.T, root string) (map[string]string, []string) {
	t.Helper()
	found := map[string]string{}
	var forbidden []string
	base := filepath.Join(root, "ui/shared/src")
	err := filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == "test" || rel == "ui/shared/src/api/generated" {
				return filepath.SkipDir
			}
			return nil
		}
		if (!strings.HasSuffix(p, ".ts") && !strings.HasSuffix(p, ".tsx")) || strings.Contains(p, ".test.") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		code := stripComments(string(b))
		var why []string
		if fetchCall.MatchString(code) {
			why = append(why, "fetch")
		}
		if u := absoluteURL.FindString(code); u != "" {
			why = append(why, "the URL "+u)
		}
		if m := otherTransport.FindString(code); m != "" {
			forbidden = append(forbidden, rel+" uses "+m)
		}
		if len(why) > 0 {
			found[rel] = strings.Join(why, ", ")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found, forbidden
}

func TestEveryUIFileThatReachesOutHasAnEntryInTheOutboundRecord_1559(t *testing.T) {
	root := repoRoot(t)
	rec := readRecord(t, root)
	found, forbidden := uiFilesThatReachOut(t, root)
	if len(found) < 8 {
		t.Fatalf("found %d UI files that fetch or carry a URL; an empty scan is not a clean one", len(found))
	}
	for _, f := range forbidden {
		t.Errorf("%s: a transport the outbound record does not describe", f)
	}
	var files []string
	for f := range found {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		if _, listed := rec.uiFiles[f]; !listed {
			t.Errorf("%s has %s and docs/compliance/outbound-data.md has no entry for it", f, found[f])
		}
	}
	for f, id := range rec.uiFiles {
		if _, still := found[f]; !still {
			t.Errorf("docs/compliance/outbound-data.md lists %s as %s, and it has no fetch or URL any more", f, id)
		}
	}
}

func TestThePrivacyPagesSayWhatTheOutboundRecordLists_1559(t *testing.T) {
	root := repoRoot(t)
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	required := map[string][]string{
		"docs/submission/privacy-disclosure.md":   {"workflows.exec_connections", "source host", "recovery-manifest.json", "webhook", "browser", "outbound-data.md", "Five classes of destination"},
		"docs/compliance/privacy-policy.md":       {"workflows.exec_connections", "source host", "recovery-manifest.json", "five kinds"},
		"docs/submission/permission-rationale.md": {"workflows.exec_connections", "webhook"},
		"docs/compliance/recovery-egress.md":      {"source host", "four places"},
	}
	for rel, phrases := range required {
		text := read(rel)
		for _, p := range phrases {
			if !strings.Contains(text, p) {
				t.Errorf("%s does not say %q", rel, p)
			}
		}
	}
	stale := map[string][]string{
		"docs/submission/privacy-disclosure.md": {"Four classes of destination", "Four things", "Three things", "no credential is uploaded"},
		"docs/compliance/privacy-policy.md":     {"four kinds", "the alert webhook being the fourth"},
		"docs/compliance/recovery-egress.md":    {"one of three places"},
	}
	for rel, phrases := range stale {
		text := read(rel)
		for _, p := range phrases {
			if strings.Contains(text, p) {
				t.Errorf("%s still says %q", rel, p)
			}
		}
	}
}
