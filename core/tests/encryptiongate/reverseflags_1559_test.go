package encryptiongate_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var (
	keyFlagScope    = regexp.MustCompile(`\*(\w+) != "" && sub != "(\w+)"(?: && sub != "(\w+)")?`)
	commandVerb     = regexp.MustCompile(`retnd encryption ((?:key )?[a-z][a-z-]*)`)
	flagToken       = regexp.MustCompile(`--[a-z][a-z-]*`)
	helperFunction  = regexp.MustCompile(`(?m)^function (\w+)\(`)
	globalFlagNames = map[string]bool{"json": true, "config": true}
)

type flagShape struct{ arity, nameAt int }

var flagDeclarers = map[string]flagShape{
	"Bool": {3, 0}, "String": {3, 0}, "Int": {3, 0}, "Int64": {3, 0}, "Uint": {3, 0}, "Uint64": {3, 0}, "Float64": {3, 0}, "Duration": {3, 0},
	"Func": {3, 0}, "BoolFunc": {3, 0},
	"BoolVar": {4, 1}, "StringVar": {4, 1}, "IntVar": {4, 1}, "Int64Var": {4, 1}, "UintVar": {4, 1}, "Uint64Var": {4, 1}, "Float64Var": {4, 1}, "DurationVar": {4, 1},
	"TextVar": {4, 1}, "Var": {3, 1},
}

type flagDecl struct{ name, variable string }

type goPackage struct {
	fset   *token.FileSet
	funcs  map[string][]*ast.FuncDecl
	consts map[string]string
	text   map[string]string
}

func parseGoPackage(t *testing.T, sources map[string]string) *goPackage {
	t.Helper()
	pkg := &goPackage{fset: token.NewFileSet(), funcs: map[string][]*ast.FuncDecl{}, consts: map[string]string{}, text: map[string]string{}}
	var names []string
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		file, err := parser.ParseFile(pkg.fset, name, sources[name], 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		pkg.text[name] = sources[name]
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				pkg.funcs[d.Name.Name] = append(pkg.funcs[d.Name.Name], d)
			case *ast.GenDecl:
				if d.Tok != token.CONST {
					continue
				}
				for _, spec := range d.Specs {
					vs := spec.(*ast.ValueSpec)
					for i, id := range vs.Names {
						if i < len(vs.Values) {
							if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
								if s, err := strconv.Unquote(lit.Value); err == nil {
									pkg.consts[id.Name] = s
								}
							}
						}
					}
				}
			}
		}
	}
	return pkg
}

func (p *goPackage) source(n ast.Node) string {
	pos := p.fset.Position(n.Pos())
	end := p.fset.Position(n.End())
	return p.text[pos.Filename][pos.Offset:end.Offset]
}

func takesFlagSet(fn *ast.FuncDecl) bool {
	for _, field := range fn.Type.Params.List {
		star, ok := field.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		if sel, ok := star.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "FlagSet" {
			return true
		}
	}
	return false
}

func (p *goPackage) declarationsIn(fn *ast.FuncDecl) (decls []flagDecl, unreadable []string) {
	if fn.Body == nil {
		return nil, nil
	}
	assigned := map[*ast.CallExpr]string{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			if len(s.Lhs) == len(s.Rhs) {
				for i, r := range s.Rhs {
					if call, ok := r.(*ast.CallExpr); ok {
						if id, ok := s.Lhs[i].(*ast.Ident); ok {
							assigned[call] = id.Name
						}
					}
				}
			}
		case *ast.ValueSpec:
			if len(s.Names) == len(s.Values) {
				for i, v := range s.Values {
					if call, ok := v.(*ast.CallExpr); ok {
						assigned[call] = s.Names[i].Name
					}
				}
			}
		}
		return true
	})
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		shape, known := flagDeclarers[sel.Sel.Name]
		if !known || len(call.Args) != shape.arity {
			return true
		}
		name := ""
		switch arg := call.Args[shape.nameAt].(type) {
		case *ast.BasicLit:
			if s, err := strconv.Unquote(arg.Value); err == nil {
				name = s
			}
		case *ast.Ident:
			name = p.consts[arg.Name]
		}
		if name == "" {
			unreadable = append(unreadable, p.source(call))
			return true
		}
		variable := assigned[call]
		if shape.nameAt == 1 {
			if u, ok := call.Args[0].(*ast.UnaryExpr); ok {
				if id, ok := u.X.(*ast.Ident); ok {
					variable = id.Name
				}
			}
		}
		decls = append(decls, flagDecl{name, variable})
		return true
	})
	return decls, unreadable
}

