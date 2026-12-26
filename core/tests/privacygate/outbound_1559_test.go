package privacygate_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
		"Resolver": true, "ListenConfig": true, "DialIP": true, "DialUnix": true, "ListenIP": true, "ListenUnix": true,
		"ResolveIPAddr": true, "ResolveTCPAddr": true, "ResolveUDPAddr": true, "ListenMulticastUDP": true,
	},
	"net/http": {
		"Client": true, "DefaultClient": true, "DefaultTransport": true, "Transport": true,
		"Get": true, "Post": true, "Head": true, "PostForm": true,
	},
	"net/http/httputil": {"ReverseProxy": true, "NewSingleHostReverseProxy": true},
	"net/textproto":     {"Dial": true},
	"crypto/tls":        {"Dial": true, "DialWithDialer": true, "Client": true, "Dialer": true},
	"log/syslog":        {"Dial": true, "New": true, "NewLogger": true},
	"os/exec":           {"Command": true, "CommandContext": true, "Cmd": true},
	"os":                {"StartProcess": true},
	"syscall":           {"Exec": true, "ForkExec": true, "StartProcess": true},
	"github.com/retnd/retnd/core/internal/procseam": {"Command": true, "CommandContext": true},
	"github.com/pkg/sftp":                           {"NewClient": true, "NewClientPipe": true},
}

var programCalls = map[string]map[string]int{
	"os/exec": {"Command": 0, "CommandContext": 1},
	"github.com/retnd/retnd/core/internal/procseam": {"Command": 0, "CommandContext": 1},
}

var standardDialers = []string{"golang.org/x/crypto/ssh", "net/smtp", "net/rpc", "log/syslog", "golang.org/x/net/", "golang.org/x/oauth2"}

const ownModule = "github.com/retnd/retnd"

type recordLines struct {
	goFiles  map[string]string
	webFiles map[string]string
	modules  map[string]string
	npm      map[string]string
}

var machineLine = regexp.MustCompile(`(?m)^(go|web|mod|npm) ([^:\n]+): (.*)$`)

func readMachineLines(t *testing.T, root string) recordLines {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "docs/compliance/outbound-data.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	start := strings.Index(text, "## What the test holds, line by line")
	if start < 0 {
		t.Fatal("docs/compliance/outbound-data.md has no section \"What the test holds, line by line\"")
	}
	rec := recordLines{goFiles: map[string]string{}, webFiles: map[string]string{}, modules: map[string]string{}, npm: map[string]string{}}
	for _, m := range machineLine.FindAllStringSubmatch(text[start:], -1) {
		value := strings.TrimSpace(m[3])
		switch m[1] {
		case "go":
			rec.goFiles[m[2]] = value
		case "web":
			rec.webFiles[m[2]] = value
		case "mod":
			rec.modules[m[2]] = value
		case "npm":
			rec.npm[m[2]] = value
		}
	}
	return rec
}

func isStandardLibrary(importPath string) bool {
	first := strings.SplitN(importPath, "/", 2)[0]
	return !strings.Contains(first, ".")
}

func longestPrefix(set map[string]string, importPath string) (string, bool) {
	best := ""
	for module := range set {
		if (importPath == module || strings.HasPrefix(importPath, module+"/")) && len(module) > len(best) {
			best = module
		}
	}
	return best, best != ""
}

func joinTokens(tokens map[string]bool) string {
	var list []string
	for token := range tokens {
		list = append(list, token)
	}
	sort.Strings(list)
	return strings.Join(list, ", ")
}

