package encryptiongate_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	verbFlagTable    = regexp.MustCompile(`"([a-z-]+)":\s+(cmdEncryption\w+),`)
	flagCall         = regexp.MustCompile(`\bfs\.([A-Z]\w*)\(`)
	flagMethods      = regexp.MustCompile(`^(?:Bool|String|Int|Int64|Uint|Uint64|Float64|Duration|Func|Var|TextVar|BoolFunc|BoolVar|StringVar|IntVar|Int64Var|UintVar|Uint64Var|Float64Var|DurationVar)$`)
	plainDeclaration = regexp.MustCompile(`(\w+) :?= fs\.[A-Z]\w*\("([a-z-]+)"`)
	varDeclaration   = regexp.MustCompile(`fs\.\w*Var\(&?(\w+),\s*"([a-z-]+)"`)
	namedDeclaration = regexp.MustCompile(`^fs\.[A-Z]\w*\(\s*(?:&?\w+,\s*)?"([a-z-]+)"`)
	providerFlagBody = regexp.MustCompile(`(?s)func declareEncryptionProviderFlags\(.*?\n\}`)
	keyFlagScope     = regexp.MustCompile(`\*(\w+) != "" && sub != "(\w+)"(?: && sub != "(\w+)")?`)
	commandVerb      = regexp.MustCompile(`retnd encryption ((?:key )?[a-z][a-z-]*)`)
	flagToken        = regexp.MustCompile(`--[a-z][a-z-]*`)
	helperFunction   = regexp.MustCompile(`(?m)^function (\w+)\(`)
	stripLineComment = regexp.MustCompile(`(?m)^\s*//.*$`)
	stripBlockComent = regexp.MustCompile(`(?s)/\*.*?\*/`)
)

type terminalOnlyFlag struct {
	reason string
	screen *regexp.Regexp
}

func evidence(patterns ...string) []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, p := range patterns {
		out = append(out, regexp.MustCompile(p))
	}
	return out
}

func goFunctionBody(src, name string) string {
	start := strings.Index(src, "func "+name+"(")
	if start < 0 {
		return ""
	}
	rest := src[start:]
	if end := strings.Index(rest, "\n}\n"); end >= 0 {
		return rest[:end]
	}
	return rest
}

func declaredFlagNames(body string) []string {
	var out []string
	for _, loc := range flagCall.FindAllStringSubmatchIndex(body, -1) {
		if !flagMethods.MatchString(body[loc[2]:loc[3]]) {
			continue
		}
		rest := body[loc[0]:]
		if end := strings.Index(rest, "\n"); end >= 0 {
			rest = rest[:end]
		}
		m := namedDeclaration.FindStringSubmatch(rest)
		if m == nil {
			out = append(out, "?"+rest)
			continue
		}
		out = append(out, m[1])
	}
	return out
}

func providerFlagNames(src string) []string {
	return declaredFlagNames(providerFlagBody.FindString(src))
}

func flagVariables(body string) map[string]string {
	names := map[string]string{}
	for _, d := range plainDeclaration.FindAllStringSubmatch(body, -1) {
		names[d[1]] = d[2]
	}
	for _, d := range varDeclaration.FindAllStringSubmatch(body, -1) {
		names[d[1]] = d[2]
	}
	return names
}

