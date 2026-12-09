package capslock_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/sunecosuri/capslock-review/internal/capslock"
)

func TestParseFileBaseFixture(t *testing.T) {
	snap, err := capslock.ParseFile(filepath.Join("..", "..", "testdata", "base.json"))
	if err != nil {
		t.Fatalf("ParseFile(base.json) unexpected error: %v", err)
	}

	if got, want := snap.Modules["example.com/extdep"], "v1.0.0"; got != want {
		t.Errorf("Modules[example.com/extdep] = %q, want %q", got, want)
	}

	wantPackages := []string{
		"example.com/extdep",
		"example.com/sampleapp",
		"example.com/sampleapp/helper",
	}
	if !slices.Equal(snap.Packages, wantPackages) {
		t.Errorf("Packages = %v, want %v", snap.Packages, wantPackages)
	}

	// base.json has 6 raw entries that aggregate into 4 (packageDir, capability) grants:
	// (example.com/sampleapp, FILES), (example.com/sampleapp/helper, FILES),
	// (example.com/sampleapp, NETWORK) x2 -> 1, (example.com/sampleapp, UNANALYZED) x2 -> 1.
	if got, want := len(snap.Grants), 4; got != want {
		t.Fatalf("len(Grants) = %d, want %d", got, want)
	}

	netGrant, ok := snap.Grants[capslock.GrantKey{
		PackageDir: "example.com/sampleapp",
		Capability: "NETWORK",
	}]
	if !ok {
		t.Fatal("missing (example.com/sampleapp, NETWORK) grant")
	}
	if !netGrant.Direct || netGrant.Transitive {
		t.Errorf("NETWORK grant Direct=%v Transitive=%v, want Direct=true Transitive=false", netGrant.Direct, netGrant.Transitive)
	}
	if got, want := len(netGrant.CallPaths), 2; got != want {
		t.Errorf("NETWORK CallPaths len = %d, want %d", got, want)
	}
	if len(netGrant.ViaPackages) != 0 {
		t.Errorf("NETWORK ViaPackages = %v, want empty", netGrant.ViaPackages)
	}

	filesGrant, ok := snap.Grants[capslock.GrantKey{
		PackageDir: "example.com/sampleapp",
		Capability: "FILES",
	}]
	if !ok {
		t.Fatal("missing (example.com/sampleapp, FILES) grant")
	}
	if filesGrant.Direct || !filesGrant.Transitive {
		t.Errorf("FILES grant Direct=%v Transitive=%v, want Direct=false Transitive=true", filesGrant.Direct, filesGrant.Transitive)
	}
	wantVia := []string{"example.com/extdep", "example.com/sampleapp/helper"}
	if !slices.Equal(filesGrant.ViaPackages, wantVia) {
		t.Errorf("FILES ViaPackages = %v, want %v", filesGrant.ViaPackages, wantVia)
	}
	// Verify flexInt64 parsed quoted line/column ("20", "30").
	if got := filesGrant.CallPaths[0].Steps[1].Site; got == nil || got.Line != 20 || got.Column != 30 {
		t.Errorf("FILES site = %+v, want line=20 column=30", got)
	}
}

func TestParseFileHeadAndPureFixtures(t *testing.T) {
	head, err := capslock.ParseFile(filepath.Join("..", "..", "testdata", "head.json"))
	if err != nil {
		t.Fatalf("ParseFile(head.json) unexpected error: %v", err)
	}
	envKey := capslock.GrantKey{
		PackageDir: "example.com/sampleapp",
		Capability: "MODIFY_SYSTEM_STATE/ENV",
	}
	envGrant, ok := head.Grants[envKey]
	if !ok {
		t.Fatalf("missing hierarchical capability %+v", envKey)
	}
	if !slices.Equal(envGrant.ViaPackages, []string{"example.com/extdep"}) {
		t.Errorf("ENV ViaPackages = %v, want [example.com/extdep]", envGrant.ViaPackages)
	}
	if !slices.Equal(envGrant.Functions, []string{"example.com/sampleapp.main"}) {
		t.Errorf("ENV Functions = %v, want [example.com/sampleapp.main]", envGrant.Functions)
	}

	execGrant, ok := head.Grants[capslock.GrantKey{
		PackageDir: "example.com/sampleapp",
		Capability: "EXEC",
	}]
	if !ok {
		t.Fatal("missing (example.com/sampleapp, EXEC) grant")
	}
	if !slices.Equal(execGrant.Functions, []string{"example.com/sampleapp.main"}) {
		t.Errorf("EXEC Functions = %v, want [example.com/sampleapp.main]", execGrant.Functions)
	}

	netGrant, ok := head.Grants[capslock.GrantKey{
		PackageDir: "example.com/sampleapp",
		Capability: "NETWORK",
	}]
	if !ok {
		t.Fatal("missing (example.com/sampleapp, NETWORK) grant")
	}
	wantNetFuncs := []string{"example.com/sampleapp.fetchStatus", "example.com/sampleapp.main"}
	if !slices.Equal(netGrant.Functions, wantNetFuncs) {
		t.Errorf("NETWORK Functions = %v, want %v", netGrant.Functions, wantNetFuncs)
	}

	pure, err := capslock.ParseFile(filepath.Join("..", "..", "testdata", "pure.json"))
	if err != nil {
		t.Fatalf("ParseFile(pure.json) unexpected error: %v", err)
	}
	if len(pure.Grants) != 0 {
		t.Errorf("pure.json Grants = %d, want 0", len(pure.Grants))
	}
	if !slices.Equal(pure.Packages, []string{"example.com/pureapp"}) {
		t.Errorf("pure.json Packages = %v, want [example.com/pureapp]", pure.Packages)
	}
}