func literalString(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

func goFileTokens(t *testing.T, root string, rec recordLines) (map[string]string, []string) {
	t.Helper()
	found := map[string]string{}
	var problems []string
	fset := token.NewFileSet()
	for _, top := range []string{"core", "apps"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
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
				problems = append(problems, fmt.Sprintf("parsing %s: %v", rel, err))
				return nil
			}
			local := map[string]string{}
			tokens := map[string]bool{}
			for _, imp := range file.Imports {
				ipath := strings.Trim(imp.Path.Value, "\"")
				name := path.Base(ipath)
				if imp.Name != nil {
					name = imp.Name.Name
				}
				local[name] = ipath
				_, knownMembers := dialingMembers[ipath]
				dialer := false
				for _, prefix := range standardDialers {
					if ipath == prefix || strings.HasPrefix(ipath, strings.TrimSuffix(prefix, "/")+"/") {
						dialer = true
					}
				}
				tokenPath := ipath
				for _, prefix := range standardDialers {
					if ipath == prefix || strings.HasPrefix(ipath, strings.TrimSuffix(prefix, "/")+"/") {
						tokenPath = strings.TrimSuffix(prefix, "/")
					}
				}
				if module, ok := longestPrefix(rec.modules, ipath); ok {
					if rec.modules[module] == "dials" {
						dialer = true
						tokenPath = module
					}
				} else if !isStandardLibrary(ipath) && ipath != ownModule && !strings.HasPrefix(ipath, ownModule+"/") {
					problems = append(problems, fmt.Sprintf("%s imports %s, which belongs to no module classified in docs/compliance/outbound-data.md", rel, ipath))
				}
				if imp.Name != nil && imp.Name.Name == "." && (knownMembers || dialer) {
					tokens["dot-import "+ipath] = true
				}
				if dialer {
					tokens["imports "+tokenPath] = true
				}
			}
			called := map[*ast.SelectorExpr]bool{}
			ast.Inspect(file, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.CallExpr:
					sel, ok := node.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					called[sel] = true
					id, ok := sel.X.(*ast.Ident)
					if !ok {
						return true
					}
					if members, known := programCalls[local[id.Name]]; known {
						if position, isCommand := members[sel.Sel.Name]; isCommand {
							program := "?"
							if len(node.Args) > position {
								if s, ok := literalString(node.Args[position]); ok {
									program = s
								}
							}
							tokens["exec:"+program] = true
						}
					}
				case *ast.SelectorExpr:
					if node.Sel.Name == "DialContext" {
						tokens[".DialContext"] = true
					}
					if id, ok := node.X.(*ast.Ident); ok {
						if _, isCommand := programCalls[local[id.Name]][node.Sel.Name]; isCommand {
							if !called[node] {
								tokens["exec:value"] = true
							}
							return true
						}
						if members, known := dialingMembers[local[id.Name]]; known && members[node.Sel.Name] {
							tokens[local[id.Name]+"."+node.Sel.Name] = true
						}
					}
				}
				return true
			})
			if len(tokens) > 0 {
				found[rel] = joinTokens(tokens)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found, problems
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

func compareLines(t *testing.T, kind string, found, listed map[string]string) {
	t.Helper()
	var names []string
	for name := range found {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		want, ok := listed[name]
		switch {
		case !ok:
			t.Errorf("%s %s reaches out (%s) and docs/compliance/outbound-data.md has no line for it: add %q", kind, name, found[name], kind+" "+name+": "+found[name])
		case want != found[name]:
			t.Errorf("%s %s reaches out as %q and docs/compliance/outbound-data.md lists %q", kind, name, found[name], want)
		}
	}
	names = names[:0]
	for name := range listed {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, still := found[name]; !still {
			t.Errorf("docs/compliance/outbound-data.md lists %s %s, and it reaches out no more", kind, name)
		}
	}
}

func TestEveryPackageThatDialsOutHasAnEntryInTheOutboundRecord_1559(t *testing.T) {
	root := repoRoot(t)
	rec := readRecord(t, root)
	lines := readMachineLines(t, root)
	if len(rec.goPackages) < 15 || len(rec.uiFiles) < 10 || len(lines.goFiles) < 15 {
		t.Fatalf("read %d packages, %d UI files and %d Go file lines out of docs/compliance/outbound-data.md; an empty read is not a clean one", len(rec.goPackages), len(rec.uiFiles), len(lines.goFiles))
	}
	found, problems := goFileTokens(t, root, lines)
	for _, p := range problems {
		t.Error(p)
	}
	if len(found) < 15 {
		t.Fatalf("found %d files that dial out; an empty scan is not a clean one", len(found))
	}
	compareLines(t, "go", found, lines.goFiles)
	dirs := map[string]bool{}
	for file := range found {
		dirs[filepath.ToSlash(filepath.Dir(file))] = true
	}
	var dirList []string
	for dir := range dirs {
		dirList = append(dirList, dir)
	}
	sort.Strings(dirList)
	for _, dir := range dirList {
		if _, listed := rec.goPackages[dir]; !listed {
			t.Errorf("%s has files that reach out and no row of the table (OUT-n) names the package", dir)
		}
	}
	for dir, id := range rec.goPackages {
		if !dirs[dir] {
			t.Errorf("docs/compliance/outbound-data.md lists %s as %s, and nothing in it dials out any more", dir, id)
		}
	}
}

func goModules(t *testing.T, root string) map[string]bool {
	t.Helper()
	modules := map[string]bool{}
	for _, dir := range []string{"core", "apps/common", "apps/generic", "apps/synology"} {
		b, err := os.ReadFile(filepath.Join(root, dir, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		inBlock := false
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			switch {
			case line == "require (":
				inBlock = true
			case line == ")":
				inBlock = false
			case inBlock || strings.HasPrefix(line, "require "):
				line = strings.TrimPrefix(line, "require ")
				if strings.Contains(line, "// indirect") || line == "" || strings.HasPrefix(line, "//") {
					continue
				}
				name := strings.Fields(line)[0]
				if name != ownModule && !strings.HasPrefix(name, ownModule+"/") {
					modules[name] = true
				}
			}
		}
	}
	return modules
}

func TestEveryDependencyThatCanDialIsClassifiedInTheOutboundRecord_1559(t *testing.T) {
	root := repoRoot(t)
	lines := readMachineLines(t, root)
	direct := goModules(t, root)
	if len(direct) < 10 || len(lines.modules) < 10 {
		t.Fatalf("read %d direct modules and %d classified ones; an empty read is not a clean one", len(direct), len(lines.modules))
	}
	for module := range direct {
		class, ok := lines.modules[module]
		if !ok {
			t.Errorf("go.mod requires %s directly and docs/compliance/outbound-data.md does not classify it: add \"mod %s: dials\" or \"mod %s: silent\"", module, module, module)
			continue
		}
		if class != "dials" && class != "silent" {
			t.Errorf("mod %s is classified %q, and it has to be dials or silent", module, class)
		}
	}
	for module := range lines.modules {
		if !direct[module] {
			t.Errorf("docs/compliance/outbound-data.md classifies %s, and no go.mod requires it directly any more", module)
		}
	}
	b, err := os.ReadFile(filepath.Join(root, "ui/shared/package.json"))
	if err != nil {
		t.Fatal(err)
	}
	section := string(b)
	start := strings.Index(section, "\"dependencies\"")
	if start < 0 {
		t.Fatal("ui/shared/package.json has no dependencies block")
	}
	block := section[start:]
	block = block[strings.Index(block, "{")+1:]
	block = block[:strings.Index(block, "}")]
	declared := map[string]bool{}
	for _, m := range regexp.MustCompile("\"([^\"]+)\"\\s*:").FindAllStringSubmatch(block, -1) {
		declared[m[1]] = true
	}
	if len(declared) < 3 {
		t.Fatalf("read %d shipped npm dependencies; an empty read is not a clean one", len(declared))
	}
	for name := range declared {
		if class, ok := lines.npm[name]; !ok || (class != "dials" && class != "silent") {
			t.Errorf("ui/shared/package.json ships %s and docs/compliance/outbound-data.md does not classify it: add \"npm %s: dials\" or \"npm %s: silent\"", name, name, name)
		}
	}
	for name := range lines.npm {
		if !declared[name] {
			t.Errorf("docs/compliance/outbound-data.md classifies npm %s, and ui/shared/package.json does not ship it", name)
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
	htmlComment      = regexp.MustCompile("(?s)<!--.*?-->")
	blockComment     = regexp.MustCompile(`(?s)/\*.*?\*/`)
	fetchCall        = regexp.MustCompile(`\bfetch\s*\(|\b(?:window|globalThis|self)\s*\.\s*fetch\b|[=(,:]\s*fetch\s*[,;)}\n]`)
	otherTransport   = regexp.MustCompile(`new WebSocket|new EventSource|sendBeacon|XMLHttpRequest|importScripts|new Worker\(|serviceWorker|new Image\(`)
	absoluteURL      = regexp.MustCompile("(?:https?:)?//[A-Za-z0-9][A-Za-z0-9.-]*\\.[A-Za-z]{2,}(?::[0-9]+)?(?:/[^\\s\"'`)<>&,;]*)?|https?://[^\\s\"'`)<>&,;]+")
	cssImport        = regexp.MustCompile("@import")
	bareSpecifier    = regexp.MustCompile("(?m)(?:^\\s*(?:import|export)\\s[^;\"'`]*?from\\s*|^\\s*import\\s*|\\bimport\\s*\\(\\s*|\\brequire\\s*\\(\\s*)[\"']([^\"'./][^\"']*)[\"']")
	sourceExtensions = map[string]bool{".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".css": true, ".html": true, ".svg": true}
)

func packageOfSpecifier(spec string) string {
	parts := strings.Split(spec, "/")
	if strings.HasPrefix(spec, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

func webFileTokens(t *testing.T, root string, rec recordLines) (map[string]string, []string, []string) {
	t.Helper()
	found := map[string]string{}
	var forbidden, problems []string
	roots := []string{"ui/shared/src", "ui/shared/index.html", "ui/shared/public"}
	apps, err := filepath.Glob(filepath.Join(root, "apps", "*", "frontend"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range apps {
		rel, _ := filepath.Rel(root, dir)
		roots = append(roots, filepath.ToSlash(rel))
	}
	assets, _ := filepath.Glob(filepath.Join(root, "apps", "*", "spk", "assets", "ui"))
	for _, dir := range assets {
		rel, _ := filepath.Rel(root, dir)
		roots = append(roots, filepath.ToSlash(rel))
	}
	visit := func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == "test" || d.Name() == "dist" || rel == "ui/shared/src/api/generated" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(p)
		if !sourceExtensions[ext] || strings.Contains(p, ".test.") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		code := string(b)
		switch ext {
		case ".html", ".svg":
			code = htmlComment.ReplaceAllString(code, "")
		case ".css":
			code = blockComment.ReplaceAllString(code, "")
		default:
			code = stripComments(code)
		}
		tokens := map[string]bool{}
		if n := len(fetchCall.FindAllString(code, -1)); n > 0 {
			tokens["fetch×"+strconv.Itoa(n)] = true
		}
		for _, u := range absoluteURL.FindAllString(code, -1) {
			tokens["url:"+strings.TrimRight(u, ".")] = true
		}
		if cssImport.MatchString(code) {
			tokens["@import"] = true
		}
		if m := otherTransport.FindString(code); m != "" {
			forbidden = append(forbidden, rel+" uses "+m)
		}
		if ext != ".css" {
			for _, m := range bareSpecifier.FindAllStringSubmatch(code, -1) {
				if strings.HasPrefix(m[1], "node:") || strings.HasPrefix(m[1], "@shared/") || m[1] == "@platform-entry" {
					continue
				}
				name := packageOfSpecifier(m[1])
				class, ok := rec.npm[name]
				if !ok {
					problems = append(problems, fmt.Sprintf("%s imports %s, which docs/compliance/outbound-data.md does not classify (npm %s: dials or silent)", rel, name, name))
					continue
				}
				if class == "dials" {
					tokens["imports "+name] = true
				}
			}
		}
		if len(tokens) > 0 {
			found[rel] = joinTokens(tokens)
		}
		return nil
	}
	for _, r := range roots {
		full := filepath.Join(root, r)
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() {
			err = filepath.WalkDir(full, visit)
		} else {
			err = visit(full, fs{info}, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return found, forbidden, problems
}

type fs struct{ os.FileInfo }

func (f fs) Type() os.FileMode          { return f.Mode().Type() }
func (f fs) Info() (os.FileInfo, error) { return f.FileInfo, nil }

func TestEveryUIFileThatReachesOutHasAnEntryInTheOutboundRecord_1559(t *testing.T) {
	root := repoRoot(t)
	rec := readRecord(t, root)
	lines := readMachineLines(t, root)
	found, forbidden, problems := webFileTokens(t, root, lines)
	if len(found) < 8 || len(lines.webFiles) < 8 {
		t.Fatalf("found %d web files that fetch or carry a URL and read %d lines; an empty scan is not a clean one", len(found), len(lines.webFiles))
	}
	for _, f := range forbidden {
		t.Errorf("%s: a transport the outbound record does not describe", f)
	}
	for _, p := range problems {
		t.Error(p)
	}
	compareLines(t, "web", found, lines.webFiles)
	for f := range found {
		if strings.HasPrefix(f, "ui/shared/src/") {
			if _, listed := rec.uiFiles[f]; !listed {
				t.Errorf("%s has %s and no row of the UI table (UI-n) names it", f, found[f])
			}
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
		"docs/submission/privacy-disclosure.md":   {"workflows.exec_connections", "source host", "recovery-manifest.json", "webhook", "browser", "outbound-data.md", "Five classes of destination", "deletes", "read_only", "incremental", "does not look inside", "read_only: false", "local folder", "is not seen", "never deletes from its source", "storage tier", "deletes the copy on this machine", "without asking again"},
		"docs/compliance/privacy-policy.md":       {"workflows.exec_connections", "source host", "recovery-manifest.json", "five kinds", "deletes", "read_only", "incremental", "does not look inside", "read_only: false", "local folder", "is not seen", "tier", "never deletes from its source"},
		"docs/submission/description.md":          {"deletes the source file after a verified backup", "deletes the original from the source", "read-only", "never deletes from its source"},
		"apps/truenas/catalog/app.yaml":           {"it deletes the source file", "never deletes from its source"},
		"apps/unraid/template/retnd.xml":          {"it deletes the source file", "never deletes from its source"},
		"docs/submission/permission-rationale.md": {"workflows.exec_connections", "webhook"},
		"docs/compliance/recovery-egress.md":      {"source host", "four places"},
	}
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for rel, phrases := range required {
		text := flat(read(rel))
		for _, p := range phrases {
			if !strings.Contains(text, flat(p)) {
				t.Errorf("%s does not say %q", rel, p)
			}
		}
	}
	stale := map[string][]string{
		"docs/submission/privacy-disclosure.md": {"Four classes of destination", "Four things", "Three things", "Six things", "no credential is uploaded", "which is what the test named above holds", "A source or a set marked `read_only` is never deleted from", "usually refuses"},
		"docs/submission/description.md":        {"Nothing is removed on a schedule", "before it deletes\nanything"},
		"docs/compliance/privacy-policy.md":     {"four kinds", "the alert webhook being the fourth", "usually refuses"},
		"docs/compliance/recovery-egress.md":    {"one of three places", "It reads, never writes the source"},
	}
	for rel, phrases := range stale {
		text := flat(read(rel))
		for _, p := range phrases {
			if strings.Contains(text, flat(p)) {
				t.Errorf("%s still says %q", rel, p)
			}
		}
	}
}