func calleeName(call *ast.CallExpr) string {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

func (p *goPackage) flagsReachableFrom(fn *ast.FuncDecl, depth int, seen map[*ast.FuncDecl]bool) (decls []flagDecl, unreadable []string) {
	if seen[fn] {
		return nil, nil
	}
	seen[fn] = true
	decls, unreadable = p.declarationsIn(fn)
	if fn.Body == nil || depth == 0 {
		return decls, unreadable
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		for _, callee := range p.funcs[calleeName(call)] {
			if takesFlagSet(callee) {
				d, u := p.flagsReachableFrom(callee, depth-1, seen)
				decls = append(decls, d...)
				unreadable = append(unreadable, u...)
			}
		}
		return true
	})
	return decls, unreadable
}

func (p *goPackage) verbFunctions(t *testing.T) map[string]string {
	t.Helper()
	verbs := map[string]string{}
	for name, text := range p.text {
		file, err := parser.ParseFile(token.NewFileSet(), name, text, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				if len(vs.Names) != 1 || vs.Names[0].Name != "encryptionVerbs" || len(vs.Values) != 1 {
					continue
				}
				lit, ok := vs.Values[0].(*ast.CompositeLit)
				if !ok {
					continue
				}
				for _, el := range lit.Elts {
					kv := el.(*ast.KeyValueExpr)
					key, _ := strconv.Unquote(kv.Key.(*ast.BasicLit).Value)
					if id, ok := kv.Value.(*ast.Ident); ok {
						verbs[key] = id.Name
					}
				}
			}
		}
	}
	return verbs
}

func encryptionFlagsByCommand(t *testing.T, sources map[string]string) map[string][]string {
	t.Helper()
	pkg := parseGoPackage(t, sources)
	verbs := pkg.verbFunctions(t)
	out := map[string][]string{}
	reached := map[*ast.FuncDecl]bool{}
	for verb, fnName := range verbs {
		for _, fn := range pkg.funcs[fnName] {
			seen := map[*ast.FuncDecl]bool{}
			decls, unreadable := pkg.flagsReachableFrom(fn, 3, seen)
			for fd := range seen {
				reached[fd] = true
			}
			for _, u := range unreadable {
				t.Errorf("%s declares a flag this test cannot read the name of: %s", fnName, u)
			}
			if verb != "key" {
				for _, d := range decls {
					out[verb] = append(out[verb], d.name)
				}
				continue
			}
			variables := map[string]string{}
			for _, d := range decls {
				if d.variable != "" {
					variables[d.variable] = d.name
				}
			}
			scoped := map[string]bool{}
			for _, s := range keyFlagScope.FindAllStringSubmatch(pkg.source(fn), -1) {
				flag := variables[s[1]]
				scoped[flag] = true
				for _, sub := range s[2:] {
					if sub != "" {
						out["key "+sub] = append(out["key "+sub], flag)
					}
				}
			}
			for _, d := range decls {
				if !scoped[d.name] {
					for _, sub := range []string{"list", "create", "rotate", "supersede", "retire", "export", "confirm", "import"} {
						out["key "+sub] = append(out["key "+sub], d.name)
					}
				}
			}
		}
	}
	for name, fns := range pkg.funcs {
		for _, fn := range fns {
			if reached[fn] {
				continue
			}
			if !strings.HasPrefix(filepath.Base(pkg.fset.Position(fn.Pos()).Filename), "encryption") {
				continue
			}
			if decls, _ := pkg.declarationsIn(fn); len(decls) > 0 {
				t.Errorf("%s declares flag %q and no encryption verb reaches it, so the guard cannot say which verb it belongs to", name, decls[0].name)
			}
		}
	}
	return out
}

