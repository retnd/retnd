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
	flagDeclaration  = regexp.MustCompile(`(\w+) :?= fs\.(?:Bool|String|Int)\("([a-z-]+)"`)
	providerFlagBody = regexp.MustCompile(`(?s)func declareEncryptionProviderFlags\(.*?\n\}`)
	keyFlagScope     = regexp.MustCompile(`\*(\w+) != "" && sub != "(\w+)"(?: && sub != "(\w+)")?`)
	commandVerb      = regexp.MustCompile(`retnd encryption ((?:key )?[a-z][a-z-]*)`)
	flagToken        = regexp.MustCompile(`--[a-z][a-z-]*`)
	stripLineComment = regexp.MustCompile(`(?m)^\s*//.*$`)
	stripBlockComent = regexp.MustCompile(`(?s)/\*.*?\*/`)
)

type terminalOnlyFlag struct {
	reason string
	screen *regexp.Regexp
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

func providerFlagNames(src string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`fs\.(?:Bool|String)\("([a-z-]+)"`).FindAllStringSubmatch(providerFlagBody.FindString(src), -1) {
		out = append(out, m[1])
	}
	return out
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
		names := map[string]string{}
		var declared []string
		for _, d := range flagDeclaration.FindAllStringSubmatch(body, -1) {
			names[d[1]] = d[2]
			declared = append(declared, d[2])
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
	helperFlags := map[string]bool{}
	for _, f := range flagToken.FindAllString(units[0], -1) {
		helperFlags[f] = true
	}
	out := map[string]map[string]bool{}
	for _, unit := range units[1:] {
		verbs := commandVerb.FindAllStringSubmatch(unit, -1)
		if len(verbs) == 0 {
			continue
		}
		flags := map[string]bool{}
		for _, f := range flagToken.FindAllString(unit, -1) {
			flags[f] = true
		}
		if strings.Contains(unit, "providerFlags(") || strings.Contains(unit, "referenceFlags(") {
			for f := range helperFlags {
				flags[f] = true
			}
		}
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

func reverseFlagGaps(flags map[string][]string, echo map[string]map[string]bool, screenSources string, declared map[string]terminalOnlyFlag) []string {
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
			decl, isDeclared := declared[key]
			switch {
			case !isDeclared && !echoed["--"+name]:
				out = append(out, "`encryption "+key+"` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only")
			case isDeclared && decl.screen.MatchString(screenSources):
				out = append(out, "`encryption "+key+"` is declared terminal-only, and a screen now passes it ("+decl.screen.String()+"); delete the declaration")
			}
		}
	}
	for key := range declared {
		if !seen[key] {
			out = append(out, "`encryption "+key+"` is declared terminal-only, and the binary has no such flag on that verb")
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
	flags := encryptionFlagsByCommand(t, read("core/cmd/retnd/encryption.go"))
	total := 0
	for _, names := range flags {
		total += len(names)
	}
	if len(flags) < 14 || total < 40 {
		t.Fatalf("read %d commands and %d flags out of encryption.go; an empty scan is not a clean one", len(flags), total)
	}
	echo := encryptionEchoFlags(read("ui/shared/src/encryption/encryptionCommands.ts"))
	if len(echo) < 12 {
		t.Fatalf("read only %d commands out of encryptionCommands.ts; an empty scan is not a clean one", len(echo))
	}
	declared := map[string]terminalOnlyFlag{
		"provider --managed-key": {"the browser tests a declared external reference and draws no control for probing a managed key; the route accepts both", regexp.MustCompile(`managedKeyId`)},
		"key confirm --digest":   {"the browser confirms the newest export of a key and never asks for a digest, so confirming an older export is terminal-only", regexp.MustCompile(`keyConfirmCommand\([^()]*,`)},
		"reencrypt --from-local": {"the browser's re-encrypt dialog reads the old copy and has no way to ask for a write from the local copy (the API takes from_local)", regexp.MustCompile(`fromLocal|from_local|--from-local`)},
	}
	for _, g := range reverseFlagGaps(flags, echo, screenSources(t, root), declared) {
		t.Error(g)
	}
}

func TestTheReverseFlagCheckCanFail_1559(t *testing.T) {
	goSrc := "var encryptionVerbs = map[string]func(args []string) int{\n\t\"policy\": cmdEncryptionPolicy,\n\t\"key\": cmdEncryptionKey,\n}\n" +
		"func cmdEncryptionPolicy(args []string) int {\n\tmode := fs.String(\"mode\", \"\", \"x\")\n\tfresh := fs.Bool(\"fresh\", false, \"x\")\n\tprov := declareEncryptionProviderFlags(fs)\n}\n" +
		"func cmdEncryptionKey(args []string) int {\n\tout := fs.String(\"out\", \"\", \"x\")\n\tif *out != \"\" && sub != \"export\" {\n\t}\n}\n" +
		"func declareEncryptionProviderFlags(fs *flag.FlagSet) encryptionProviderFlags {\n\treturn encryptionProviderFlags{\n\t\tmanaged: fs.Bool(\"managed\", false, \"x\"),\n\t}\n}\n"
	flags := encryptionFlagsByCommand(t, goSrc)
	if got := strings.Join(flags["policy"], ","); got != "mode,fresh,managed" {
		t.Fatalf("policy flags read as %q", got)
	}
	if strings.Join(flags["key export"], ",") != "out" || len(flags["key list"]) != 0 {
		t.Fatalf("key flags read as %v", flags)
	}
	tsSrc := "const helper = [\"--managed\"];\nexport function policyPatchCommand() { providerFlags(); return \"retnd encryption policy patch --mode x\"; }\nexport const keyExportCommand = () => \"retnd encryption key export --out x\";\n"
	echo := encryptionEchoFlags(tsSrc)
	declared := map[string]terminalOnlyFlag{
		"policy --mode":  {"x", regexp.MustCompile(`modeIsPassed`)},
		"policy --ghost": {"x", regexp.MustCompile(`never`)},
	}
	got := reverseFlagGaps(flags, echo, "modeIsPassed", declared)
	want := []string{
		"`encryption policy --fresh` has no control: encryptionCommands.ts never echoes it for that verb, and it is not declared terminal-only",
		"`encryption policy --ghost` is declared terminal-only, and the binary has no such flag on that verb",
		"`encryption policy --mode` is declared terminal-only, and a screen now passes it (modeIsPassed); delete the declaration",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