func encryptionFlagsByCommand(t *testing.T, src string) map[string][]string {
	t.Helper()
	table := encryptionVerbTable.FindStringSubmatch(src)
	if table == nil {
		t.Fatal("could not find the encryptionVerbs table in core/cmd/retnd/encryption.go")
	}
	providers := providerFlagNames(src)
	out := map[string][]string{}
	for _, m := range verbFlagTable.FindAllStringSubmatch(table[1], -1) {
		verb, fn := m[1], m[2]
		body := goFunctionBody(src, fn)
		if body == "" {
			continue
		}
		names := flagVariables(body)
		declared := declaredFlagNames(body)
		for _, d := range declared {
			if strings.HasPrefix(d, "?") {
				t.Errorf("%s declares a flag this test cannot read the name of: %s", fn, strings.TrimPrefix(d, "?"))
			}
		}
		if strings.Contains(body, "declareEncryptionProviderFlags(") {
			declared = append(declared, providers...)
		}
		if verb != "key" {
			out[verb] = append(out[verb], declared...)
			continue
		}
		scoped := map[string]bool{}
		for _, s := range keyFlagScope.FindAllStringSubmatch(body, -1) {
			flag := names[s[1]]
			scoped[flag] = true
			for _, sub := range s[2:] {
				if sub != "" {
					out["key "+sub] = append(out["key "+sub], flag)
				}
			}
		}
		for _, f := range declared {
			if !scoped[f] {
				for _, sub := range []string{"list", "create", "rotate", "supersede", "retire", "export", "confirm", "import"} {
					out["key "+sub] = append(out["key "+sub], f)
				}
			}
		}
	}
	return out
}

