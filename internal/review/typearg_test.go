package review_test

import (
	"slices"
	"testing"

	"github.com/sunecosuri/capslock-review/internal/capslock"
	"github.com/sunecosuri/capslock-review/internal/config"
	"github.com/sunecosuri/capslock-review/internal/review"
)

func makeGenericPath(steps ...capslock.CallStep) capslock.CallPath {
	dep := ""
	for i, s := range steps {
		if i > 0 {
			dep += " "
		}
		dep += s.Name
	}
	return capslock.CallPath{
		DepPath: dep,
		Steps:   steps,
	}
}

func makeSnapshotWithGrant(
	key capslock.GrantKey,
	pkgs []string,
	mods map[string]string,
	funcs []string,
	paths ...capslock.CallPath,
) capslock.Snapshot {
	return capslock.Snapshot{
		Packages: pkgs,
		Modules:  mods,
		Grants: map[capslock.GrantKey]capslock.Grant{
			key: {
				PackageName: "app",
				Transitive:  true,
				Functions:   funcs,
				CallPaths:   paths,
			},
		},
	}
}

func TestTypeArgDemotionSpec(t *testing.T) {
	key := capslock.GrantKey{PackageDir: "example.com/app", Capability: "FILES"}

	stepCall := func(name, pkg string) capslock.CallStep {
		return capslock.CallStep{Name: name, Package: pkg}
	}
	stepWithFile := func(name, pkg, filename string, line int64) capslock.CallStep {
		return capslock.CallStep{
			Name:    name,
			Package: pkg,
			Site:    &capslock.Site{Filename: filename, Line: line, Column: 1},
		}
	}

	t.Run("stdlib alias spelling fluctuation is demoted", func(t *testing.T) {
		basePath := makeGenericPath(
			stepCall("example.com/app.Load", "example.com/app"),
			stepCall("slices.SortFunc[[]os.DirEntry, os.DirEntry]", "slices"),
			stepCall("(*os.rootFS).ReadDir$1", "os"),
		)
		headPath := makeGenericPath(
			stepCall("example.com/app.Load", "example.com/app"),
			stepCall("slices.SortFunc[[]io/fs.DirEntry, io/fs.DirEntry]", "slices"),
			stepCall("(*os.rootFS).ReadDir$1", "os"),
		)

		report := review.Analyze(
			makeSnapshotWithGrant(key, nil, nil, nil, basePath),
			makeSnapshotWithGrant(key, nil, nil, nil, headPath),
			config.Default(),
		)
		if len(report.NewPaths) != 0 {
			t.Fatalf("NewPaths = %+v, want none", report.NewPaths)
		}
		if len(report.TypeArgOnlyPaths) != 1 || len(report.TypeArgOnlyPaths[0].CallPaths) != 1 {
			t.Fatalf("TypeArgOnlyPaths = %+v, want 1 demoted path", report.TypeArgOnlyPaths)
		}
	})

	t.Run("pure addition with surviving base path is not demoted", func(t *testing.T) {
		localPath := makeGenericPath(
			stepCall("example.com/app.Run", "example.com/app"),
			stepCall("(*example.com/store.Store[example.com/store.Local]).Save", "example.com/store"),
			stepCall("os.WriteFile", "os"),
		)
		remotePath := makeGenericPath(
			stepCall("example.com/app.Run", "example.com/app"),
			stepCall("(*example.com/store.Store[example.com/store.Remote]).Save", "example.com/store"),
			stepCall("os.WriteFile", "os"),
		)
		baseStd := makeGenericPath(
			stepCall("example.com/app.Run", "example.com/app"),
			stepCall("(*example.com/store.Store[os.DirEntry]).Save", "example.com/store"),
			stepCall("os.WriteFile", "os"),
		)
		headStdAdded := makeGenericPath(
			stepCall("example.com/app.Run", "example.com/app"),
			stepCall("(*example.com/store.Store[io/fs.DirEntry]).Save", "example.com/store"),
			stepCall("os.WriteFile", "os"),
		)

		for _, tc := range []struct {
			name      string
			basePaths []capslock.CallPath
			headPaths []capslock.CallPath
		}{
			{
				name:      "Store[Local] survives and Store[Remote] added",
				basePaths: []capslock.CallPath{localPath},
				headPaths: []capslock.CallPath{localPath, remotePath},
			},
			{
				name:      "stdlib alias path added while original base path survives",
				basePaths: []capslock.CallPath{baseStd},
				headPaths: []capslock.CallPath{baseStd, headStdAdded},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				report := review.Analyze(
					makeSnapshotWithGrant(key, nil, nil, nil, tc.basePaths...),
					makeSnapshotWithGrant(key, nil, nil, nil, tc.headPaths...),
					config.Default(),
				)
				if len(report.TypeArgOnlyPaths) != 0 {
					t.Fatalf("TypeArgOnlyPaths = %+v, want none", report.TypeArgOnlyPaths)
				}
				if len(report.NewPaths) != 1 || len(report.NewPaths[0].CallPaths) != 1 {
					t.Fatalf("NewPaths = %+v, want 1 genuine new path", report.NewPaths)
				}
			})
		}
	})

	t.Run("stdlib to non-stdlib crossing is not demoted", func(t *testing.T) {
		basePath := makeGenericPath(
			stepCall("example.com/app.Load", "example.com/app"),
			stepCall("slices.SortFunc[[]io/fs.DirEntry, io/fs.DirEntry]", "slices"),
		)
		headPath := makeGenericPath(
			stepCall("example.com/app.Load", "example.com/app"),
			stepCall("slices.SortFunc[[]example.com/evil.DirEntry, example.com/evil.DirEntry]", "slices"),
		)
		base := makeSnapshotWithGrant(
			key,
			[]string{"example.com/evil"},
			map[string]string{"example.com/evil": "v1.0.0"},
			nil,
			basePath,
		)
		head := makeSnapshotWithGrant(
			key,
			[]string{"example.com/evil"},
			map[string]string{"example.com/evil": "v1.0.0"},
			nil,
			headPath,
		)

		report := review.Analyze(base, head, config.Default())
		if len(report.TypeArgOnlyPaths) != 0 {
			t.Fatalf("TypeArgOnlyPaths = %+v, want none", report.TypeArgOnlyPaths)
		}
		if len(report.NewPaths) != 1 {
			t.Fatalf("NewPaths = %+v, want 1", report.NewPaths)
		}
	})

	t.Run("builtin byte/uint8 and rune/int32 aliases are demoted", func(t *testing.T) {
		cases := []struct {
			name    string
			baseArg string
			headArg string
		}{
			{name: "byte to uint8", baseArg: "[]byte", headArg: "[]uint8"},
			{name: "uint8 to byte", baseArg: "[16]uint8", headArg: "[16]byte"},
			{name: "rune to int32", baseArg: "map[string]rune", headArg: "map[string]int32"},
			{name: "int32 to rune", baseArg: "chan<- int32", headArg: "chan<- rune"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				basePath := makeGenericPath(stepCall("example.com/app.Copy["+tc.baseArg+"]", "example.com/app"))
				headPath := makeGenericPath(stepCall("example.com/app.Copy["+tc.headArg+"]", "example.com/app"))
				report := review.Analyze(
					makeSnapshotWithGrant(key, nil, nil, nil, basePath),
					makeSnapshotWithGrant(key, nil, nil, nil, headPath),
					config.Default(),
				)
				if len(report.NewPaths) != 0 {
					t.Fatalf("NewPaths = %+v, want none", report.NewPaths)
				}
				if len(report.TypeArgOnlyPaths) != 1 {
					t.Fatalf("TypeArgOnlyPaths = %+v, want 1", report.TypeArgOnlyPaths)
				}
			})
		}
	})

	t.Run("any versus empty interface has different skeleton and is not demoted", func(t *testing.T) {
		basePath := makeGenericPath(stepCall("example.com/app.Box[any]", "example.com/app"))
		headPath := makeGenericPath(stepCall("example.com/app.Box[interface{}]", "example.com/app"))
		report := review.Analyze(
			makeSnapshotWithGrant(key, nil, nil, nil, basePath),
			makeSnapshotWithGrant(key, nil, nil, nil, headPath),
			config.Default(),
		)
		if len(report.TypeArgOnlyPaths) != 0 || len(report.NewPaths) != 1 {
			t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 1 and 0", len(report.NewPaths), len(report.TypeArgOnlyPaths))
		}
	})

	t.Run("arity mismatch is not demoted", func(t *testing.T) {
		basePath := makeGenericPath(stepCall("example.com/app.F[os.DirEntry]", "example.com/app"))
		headPath := makeGenericPath(stepCall("example.com/app.F[io/fs.DirEntry, os.DirEntry]", "example.com/app"))
		report := review.Analyze(
			makeSnapshotWithGrant(key, nil, nil, nil, basePath),
			makeSnapshotWithGrant(key, nil, nil, nil, headPath),
			config.Default(),
		)
		if len(report.TypeArgOnlyPaths) != 0 || len(report.NewPaths) != 1 {
			t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 1 and 0", len(report.NewPaths), len(report.TypeArgOnlyPaths))
		}
	})

	t.Run("ambiguous groups with multiple candidates stay in NewPaths", func(t *testing.T) {
		pBase1 := makeGenericPath(stepCall("slices.SortFunc[[]os.DirEntry]", "slices"))
		pBase2 := makeGenericPath(stepCall("slices.SortFunc[[]os.FileInfo]", "slices"))
		pHead1 := makeGenericPath(stepCall("slices.SortFunc[[]io/fs.DirEntry]", "slices"))
		pHead2 := makeGenericPath(stepCall("slices.SortFunc[[]io/fs.FileInfo]", "slices"))

		cases := []struct {
			name      string
			basePaths []capslock.CallPath
			headPaths []capslock.CallPath
			wantNew   int
		}{
			{
				name:      "2 baseOnly and 2 headOnly in same group",
				basePaths: []capslock.CallPath{pBase1, pBase2},
				headPaths: []capslock.CallPath{pHead1, pHead2},
				wantNew:   2,
			},
			{
				name:      "2 baseOnly and 1 headOnly in same group",
				basePaths: []capslock.CallPath{pBase1, pBase2},
				headPaths: []capslock.CallPath{pHead1},
				wantNew:   1,
			},
			{
				name:      "1 baseOnly and 2 headOnly in same group",
				basePaths: []capslock.CallPath{pBase1},
				headPaths: []capslock.CallPath{pHead1, pHead2},
				wantNew:   2,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				report := review.Analyze(
					makeSnapshotWithGrant(key, nil, nil, nil, tc.basePaths...),
					makeSnapshotWithGrant(key, nil, nil, nil, tc.headPaths...),
					config.Default(),
				)
				if len(report.TypeArgOnlyPaths) != 0 {
					t.Fatalf("TypeArgOnlyPaths = %+v, want none", report.TypeArgOnlyPaths)
				}
				if len(report.NewPaths) != 1 || len(report.NewPaths[0].CallPaths) != tc.wantNew {
					t.Fatalf("NewPaths = %+v, want %d paths", report.NewPaths, tc.wantNew)
				}
			})
		}
	})

	t.Run("Site.Filename mismatch prevents demotion while matching or omitted Site allows it", func(t *testing.T) {
		mismatchBase := makeGenericPath(
			stepWithFile("slices.SortFunc[[]os.DirEntry]", "slices", "a.go", 10),
		)
		mismatchHead := makeGenericPath(
			stepWithFile("slices.SortFunc[[]io/fs.DirEntry]", "slices", "b.go", 10),
		)
		reportMismatch := review.Analyze(
			makeSnapshotWithGrant(key, nil, nil, nil, mismatchBase),
			makeSnapshotWithGrant(key, nil, nil, nil, mismatchHead),
			config.Default(),
		)
		if len(reportMismatch.TypeArgOnlyPaths) != 0 || len(reportMismatch.NewPaths) != 1 {
			t.Fatalf("filename mismatch: NewPaths=%d TypeArgOnly=%d, want 1 and 0",
				len(reportMismatch.NewPaths), len(reportMismatch.TypeArgOnlyPaths))
		}

		sameFileHead := makeGenericPath(
			stepWithFile("slices.SortFunc[[]io/fs.DirEntry]", "slices", "a.go", 99),
		)
		reportSame := review.Analyze(
			makeSnapshotWithGrant(key, nil, nil, nil, mismatchBase),
			makeSnapshotWithGrant(key, nil, nil, nil, sameFileHead),
			config.Default(),
		)
		if len(reportSame.NewPaths) != 0 || len(reportSame.TypeArgOnlyPaths) != 1 {
			t.Fatalf("same filename with shifted line: NewPaths=%d TypeArgOnly=%d, want 0 and 1",
				len(reportSame.NewPaths), len(reportSame.TypeArgOnlyPaths))
		}

		emptySiteHead := makeGenericPath(
			stepCall("slices.SortFunc[[]io/fs.DirEntry]", "slices"),
		)
		reportEmptySite := review.Analyze(
			makeSnapshotWithGrant(key, nil, nil, nil, mismatchBase),
			makeSnapshotWithGrant(key, nil, nil, nil, emptySiteHead),
			config.Default(),
		)
		if len(reportEmptySite.NewPaths) != 0 || len(reportEmptySite.TypeArgOnlyPaths) != 1 {
			t.Fatalf("nil site on one side: NewPaths=%d TypeArgOnly=%d, want 0 and 1",
				len(reportEmptySite.NewPaths), len(reportEmptySite.TypeArgOnlyPaths))
		}
	})

	t.Run("package boundary guard for non-stdlib modules", func(t *testing.T) {
		t.Run("same base module with both packages in base.Packages is demoted", func(t *testing.T) {
			basePath := makeGenericPath(stepCall("example.com/app.Use[example.com/ext/v1.Item]", "example.com/app"))
			headPath := makeGenericPath(stepCall("example.com/app.Use[example.com/ext/internal.Item]", "example.com/app"))
			pkgs := []string{"example.com/ext/v1", "example.com/ext/internal"}
			mods := map[string]string{"example.com/ext": "v1.0.0"}

			report := review.Analyze(
				makeSnapshotWithGrant(key, pkgs, mods, nil, basePath),
				makeSnapshotWithGrant(key, pkgs, mods, nil, headPath),
				config.Default(),
			)
			if len(report.NewPaths) != 0 || len(report.TypeArgOnlyPaths) != 1 {
				t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 0 and 1", len(report.NewPaths), len(report.TypeArgOnlyPaths))
			}
		})

		t.Run("type from newly added module in head is not demoted", func(t *testing.T) {
			basePath := makeGenericPath(stepCall("example.com/app.Use[example.com/ext/a.Item]", "example.com/app"))
			headPath := makeGenericPath(stepCall("example.com/app.Use[example.com/newmod/a.Item]", "example.com/app"))
			base := makeSnapshotWithGrant(
				key,
				[]string{"example.com/ext/a"},
				map[string]string{"example.com/ext": "v1.0.0"},
				nil,
				basePath,
			)
			head := makeSnapshotWithGrant(
				key,
				[]string{"example.com/ext/a", "example.com/newmod/a"},
				map[string]string{"example.com/ext": "v1.0.0", "example.com/newmod": "v1.0.0"},
				nil,
				headPath,
			)

			report := review.Analyze(base, head, config.Default())
			if len(report.TypeArgOnlyPaths) != 0 || len(report.NewPaths) != 1 {
				t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 1 and 0", len(report.NewPaths), len(report.TypeArgOnlyPaths))
			}
		})

		t.Run("package moved into newly added submodule in head is not demoted", func(t *testing.T) {
			basePath := makeGenericPath(stepCall("example.com/app.Use[example.com/ext/a.Item]", "example.com/app"))
			headPath := makeGenericPath(stepCall("example.com/app.Use[example.com/ext/sub/b.Item]", "example.com/app"))
			pkgs := []string{"example.com/ext/a", "example.com/ext/sub/b"}
			base := makeSnapshotWithGrant(
				key,
				pkgs,
				map[string]string{"example.com/ext": "v1.0.0"},
				nil,
				basePath,
			)
			head := makeSnapshotWithGrant(
				key,
				pkgs,
				map[string]string{"example.com/ext": "v1.0.0", "example.com/ext/sub": "v0.1.0"},
				nil,
				headPath,
			)

			report := review.Analyze(base, head, config.Default())
			if len(report.TypeArgOnlyPaths) != 0 || len(report.NewPaths) != 1 {
				t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 1 and 0", len(report.NewPaths), len(report.TypeArgOnlyPaths))
			}
		})

		t.Run("different base modules are not demoted", func(t *testing.T) {
			basePath := makeGenericPath(stepCall("example.com/app.Use[example.com/modA/pkg.Item]", "example.com/app"))
			headPath := makeGenericPath(stepCall("example.com/app.Use[example.com/modB/pkg.Item]", "example.com/app"))
			pkgs := []string{"example.com/modA/pkg", "example.com/modB/pkg"}
			mods := map[string]string{"example.com/modA": "v1.0.0", "example.com/modB": "v1.0.0"}

			report := review.Analyze(
				makeSnapshotWithGrant(key, pkgs, mods, nil, basePath),
				makeSnapshotWithGrant(key, pkgs, mods, nil, headPath),
				config.Default(),
			)
			if len(report.TypeArgOnlyPaths) != 0 || len(report.NewPaths) != 1 {
				t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 1 and 0", len(report.NewPaths), len(report.TypeArgOnlyPaths))
			}
		})

		t.Run("packages absent from ModuleInfo fail closed", func(t *testing.T) {
			basePath := makeGenericPath(stepCall("example.com/app.Use[example.com/mainmod/a.Item]", "example.com/app"))
			headPath := makeGenericPath(stepCall("example.com/app.Use[example.com/mainmod/b.Item]", "example.com/app"))
			pkgs := []string{"example.com/mainmod/a", "example.com/mainmod/b"}

			report := review.Analyze(
				makeSnapshotWithGrant(key, pkgs, nil, nil, basePath),
				makeSnapshotWithGrant(key, pkgs, nil, nil, headPath),
				config.Default(),
			)
			if len(report.TypeArgOnlyPaths) != 0 || len(report.NewPaths) != 1 {
				t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 1 and 0", len(report.NewPaths), len(report.TypeArgOnlyPaths))
			}
		})

		t.Run("dotted package paths like gopkg.in/yaml.v3 parse cleanly", func(t *testing.T) {
			basePath := makeGenericPath(stepCall("example.com/app.Use[gopkg.in/yaml.v3.Node]", "example.com/app"))
			headPath := makeGenericPath(stepCall("example.com/app.Use[gopkg.in/yaml.v3/internal.Node]", "example.com/app"))
			pkgs := []string{"gopkg.in/yaml.v3", "gopkg.in/yaml.v3/internal"}
			mods := map[string]string{"gopkg.in/yaml.v3": "v3.0.1"}

			report := review.Analyze(
				makeSnapshotWithGrant(key, pkgs, mods, nil, basePath),
				makeSnapshotWithGrant(key, pkgs, mods, nil, headPath),
				config.Default(),
			)
			if len(report.NewPaths) != 0 || len(report.TypeArgOnlyPaths) != 1 {
				t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 0 and 1", len(report.NewPaths), len(report.TypeArgOnlyPaths))
			}
		})
	})

	t.Run("complex type skeletons, lexical literals/comments, and fail-closed parse errors", func(t *testing.T) {
		demotedCases := []struct {
			name     string
			baseName string
			headName string
		}{
			{
				name:     "nested generic, pointer, map, chan, func, struct with tag containing bracket, interface",
				baseName: `example.com/app.Run[*map[string]chan<- func(a, b os.DirEntry, rest ...[]byte) (struct{ Data []byte "a]b"; Raw string ` + "`c]d`" + `; os.DirEntry }, error), interface{ Read([4]byte) (int, error); ~os.FileMode | ~int }, example.com/app.Box[os.DirEntry]]`,
				headName: `example.com/app.Run[*map[string]chan<- func(a, b io/fs.DirEntry, rest ...[]uint8) (struct{ Data []uint8 "a]b"; Raw string ` + "`c]d`" + `; io/fs.DirEntry }, error), interface{ Read([4]uint8) (int, error); ~io/fs.FileMode | ~int }, example.com/app.Box[io/fs.DirEntry]]`,
			},
			{
				name:     "rune literal bracket and block comment containing bracket",
				baseName: `example.com/app.Run[/* ] */ [']']byte, os.DirEntry]`,
				headName: `example.com/app.Run[[']']uint8, io/fs.DirEntry]`,
			},
			{
				name:     "reversed direction of single unordered package pair",
				baseName: `example.com/app.Run[os.DirEntry, io/fs.FileInfo]`,
				headName: `example.com/app.Run[io/fs.DirEntry, os.FileInfo]`,
			},
		}
		for _, tc := range demotedCases {
			t.Run("demoted/"+tc.name, func(t *testing.T) {
				report := review.Analyze(
					makeSnapshotWithGrant(key, nil, nil, nil, makeGenericPath(stepCall(tc.baseName, "example.com/app"))),
					makeSnapshotWithGrant(key, nil, nil, nil, makeGenericPath(stepCall(tc.headName, "example.com/app"))),
					config.Default(),
				)
				if len(report.NewPaths) != 0 || len(report.TypeArgOnlyPaths) != 1 {
					t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 0 and 1", len(report.NewPaths), len(report.TypeArgOnlyPaths))
				}
			})
		}

		rejectedCases := []struct {
			name     string
			baseName string
			headName string
		}{
			{
				name:     "array length differs",
				baseName: "example.com/app.Run[[16]byte]",
				headName: "example.com/app.Run[[32]uint8]",
			},
			{
				name:     "chan direction differs",
				baseName: "example.com/app.Run[chan<- os.DirEntry]",
				headName: "example.com/app.Run[<-chan io/fs.DirEntry]",
			},
			{
				name:     "struct tag differs",
				baseName: `example.com/app.Run[struct{ E os.DirEntry "a" }]`,
				headName: `example.com/app.Run[struct{ E io/fs.DirEntry "b" }]`,
			},
			{
				name:     "struct field name differs",
				baseName: `example.com/app.Run[struct{ A os.DirEntry }]`,
				headName: `example.com/app.Run[struct{ B io/fs.DirEntry }]`,
			},
			{
				name:     "closure suffix differs",
				baseName: "example.com/app.Run[os.DirEntry]$1",
				headName: "example.com/app.Run[io/fs.DirEntry]$2",
			},
			{
				name:     "thunk vs bound suffix differs",
				baseName: "(*example.com/app.S[os.DirEntry]).M$thunk",
				headName: "(*example.com/app.S[io/fs.DirEntry]).M$bound",
			},
			{
				name:     "pointer vs value receiver differs",
				baseName: "(*example.com/app.S[os.DirEntry]).M",
				headName: "(example.com/app.S[io/fs.DirEntry]).M",
			},
			{
				name:     "qualification presence differs",
				baseName: "example.com/app.Run[os.DirEntry]",
				headName: "example.com/app.Run[DirEntry]",
			},
			{
				name:     "trailing identifier differs",
				baseName: "example.com/app.Run[os.DirEntry]",
				headName: "example.com/app.Run[io/fs.FileInfo]",
			},
			{
				name:     "multiple unordered package pairs in one path",
				baseName: "example.com/app.Run[os.DirEntry, encoding/json.SyntaxError]",
				headName: "example.com/app.Run[io/fs.DirEntry, encoding/xml.SyntaxError]",
			},
			{
				name:     "same (pkgB, Ident) splits into unchanged and changed pkgH",
				baseName: "example.com/app.Run[os.DirEntry, os.DirEntry]",
				headName: "example.com/app.Run[os.DirEntry, io/fs.DirEntry]",
			},
			{
				name:     "unclosed bracket fails closed",
				baseName: "example.com/app.Run[os.DirEntry",
				headName: "example.com/app.Run[io/fs.DirEntry",
			},
			{
				name:     "empty type argument list fails closed",
				baseName: "example.com/app.Run[]",
				headName: "example.com/app.Run[os.DirEntry]",
			},
			{
				name:     "unterminated string literal fails closed",
				baseName: `example.com/app.Run[struct{ X string "unterminated }]`,
				headName: `example.com/app.Run[struct{ X string "unterminated2 }]`,
			},
			{
				name:     "comment-only difference with zero leaf diffs fails closed",
				baseName: "example.com/app.Run[os.DirEntry]",
				headName: "example.com/app.Run[/* comment */ os.DirEntry]",
			},
		}
		for _, tc := range rejectedCases {
			t.Run("rejected/"+tc.name, func(t *testing.T) {
				report := review.Analyze(
					makeSnapshotWithGrant(key, nil, nil, nil, makeGenericPath(stepCall(tc.baseName, "example.com/app"))),
					makeSnapshotWithGrant(key, nil, nil, nil, makeGenericPath(stepCall(tc.headName, "example.com/app"))),
					config.Default(),
				)
				if len(report.TypeArgOnlyPaths) != 0 || len(report.NewPaths) != 1 {
					t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 1 and 0", len(report.NewPaths), len(report.TypeArgOnlyPaths))
				}
			})
		}
	})

	t.Run("step Package mismatch and inconsistent DepPath fail closed", func(t *testing.T) {
		pkgMismatchBase := makeGenericPath(stepCall("slices.SortFunc[[]os.DirEntry]", "slices"))
		pkgMismatchHead := makeGenericPath(stepCall("slices.SortFunc[[]io/fs.DirEntry]", "example.com/slices"))
		reportPkg := review.Analyze(
			makeSnapshotWithGrant(key, nil, nil, nil, pkgMismatchBase),
			makeSnapshotWithGrant(key, nil, nil, nil, pkgMismatchHead),
			config.Default(),
		)
		if len(reportPkg.TypeArgOnlyPaths) != 0 || len(reportPkg.NewPaths) != 1 {
			t.Fatalf("package mismatch: NewPaths=%d TypeArgOnly=%d, want 1 and 0",
				len(reportPkg.NewPaths), len(reportPkg.TypeArgOnlyPaths))
		}

		badDepBase := capslock.CallPath{
			DepPath: "slices.SortFunc[[]os.DirEntry] extra.Hidden[os.DirEntry]",
			Steps:   []capslock.CallStep{stepCall("slices.SortFunc[[]os.DirEntry]", "slices")},
		}
		badDepHead := capslock.CallPath{
			DepPath: "slices.SortFunc[[]io/fs.DirEntry] extra.Hidden[example.com/evil.DirEntry]",
			Steps:   []capslock.CallStep{stepCall("slices.SortFunc[[]io/fs.DirEntry]", "slices")},
		}
		reportDep := review.Analyze(
			makeSnapshotWithGrant(key, nil, nil, nil, badDepBase),
			makeSnapshotWithGrant(key, nil, nil, nil, badDepHead),
			config.Default(),
		)
		if len(reportDep.TypeArgOnlyPaths) != 0 || len(reportDep.NewPaths) != 1 {
			t.Fatalf("inconsistent DepPath: NewPaths=%d TypeArgOnly=%d, want 1 and 0",
				len(reportDep.NewPaths), len(reportDep.TypeArgOnlyPaths))
		}
	})

	t.Run("TypeArgOnlyPaths NewFunctions contains only functions from demoted paths", func(t *testing.T) {
		demotedBase := makeGenericPath(
			stepCall("example.com/app.Sort[os.DirEntry]", "example.com/app"),
			stepCall("os.ReadDir", "os"),
		)
		demotedHead := makeGenericPath(
			stepCall("example.com/app.Sort[io/fs.DirEntry]", "example.com/app"),
			stepCall("os.ReadDir", "os"),
		)
		genuineHead := makeGenericPath(
			stepCall("example.com/app.RealNew", "example.com/app"),
			stepCall("os.WriteFile", "os"),
		)

		base := makeSnapshotWithGrant(
			key,
			nil,
			nil,
			[]string{"example.com/app.Sort[os.DirEntry]"},
			demotedBase,
		)
		head := makeSnapshotWithGrant(
			key,
			nil,
			nil,
			[]string{"example.com/app.RealNew", "example.com/app.Sort[io/fs.DirEntry]"},
			demotedHead,
			genuineHead,
		)

		report := review.Analyze(base, head, config.Default())
		if len(report.NewPaths) != 1 || len(report.TypeArgOnlyPaths) != 1 {
			t.Fatalf("got NewPaths=%d TypeArgOnly=%d, want 1 and 1", len(report.NewPaths), len(report.TypeArgOnlyPaths))
		}
		wantDemotedFuncs := []string{"example.com/app.Sort[io/fs.DirEntry]"}
		if !slices.Equal(report.TypeArgOnlyPaths[0].NewFunctions, wantDemotedFuncs) {
			t.Errorf("TypeArgOnlyPaths[0].NewFunctions = %v, want %v",
				report.TypeArgOnlyPaths[0].NewFunctions, wantDemotedFuncs)
		}
	})
}