func TestParseBytesToleratesSchemaEvolutionAndNumericSites(t *testing.T) {
	input := []byte(`{
		"futureTopLevelField": {"nested": true},
		"capabilityInfo": [
			{
				"packageName": "app",
				"packageDir": "example.com/app",
				"capability": "CAPABILITY_EXEC",
				"capabilityType": "CAPABILITY_TYPE_FUTURE_KIND",
				"futureEntryField": 123,
				"path": [
					{
						"name": "os/exec.Command",
						"package": "os/exec",
						"site": {"filename": "app.go", "line": 42, "column": 7}
					}
				]
			}
		]
	}`)

	snap, err := capslock.ParseBytes(input)
	if err != nil {
		t.Fatalf("ParseBytes unexpected error: %v", err)
	}
	grant, ok := snap.Grants[capslock.GrantKey{
		PackageDir: "example.com/app",
		Capability: "EXEC",
	}]
	if !ok {
		t.Fatal("expected fallback normalization from legacy capability field CAPABILITY_EXEC -> EXEC")
	}
	site := grant.CallPaths[0].Steps[0].Site
	if site == nil || site.Line != 42 || site.Column != 7 {
		t.Errorf("numeric site = %+v, want line=42 column=7", site)
	}
	if !slices.Equal(grant.Functions, []string{"os/exec.Command"}) {
		t.Errorf("fallback Functions = %v, want [os/exec.Command]", grant.Functions)
	}
}

func TestParseBytesRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{name: "invalid json", input: `{`},
		{name: "missing capability", input: `{"capabilityInfo":[{"packageDir":"example.com/a"}]}`},
		{name: "missing package", input: `{"capabilityInfo":[{"capabilityName":"EXEC"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := capslock.ParseBytes([]byte(tc.input)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestCallPathSignatureIgnoringTypeArgs(t *testing.T) {
	alias := capslock.CallPath{
		DepPath: "example.com/app.Load io/fs.ReadDir slices.SortFunc[[]os.DirEntry, os.DirEntry] (*os.rootFS).ReadDir$1",
		Steps: []capslock.CallStep{
			{Name: "example.com/app.Load", Package: "example.com/app"},
			{Name: "slices.SortFunc[[]os.DirEntry, os.DirEntry]", Package: "slices"},
		},
	}
	target := capslock.CallPath{
		DepPath: "example.com/app.Load io/fs.ReadDir slices.SortFunc[[]io/fs.DirEntry, io/fs.DirEntry] (*os.rootFS).ReadDir$1",
		Steps: []capslock.CallStep{
			{Name: "example.com/app.Load", Package: "example.com/app"},
			{Name: "slices.SortFunc[[]io/fs.DirEntry, io/fs.DirEntry]", Package: "slices"},
		},
	}
	if capslock.CallPathSignature(alias) == capslock.CallPathSignature(target) {
		t.Fatal("CallPathSignature must keep type argument spelling")
	}
	if capslock.CallPathSignatureIgnoringTypeArgs(alias) != capslock.CallPathSignatureIgnoringTypeArgs(target) {
		t.Fatalf("signatures ignoring type args differ:\n%q\n%q",
			capslock.CallPathSignatureIgnoringTypeArgs(alias), capslock.CallPathSignatureIgnoringTypeArgs(target))
	}

	other := target
	other.DepPath = "example.com/app.Load os/exec.Command"
	if capslock.CallPathSignatureIgnoringTypeArgs(other) == capslock.CallPathSignatureIgnoringTypeArgs(target) {
		t.Fatal("different call paths must keep different signatures")
	}

	withLiteralBrackets := capslock.CallPath{
		Steps: []capslock.CallStep{
			{Name: `example.com/app.Run[struct{ Tag string "a]b"; Raw string ` + "`c]d`" + `; Arr [']']byte /* ] */ }]`, Package: "example.com/app"},
		},
	}
	plain := capslock.CallPath{
		Steps: []capslock.CallStep{
			{Name: "example.com/app.Run[int]", Package: "example.com/app"},
		},
	}
	if capslock.CallPathSignatureIgnoringTypeArgs(withLiteralBrackets) != capslock.CallPathSignatureIgnoringTypeArgs(plain) {
		t.Fatalf("lexical bracket stripping failed:\n%q\n%q",
			capslock.CallPathSignatureIgnoringTypeArgs(withLiteralBrackets),
			capslock.CallPathSignatureIgnoringTypeArgs(plain))
	}

	malformed := capslock.CallPath{
		Steps: []capslock.CallStep{
			{Name: "example.com/app.Run[int", Package: "example.com/app"},
		},
	}
	if capslock.CallPathSignatureIgnoringTypeArgs(malformed) == capslock.CallPathSignatureIgnoringTypeArgs(plain) {
		t.Fatal("malformed unclosed bracket must fail closed and not match stripped signature")
	}
}