func encryptionEchoFlags(commandsSrc string) map[string]map[string]bool {
	src := stripBlockComent.ReplaceAllString(stripLineComment.ReplaceAllString(commandsSrc, ""), "")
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

func reverseFlagGaps(flags map[string][]string, echo map[string]map[string]bool, screens string, controls map[string][]*regexp.Regexp, declared map[string]terminalOnlyFlag) []string {
	var out []string
	seen := map[string]bool{}
	for command, names := range flags {
		echoed, hasControl := echo[command]
		if !hasControl {
			continue
		}
		for _, name := range names {
			if name == "json" {
				continue
			}
			key := command + " --" + name
			seen[key] = true
			if decl, isDeclared := declared[key]; isDeclared {
				if decl.screen.MatchString(screens) {
					out = append(out, "`encryption "+key+"` is declared terminal-only, and a screen now passes it ("+decl.screen.String()+"); delete the declaration")
				}
				continue
			}
			if !echoed["--"+name] {
				out = append(out, "`encryption "+key+"` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only")
				continue
			}
			patterns, listed := controls[key]
			if !listed {
				out = append(out, "`encryption "+key+"` has an echo but no screen call site is listed for it, and it is not declared terminal-only")
				continue
			}
			for _, p := range patterns {
				if !p.MatchString(screens) {
					out = append(out, "`encryption "+key+"` is listed as a screen control, and no screen source matches "+p.String())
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

func screenSources(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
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
		b.Write(data)
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestEveryEncryptionFlagHasAScreenControlOrSaysWhyNot_1559(t *testing.T) {
	root := repoRoot(t)
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("reading %s: %v", rel, err)
		}
		return string(b)
	}
	goSource := read("core/cmd/retnd/encryption.go")
	flags := encryptionFlagsByCommand(t, goSource)
	total := 0
	for _, names := range flags {
		total += len(names)
	}
	if len(flags) < 14 || total < 40 {
		t.Fatalf("read %d commands and %d flags out of encryption.go; an empty scan is not a clean one", len(flags), total)
	}
	calls := 0
	for _, c := range flagCall.FindAllStringSubmatch(goSource, -1) {
		if flagMethods.MatchString(c[1]) {
			calls++
		}
	}
	read1 := 0
	for _, fn := range regexp.MustCompile(`func (cmdEncryption\w+)\(`).FindAllStringSubmatch(goSource, -1) {
		read1 += len(declaredFlagNames(goFunctionBody(goSource, fn[1])))
	}
	read1 += len(providerFlagNames(goSource))
	if calls != read1 {
		t.Fatalf("encryption.go has %d flag declarations and the scan read %d of them", calls, read1)
	}
	echo := encryptionEchoFlags(read("ui/shared/src/encryption/encryptionCommands.ts"))
	if len(echo) < 12 {
		t.Fatalf("read only %d commands out of encryptionCommands.ts; an empty scan is not a clean one", len(echo))
	}
	external := func(source, call string) []*regexp.Regexp {
		return evidence(call, `source: "`+source+`"`)
	}
	policyExternal := `patchEncryptionPolicy\(\{ mode: "required", keyProvider: \{ external`
	setExternal := `setBackupSetEncryption\([^\n]*keyProvider: \{ external`
	probeExternal := `testEncryptionProvider\(\{ external`
	controls := map[string][]*regexp.Regexp{
		"policy --mode":                 evidence(`patchEncryptionPolicy\(\{ mode:`),
		"policy --suite":                evidence(`patchEncryptionPolicy\(\{ suite`),
		"policy --keep-previous":        evidence(`patchEncryptionPolicy\([^\n]*keepPrevious: true`),
		"policy --forget-previous":      evidence(`patchEncryptionPolicy\(\{ forgetPrevious:`),
		"policy --managed":              evidence(`patchEncryptionPolicy\(\{ mode: "required", keyProvider: \{ managed: true`),
		"policy --external-file":        external("file", policyExternal),
		"policy --external-env":         external("env", policyExternal),
		"policy --external-command":     external("command", policyExternal),
		"backup-set --mode":             evidence(`setBackupSetEncryption\(source, set, \{ mode`),
		"backup-set --reset":            evidence(`clearBackupSetEncryption\(`),
		"backup-set --keep-previous":    evidence(`setBackupSetEncryption\([^\n]*keepPrevious: true`),
		"backup-set --external-file":    external("file", setExternal),
		"backup-set --external-env":     external("env", setExternal),
		"backup-set --external-command": external("command", setExternal),
		"provider --external-file":      external("file", probeExternal),
		"provider --external-env":       external("env", probeExternal),
		"provider --external-command":   external("command", probeExternal),
		"key create --suite":            evidence(`createEncryptionKey\(suite\)`),
		"key rotate --suite":            evidence(`rotateEncryptionKey\(suite\)`),
		"key export --out":              evidence(`exportRecoveryBundle\(keyId`),
		"verify --medium":               evidence(`startDecryptVerify\(\{[^\n]*medium: copy\.medium`),
		"verify --allow-egress":         evidence(`startDecryptVerify\(\{[^\n]*acknowledgeEgress`),
		"reencrypt --suite":             evidence(`ReencryptDialog selector=\{\{ suite`),
		"reencrypt --key":               evidence(`selector=\{\{ key:`),
		"reencrypt --to":                evidence(`startReencrypt\(\{ \.\.\.selector, to \}\)`),
		"reencrypt --dry-run":           evidence(`planReencrypt\(`),
	}
	declared := map[string]terminalOnlyFlag{
		"provider --managed-key": {"the browser tests a declared external reference and draws no control for probing a managed key; the route accepts both", regexp.MustCompile(`managedKeyId`)},
		"provider --managed":     {"accepted by provider test and then refused, because it names no key to test; --managed-key is how a managed key is named", regexp.MustCompile(`testEncryptionProvider\([^\n]*managed: true`)},
		"backup-set --managed":   {"a set's own provider is an external reference on the screen; the managed key is the deployment's, and the set card never sends managed", regexp.MustCompile(`setBackupSetEncryption\([^\n]*managed: true`)},
		"key confirm --digest":   {"the browser confirms the newest export of a key and never asks for a digest, so confirming an older export is terminal-only", regexp.MustCompile(`keyConfirmCommand\([^()]*,|confirmRecoveryBundle\([^)]*,`)},
		"reencrypt --deprecated": {"the re-encrypt dialog selects by one suite or one key and has no way to select every deprecated suite at once", regexp.MustCompile(`deprecated: true`)},
		"reencrypt --from-local": {"the browser's re-encrypt dialog reads the old copy and has no way to ask for a write from the local copy (the API takes from_local)", regexp.MustCompile(`fromLocal|from_local|--from-local`)},
	}
	for _, g := range reverseFlagGaps(flags, echo, screenSources(t, root), controls, declared) {
		t.Error(g)
	}
}

func TestTheReverseFlagCheckCanFail_1559(t *testing.T) {
	goSrc := "var encryptionVerbs = map[string]func(args []string) int{\n\t\"policy\": cmdEncryptionPolicy,\n\t\"key\": cmdEncryptionKey,\n}\n" +
		"func cmdEncryptionPolicy(args []string) int {\n\tmode := fs.String(\"mode\", \"\", \"x\")\n\tfresh := fs.Bool(\"fresh\", false, \"x\")\n\tvar wait time.Duration\n\tfs.DurationVar(&wait, \"wait\", 0, \"x\")\n\tprov := declareEncryptionProviderFlags(fs)\n}\n" +
		"func cmdEncryptionKey(args []string) int {\n\tout := fs.String(\"out\", \"\", \"x\")\n\tif *out != \"\" && sub != \"export\" {\n\t}\n}\n" +
		"func declareEncryptionProviderFlags(fs *flag.FlagSet) encryptionProviderFlags {\n\treturn encryptionProviderFlags{\n\t\tmanaged: fs.Bool(\"managed\", false, \"x\"),\n\t}\n}\n"
	flags := encryptionFlagsByCommand(t, goSrc)
	if got := strings.Join(flags["policy"], ","); got != "mode,fresh,wait,managed" {
		t.Fatalf("policy flags read as %q", got)
	}
	if strings.Join(flags["key export"], ",") != "out" || len(flags["key list"]) != 0 {
		t.Fatalf("key flags read as %v", flags)
	}
	tsSrc := "function providerFlags(p) { return [\"--managed\"]; }\nfunction referenceFlags(r) { return [\"--external-file\"]; }\nexport function policyPatchCommand() { providerFlags(); return \"retnd encryption policy patch --mode x\"; }\nexport const providerTestCommand = () => \"retnd encryption provider test \" + referenceFlags();\nexport const keyExportCommand = () => \"retnd encryption key export --out x\";\n"
	echo := encryptionEchoFlags(tsSrc)
	if echo["policy"]["--external-file"] || !echo["policy"]["--managed"] || echo["provider"]["--managed"] || !echo["provider"]["--external-file"] {
		t.Fatalf("helper flags were read as %v", echo)
	}
	controls := map[string][]*regexp.Regexp{
		"policy --managed":      evidence(`managedIsPassed`),
		"policy --mode":         evidence(`modeIsPassed`),
		"policy --ghostcontrol": evidence(`x`),
	}
	declared := map[string]terminalOnlyFlag{
		"policy --wait":  {"x", regexp.MustCompile(`waitIsPassed`)},
		"policy --ghost": {"x", regexp.MustCompile(`never`)},
	}
	got := reverseFlagGaps(flags, echo, "waitIsPassed managedIsPassed", controls, declared)
	want := []string{
		"`encryption key export --out` has an echo but no screen call site is listed for it, and it is not declared terminal-only",
		"`encryption policy --fresh` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only",
		"`encryption policy --ghost` is declared terminal-only, and the binary has no such flag on that verb",
		"`encryption policy --ghostcontrol` is listed as a screen control, and the binary has no such flag on that verb",
		"`encryption policy --mode` is listed as a screen control, and no screen source matches modeIsPassed",
		"`encryption policy --wait` is declared terminal-only, and a screen now passes it (waitIsPassed); delete the declaration",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	unlisted := reverseFlagGaps(map[string][]string{"policy": {"managed"}}, echo, "", map[string][]*regexp.Regexp{}, map[string]terminalOnlyFlag{})
	if len(unlisted) != 1 || !strings.Contains(unlisted[0], "no screen call site is listed") {
		t.Fatalf("an echoed flag with no listed call site read as %v", unlisted)
	}
}