func stripTSComments(src string) string {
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

func encryptionEchoFlags(commandsSrc string) map[string]map[string]bool {
	src := stripTSComments(commandsSrc)
	units := strings.Split(src, "\nexport ")
	helpers := map[string]string{}
	prefix := units[0]
	locs := helperFunction.FindAllStringSubmatchIndex(prefix, -1)
	for i, loc := range locs {
		end := len(prefix)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		helpers[prefix[loc[2]:loc[3]]] = prefix[loc[0]:end]
	}
	flagsOf := func(text string) map[string]bool {
		flags := map[string]bool{}
		var walk func(string, int)
		walk = func(s string, depth int) {
			for _, f := range flagToken.FindAllString(s, -1) {
				flags[f] = true
			}
			if depth > 3 {
				return
			}
			for name, body := range helpers {
				if strings.Contains(s, name+"(") && s != body {
					walk(body, depth+1)
				}
			}
		}
		walk(text, 0)
		return flags
	}
	out := map[string]map[string]bool{}
	for _, unit := range units[1:] {
		verbs := commandVerb.FindAllStringSubmatch(unit, -1)
		if len(verbs) == 0 {
			continue
		}
		flags := flagsOf(unit)
		for _, v := range verbs {
			if out[v[1]] == nil {
				out[v[1]] = map[string]bool{}
			}
			for f := range flags {
				out[v[1]][f] = true
			}
		}
	}
	return out
}

type screenSet map[string]string

func (s screenSet) files() []string {
	var out []string
	for f := range s {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

func (s screenSet) all() string {
	var b strings.Builder
	for _, f := range s.files() {
		b.WriteString(s[f])
		b.WriteByte('\n')
	}
	return b.String()
}

func callArguments(code, fn string) []string {
	re := regexp.MustCompile(`(^|[^\w$])` + regexp.QuoteMeta(fn) + `\s*\(`)
	var out []string
	for _, loc := range re.FindAllStringIndex(code, -1) {
		i := loc[1]
		start := i
		depth := 1
		for i < len(code) && depth > 0 {
			switch code[i] {
			case '(':
				depth++
			case ')':
				depth--
			case '"', '\'', '`':
				quote := code[i]
				i++
				for i < len(code) && code[i] != quote {
					if code[i] == '\\' {
						i++
					}
					i++
				}
			}
			i++
		}
		if depth == 0 {
			out = append(out, strings.Join(strings.Fields(code[start:i-1]), " "))
		}
	}
	return out
}

func topLevelArguments(args string) int {
	depth, count := 0, 1
	for _, c := range args {
		switch c {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			depth--
		case ',':
			if depth == 0 {
				count++
			}
		}
	}
	if strings.TrimSpace(args) == "" {
		return 0
	}
	return count
}

func propertyKey(key string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^\w$"'.])` + regexp.QuoteMeta(key) + `\s*[:,}]`)
}

type screenCheck struct {
	desc string
	pass func(screenSet) bool
}

func calledWith(fn string, keys ...string) screenCheck {
	return screenCheck{"a call to " + fn + " passing " + strings.Join(keys, ", "), func(s screenSet) bool {
		for _, args := range callArguments(s.all(), fn) {
			ok := true
			for _, k := range keys {
				ok = ok && propertyKey(k).MatchString(args)
			}
			if ok {
				return true
			}
		}
		return false
	}}
}

func calledWithArgument(fn, pattern string) screenCheck {
	re := regexp.MustCompile(pattern)
	return screenCheck{"a call to " + fn + " with an argument matching " + pattern, func(s screenSet) bool {
		for _, args := range callArguments(s.all(), fn) {
			if re.MatchString(args) {
				return true
			}
		}
		return false
	}}
}

func anyCall(fn string) screenCheck {
	return screenCheck{"a call to " + fn, func(s screenSet) bool { return len(callArguments(s.all(), fn)) > 0 }}
}

func codeMatches(pattern string) screenCheck {
	re := regexp.MustCompile(pattern)
	return screenCheck{"screen code matching " + pattern, func(s screenSet) bool { return re.MatchString(s.all()) }}
}

func callWithMoreThan(fn string, n int) screenCheck {
	return screenCheck{"a call to " + fn + " with more than " + strconv.Itoa(n) + " argument", func(s screenSet) bool {
		for _, args := range callArguments(s.all(), fn) {
			if topLevelArguments(args) > n {
				return true
			}
		}
		return false
	}}
}

func keyInFilesCalling(fns []string, keys ...string) screenCheck {
	return screenCheck{"the key " + strings.Join(keys, " or ") + " in a file that calls " + strings.Join(fns, " or "), func(s screenSet) bool {
		for _, f := range s.files() {
			calls := false
			for _, fn := range fns {
				calls = calls || len(callArguments(s[f], fn)) > 0
			}
			if !calls {
				continue
			}
			for _, k := range keys {
				if propertyKey(k).MatchString(s[f]) {
					return true
				}
			}
		}
		return false
	}}
}

type terminalOnlyFlag struct {
	reason  string
	present screenCheck
}

func reverseFlagGaps(flags map[string][]string, echo map[string]map[string]bool, screens screenSet, controls map[string][]screenCheck, declared map[string]terminalOnlyFlag) []string {
	var out []string
	seen := map[string]bool{}
	for command, names := range flags {
		echoed := echo[command]
		for _, name := range names {
			if globalFlagNames[name] {
				continue
			}
			key := command + " --" + name
			seen[key] = true
			if decl, isDeclared := declared[key]; isDeclared {
				if decl.present.pass(screens) {
					out = append(out, "`encryption "+key+"` is declared terminal-only, and a screen now has "+decl.present.desc+"; delete the declaration")
				}
				continue
			}
			if !echoed["--"+name] {
				out = append(out, "`encryption "+key+"` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only")
				continue
			}
			checks, listed := controls[key]
			if !listed {
				out = append(out, "`encryption "+key+"` has an echo but no screen call site is listed for it, and it is not declared terminal-only")
				continue
			}
			for _, c := range checks {
				if !c.pass(screens) {
					out = append(out, "`encryption "+key+"` is listed as a screen control, and no screen has "+c.desc)
				}
			}
		}
	}
	for key := range declared {
		if !seen[key] {
			out = append(out, "`encryption "+key+"` is declared terminal-only, and the binary has no such flag on that verb")
		}
	}
	for key := range controls {
		if !seen[key] {
			out = append(out, "`encryption "+key+"` is listed as a screen control, and the binary has no such flag on that verb")
		}
	}
	sort.Strings(out)
	return out
}

func readScreens(t *testing.T, root string) screenSet {
	t.Helper()
	screens := screenSet{}
	base := filepath.Join(root, "ui/shared/src")
	err := filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(base, path)
		if info.IsDir() {
			if rel == "api" || rel == "test" || info.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".tsx") || strings.Contains(path, ".test.") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		screens[rel] = stripTSComments(string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return screens
}

func readGoSources(t *testing.T, root string) map[string]string {
	t.Helper()
	dir := filepath.Join(root, "core/cmd/retnd")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sources[e.Name()] = string(b)
	}
	return sources
}

func TestEveryEncryptionFlagHasAScreenControlOrSaysWhyNot_1559(t *testing.T) {
	root := repoRoot(t)
	commands, err := os.ReadFile(filepath.Join(root, "ui/shared/src/encryption/encryptionCommands.ts"))
	if err != nil {
		t.Fatal(err)
	}
	flags := encryptionFlagsByCommand(t, readGoSources(t, root))
	total := 0
	for _, names := range flags {
		total += len(names)
	}
	if len(flags) < 16 || total < 50 {
		t.Fatalf("read %d commands and %d flags out of core/cmd/retnd; an empty scan is not a clean one", len(flags), total)
	}
	echo := encryptionEchoFlags(string(commands))
	if len(echo) < 12 {
		t.Fatalf("read only %d commands out of encryptionCommands.ts; an empty scan is not a clean one", len(echo))
	}
	screens := readScreens(t, root)
	if len(screens) < 30 {
		t.Fatalf("read only %d screen sources; an empty scan is not a clean one", len(screens))
	}
	external := func(call, source string) []screenCheck {
		return []screenCheck{calledWith(call, "external"), codeMatches(`source:\s*"` + source + `"`)}
	}
	policy, backupSet := "patchEncryptionPolicy", "setBackupSetEncryption"
	controls := map[string][]screenCheck{
		"policy --mode":                 {calledWith(policy, "mode")},
		"policy --suite":                {calledWith(policy, "suite")},
		"policy --keep-previous":        {calledWith(policy, "keepPrevious")},
		"policy --forget-previous":      {calledWith(policy, "forgetPrevious")},
		"policy --give-up-copies-of":    {calledWith(policy, "giveUpKeys")},
		"policy --managed":              {calledWith(policy, "managed")},
		"policy --external-file":        external(policy, "file"),
		"policy --external-env":         external(policy, "env"),
		"policy --external-command":     external(policy, "command"),
		"backup-set --mode":             {calledWith(backupSet, "mode")},
		"backup-set --reset":            {anyCall("clearBackupSetEncryption")},
		"backup-set --keep-previous":    {calledWith(backupSet, "keepPrevious")},
		"backup-set --external-file":    external(backupSet, "file"),
		"backup-set --external-env":     external(backupSet, "env"),
		"backup-set --external-command": external(backupSet, "command"),
		"provider --external-file":      external("testEncryptionProvider", "file"),
		"provider --external-env":       external("testEncryptionProvider", "env"),
		"provider --external-command":   external("testEncryptionProvider", "command"),
		"key create --suite":            {calledWithArgument("createEncryptionKey", `\bsuite\b`)},
		"key rotate --suite":            {calledWithArgument("rotateEncryptionKey", `\bsuite\b`)},
		"key export --out":              {anyCall("exportRecoveryBundle")},
		"verify --medium":               {calledWith("startDecryptVerify", "medium")},
		"verify --allow-egress":         {calledWith("startDecryptVerify", "acknowledgeEgress")},
		"reencrypt --suite":             {codeMatches(`selector=\{\{\s*suite\b`)},
		"reencrypt --key":               {codeMatches(`selector=\{\{\s*key\b`)},
		"reencrypt --to":                {calledWith("startReencrypt", "to")},
		"reencrypt --dry-run":           {anyCall("planReencrypt")},
	}
	noRoute := codeMatches(`encrypt-?[eE]xisting|encryptExisting|encryption/decrypt|keys/import|importRecoveryBundle|decryptCopy`)
	declared := map[string]terminalOnlyFlag{
		"provider --managed-key":      {"the browser tests a declared external reference and draws no control for probing a managed key; the route accepts both", codeMatches(`managedKeyId`)},
		"provider --managed":          {"accepted by provider test and then refused, because it names no key to test; --managed-key is how a managed key is named", keyInFilesCalling([]string{"testEncryptionProvider"}, "managed")},
		"backup-set --managed":        {"a set's own provider is an external reference on the screen; the managed key is the deployment's, and the set card never sends managed", keyInFilesCalling([]string{"setBackupSetEncryption"}, "managed")},
		"key confirm --digest":        {"the browser confirms the newest export of a key and never asks for a digest, so confirming an older export is terminal-only", callWithMoreThan("confirmRecoveryBundle", 1)},
		"reencrypt --deprecated":      {"the re-encrypt dialog selects by one suite or one key and has no way to select every deprecated suite at once", keyInFilesCalling([]string{"startReencrypt", "planReencrypt"}, "deprecated")},
		"reencrypt --from-local":      {"the browser's re-encrypt dialog reads the old copy and has no way to ask for a write from the local copy (the API takes from_local)", codeMatches(`fromLocal|from_local|--from-local`)},
		"encrypt-existing --to":       {"encrypt-existing is API and CLI only (#1291): no screen starts it", noRoute},
		"encrypt-existing --artifact": {"encrypt-existing is API and CLI only (#1291): no screen starts it", noRoute},
		"encrypt-existing --dry-run":  {"encrypt-existing is API and CLI only (#1291): no screen starts it", noRoute},
		"decrypt --bundle":            {"decrypt takes key material and has no API route, on purpose (#1289)", noRoute},
		"decrypt --identity":          {"decrypt takes key material and has no API route, on purpose (#1289)", noRoute},
		"decrypt --sidecar":           {"decrypt takes key material and has no API route, on purpose (#1289)", noRoute},
		"decrypt --digest":            {"decrypt takes key material and has no API route, on purpose (#1289)", noRoute},
		"decrypt --stored-digest":     {"decrypt takes key material and has no API route, on purpose (#1289)", noRoute},
		"decrypt --out":               {"decrypt takes key material and has no API route, on purpose (#1289)", noRoute},
		"decrypt --suite":             {"decrypt takes key material and has no API route, on purpose (#1289)", noRoute},
		"key import --bundle":         {"key import takes key material and has no API route, on purpose (#1289)", noRoute},
	}
	for _, g := range reverseFlagGaps(flags, echo, screens, controls, declared) {
		t.Error(g)
	}
}

func TestTheReverseFlagCheckCanFail_1559(t *testing.T) {
	goFiles := map[string]string{
		"encryption.go": "package main\n\nconst fixedName = \"fixed\"\n\nvar encryptionVerbs = map[string]func(args []string) int{\n\t\"policy\": cmdEncryptionPolicy,\n\t\"key\": cmdEncryptionKey,\n\t\"decrypt\": cmdEncryptionDecrypt,\n}\n" +
			"func cmdEncryptionPolicy(args []string) int {\n\tmode := fs.String(\"mode\", \"\", \"x\")\n\tf := fs\n\talias := f.Bool(\"alias\", false, \"x\")\n\tvar wait time.Duration\n\tfs.DurationVar(&wait, \"wait\", 0, \"x\")\n\tnamed := fs.String(fixedName, \"\", \"x\")\n\tprov := declareEncryptionProviderFlags(fs)\n\tmoreFlags(fs)\n}\n" +
			"func cmdEncryptionKey(args []string) int {\n\tout := fs.String(\"out\", \"\", \"x\")\n\tif *out != \"\" && sub != \"export\" {\n\t}\n}\n",
		"encryptiondecrypt.go": "package main\n\nfunc cmdEncryptionDecrypt(args []string) int {\n\tbundle := fs.String(\"bundle\", \"\", \"x\")\n\tfs.TextVar(&stored, \"stored\", v, \"x\")\n}\n",
		"helpers.go":           "package main\n\nfunc declareEncryptionProviderFlags(fs *flag.FlagSet) encryptionProviderFlags {\n\treturn encryptionProviderFlags{\n\t\tmanaged: fs.Bool(\"managed\", false, \"x\"),\n\t}\n}\n\nfunc moreFlags(fs *flag.FlagSet) {\n\tfs.Func(\"elsewhere\", \"x\", nil)\n}\n",
	}
	flags := encryptionFlagsByCommand(t, goFiles)
	if got := strings.Join(flags["policy"], ","); got != "mode,alias,wait,fixed,managed,elsewhere" {
		t.Fatalf("policy flags read as %q", got)
	}
	if got := strings.Join(flags["decrypt"], ","); got != "bundle,stored" {
		t.Fatalf("decrypt flags read as %q", got)
	}
	if strings.Join(flags["key export"], ",") != "out" || len(flags["key list"]) != 0 {
		t.Fatalf("key flags read as %v", flags)
	}
	tsSrc := "function providerFlags(p) { return [\"--managed\"]; }\nfunction referenceFlags(r) { return [\"--external-file\"]; }\nexport function policyPatchCommand() { providerFlags(); return \"retnd encryption policy patch --mode x\"; }\nexport const providerTestCommand = () => \"retnd encryption provider test \" + referenceFlags();\nexport const keyExportCommand = () => \"retnd encryption key export --out x\";\n// retnd encryption decrypt --bundle\n"
	echo := encryptionEchoFlags(tsSrc)
	if echo["policy"]["--external-file"] || !echo["policy"]["--managed"] || echo["provider"]["--managed"] || !echo["provider"]["--external-file"] || echo["decrypt"] != nil {
		t.Fatalf("helper flags or a comment were read as %v", echo)
	}
	screens := screenSet{
		"A.tsx": stripTSComments("api.patchEncryptionPolicy(\n  { mode: \"required\",\n    keyProvider: { managed: true } }\n);\n// api.patchEncryptionPolicy({ wait: 1 })\nconst variable = { waitIsPassed };\napi.startReencrypt({ ...selector, to });\napi.createEncryptionKey(suite);\n"),
	}
	if !calledWith("patchEncryptionPolicy", "mode", "managed").pass(screens) {
		t.Fatal("a call that runs over several lines was not seen")
	}
	if calledWith("patchEncryptionPolicy", "wait").pass(screens) {
		t.Fatal("a call written in a comment was seen")
	}
	if !calledWith("startReencrypt", "to").pass(screens) || !calledWithArgument("createEncryptionKey", `\bsuite\b`).pass(screens) {
		t.Fatal("a shorthand key or a positional argument was not seen")
	}
	if !keyInFilesCalling([]string{"patchEncryptionPolicy"}, "waitIsPassed").pass(screens) {
		t.Fatal("a key set through a variable in the file that makes the call was not seen")
	}
	controls := map[string][]screenCheck{
		"policy --managed":      {calledWith("patchEncryptionPolicy", "managedIsPassed")},
		"policy --mode":         {calledWith("patchEncryptionPolicy", "modeIsPassed")},
		"policy --ghostcontrol": {codeMatches("x")},
	}
	declared := map[string]terminalOnlyFlag{
		"policy --wait":  {"x", keyInFilesCalling([]string{"patchEncryptionPolicy"}, "waitIsPassed")},
		"policy --ghost": {"x", codeMatches("never")},
	}
	got := reverseFlagGaps(flags, echo, screens, controls, declared)
	want := []string{
		"`encryption decrypt --bundle` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only",
		"`encryption decrypt --stored` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only",
		"`encryption key export --out` has an echo but no screen call site is listed for it, and it is not declared terminal-only",
		"`encryption policy --alias` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only",
		"`encryption policy --elsewhere` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only",
		"`encryption policy --fixed` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only",
		"`encryption policy --ghost` is declared terminal-only, and the binary has no such flag on that verb",
		"`encryption policy --ghostcontrol` is listed as a screen control, and the binary has no such flag on that verb",
		"`encryption policy --managed` is listed as a screen control, and no screen has a call to patchEncryptionPolicy passing managedIsPassed",
		"`encryption policy --mode` is listed as a screen control, and no screen has a call to patchEncryptionPolicy passing modeIsPassed",
		"`encryption policy --wait` is declared terminal-only, and a screen now has the key waitIsPassed in a file that calls patchEncryptionPolicy; delete the declaration",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
