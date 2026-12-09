package review

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sunecosuri/capslock-review/internal/capslock"
)

const maxTypeParseDepth = 64

type typeArgContext struct {
	basePackages map[string]struct{}
	baseModules  map[string]string
	headModules  map[string]string
}

func newTypeArgContext(base, head capslock.Snapshot) typeArgContext {
	basePkgs := make(map[string]struct{}, len(base.Packages))
	for _, p := range base.Packages {
		if p != "" {
			basePkgs[p] = struct{}{}
		}
	}
	return typeArgContext{
		basePackages: basePkgs,
		baseModules:  base.Modules,
		headModules:  head.Modules,
	}
}

// splitTypeArgOnlyPaths separates head-only call paths into genuinely new paths and paths that
// satisfy all strict type-argument-spelling demotion rules against a uniquely paired base-only
// call path. Any mismatch, ambiguity, or parse failure fails closed into genuine.
func splitTypeArgOnlyPaths(
	headPaths, basePaths []capslock.CallPath,
	ctx typeArgContext,
) (genuine, typeArgOnly []capslock.CallPath) {
	headOnly := diffCallPaths(headPaths, basePaths)
	if len(headOnly) == 0 {
		return nil, nil
	}
	baseOnly := diffCallPaths(basePaths, headPaths)
	if len(baseOnly) == 0 {
		return headOnly, nil
	}

	type indexedPath struct {
		idx    int
		path   capslock.CallPath
		parsed parsedCallPath
	}

	baseGroups := make(map[string][]indexedPath, len(baseOnly))
	for i, cp := range baseOnly {
		p, ok := parseCallPath(cp)
		if !ok || !p.hasTypeArgs {
			continue
		}
		baseGroups[p.strippedSig] = append(baseGroups[p.strippedSig], indexedPath{
			idx:    i,
			path:   cp,
			parsed: p,
		})
	}

	headGroups := make(map[string][]indexedPath, len(headOnly))
	for i, cp := range headOnly {
		p, ok := parseCallPath(cp)
		if !ok || !p.hasTypeArgs {
			continue
		}
		headGroups[p.strippedSig] = append(headGroups[p.strippedSig], indexedPath{
			idx:    i,
			path:   cp,
			parsed: p,
		})
	}

	demoted := make([]bool, len(headOnly))
	for sig, hGroup := range headGroups {
		if len(hGroup) != 1 {
			continue
		}
		bGroup := baseGroups[sig]
		if len(bGroup) != 1 {
			continue
		}
		if matchTypeArgOnlyPair(bGroup[0].path, bGroup[0].parsed, hGroup[0].path, hGroup[0].parsed, ctx) {
			demoted[hGroup[0].idx] = true
		}
	}

	for i, cp := range headOnly {
		if demoted[i] {
			typeArgOnly = append(typeArgOnly, cp)
		} else {
			genuine = append(genuine, cp)
		}
	}
	return genuine, typeArgOnly
}

type parsedCallPath struct {
	steps       []parsedStep
	strippedSig string
	hasTypeArgs bool
}

type parsedStep struct {
	pkg      string
	skeleton string
	argLists [][]typeNode
}

func parseCallPath(cp capslock.CallPath) (parsedCallPath, bool) {
	if len(cp.Steps) == 0 {
		return parsedCallPath{}, false
	}
	steps := make([]parsedStep, len(cp.Steps))
	var sig strings.Builder
	hasTypeArgs := false
	for i, s := range cp.Steps {
		ps, ok := parseStep(s)
		if !ok {
			return parsedCallPath{}, false
		}
		if len(ps.argLists) > 0 {
			hasTypeArgs = true
		}
		steps[i] = ps
		if i > 0 {
			sig.WriteByte('\x00')
		}
		sig.WriteString(ps.pkg)
		sig.WriteByte('|')
		sig.WriteString(ps.skeleton)
	}
	return parsedCallPath{
		steps:       steps,
		strippedSig: sig.String(),
		hasTypeArgs: hasTypeArgs,
	}, true
}

func parseStep(step capslock.CallStep) (parsedStep, bool) {
	name := step.Name
	var skel strings.Builder
	skel.Grow(len(name))
	var argLists [][]typeNode

	i := 0
	for i < len(name) {
		switch name[i] {
		case '[':
			end, ok := scanBalancedBracket(name, i)
			if !ok {
				return parsedStep{}, false
			}
			args, ok := parseTypeArgList(name[i+1 : end-1])
			if !ok {
				return parsedStep{}, false
			}
			argLists = append(argLists, args)
			skel.WriteByte('\x01')
			i = end
		case ']':
			return parsedStep{}, false
		case '"', '`', '\'':
			end, ok := scanLiteral(name, i)
			if !ok {
				return parsedStep{}, false
			}
			skel.WriteString(name[i:end])
			i = end
		case '/':
			if i+1 < len(name) && (name[i+1] == '/' || name[i+1] == '*') {
				end, ok := scanComment(name, i)
				if !ok {
					return parsedStep{}, false
				}
				skel.WriteString(name[i:end])
				i = end
				continue
			}
			skel.WriteByte(name[i])
			i++
		default:
			skel.WriteByte(name[i])
			i++
		}
	}

	return parsedStep{
		pkg:      step.Package,
		skeleton: skel.String(),
		argLists: argLists,
	}, true
}

func matchTypeArgOnlyPair(
	basePath capslock.CallPath,
	baseParsed parsedCallPath,
	headPath capslock.CallPath,
	headParsed parsedCallPath,
	ctx typeArgContext,
) bool {
	if len(baseParsed.steps) != len(headParsed.steps) || len(baseParsed.steps) == 0 {
		return false
	}
	if !baseParsed.hasTypeArgs || !headParsed.hasTypeArgs {
		return false
	}
	if !depPathsConsistentWithSteps(basePath, headPath) {
		return false
	}

	var leafPairs []leafPair
	for i := range baseParsed.steps {
		bs := baseParsed.steps[i]
		hs := headParsed.steps[i]
		if bs.pkg != hs.pkg || bs.skeleton != hs.skeleton {
			return false
		}
		if len(bs.argLists) != len(hs.argLists) {
			return false
		}
		if len(bs.argLists) == 0 && basePath.Steps[i].Name != headPath.Steps[i].Name {
			return false
		}
		if !siteFilenamesCompatible(basePath.Steps[i].Site, headPath.Steps[i].Site) {
			return false
		}
		for j := range bs.argLists {
			if len(bs.argLists[j]) != len(hs.argLists[j]) {
				return false
			}
			for k := range bs.argLists[j] {
				if !collectSkeletonAndLeaves(bs.argLists[j][k], hs.argLists[j][k], &leafPairs) {
					return false
				}
			}
		}
	}

	return validateLeafPairs(leafPairs, ctx)
}

func depPathsConsistentWithSteps(basePath, headPath capslock.CallPath) bool {
	if basePath.DepPath == headPath.DepPath {
		return true
	}
	return basePath.DepPath == joinStepNames(basePath.Steps) &&
		headPath.DepPath == joinStepNames(headPath.Steps)
}

func joinStepNames(steps []capslock.CallStep) string {
	if len(steps) == 0 {
		return ""
	}
	var b strings.Builder
	for i, s := range steps {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(s.Name)
	}
	return b.String()
}

func siteFilenamesCompatible(baseSite, headSite *capslock.Site) bool {
	if baseSite == nil || headSite == nil {
		return true
	}
	if baseSite.Filename == "" || headSite.Filename == "" {
		return true
	}
	return baseSite.Filename == headSite.Filename
}

type leafName struct {
	pkg   string
	ident string
}

type leafPair struct {
	base leafName
	head leafName
}

type pkgPair struct {
	a string
	b string
}

func unorderedPkgPair(p1, p2 string) pkgPair {
	if p1 <= p2 {
		return pkgPair{a: p1, b: p2}
	}
	return pkgPair{a: p2, b: p1}
}

func validateLeafPairs(pairs []leafPair, ctx typeArgContext) bool {
	diffCount := 0
	var singlePkgPair pkgPair
	hasPkgPair := false
	baseToHeadPkg := make(map[leafName]string)
	headToBasePkg := make(map[leafName]string)

	for _, lp := range pairs {
		if lp.base == lp.head {
			if lp.base.pkg != "" {
				if prev, exists := baseToHeadPkg[lp.base]; exists && prev != lp.head.pkg {
					return false
				}
				if prev, exists := headToBasePkg[lp.head]; exists && prev != lp.base.pkg {
					return false
				}
				baseToHeadPkg[lp.base] = lp.head.pkg
				headToBasePkg[lp.head] = lp.base.pkg
			}
			continue
		}

		diffCount++
		if isBuiltinAliasPair(lp.base, lp.head) {
			continue
		}

		if lp.base.pkg == "" || lp.head.pkg == "" {
			return false
		}
		if lp.base.ident != lp.head.ident {
			return false
		}

		if !packagesShareAllowedBoundary(lp.base.pkg, lp.head.pkg, ctx) {
			return false
		}

		pair := unorderedPkgPair(lp.base.pkg, lp.head.pkg)
		if !hasPkgPair {
			singlePkgPair = pair
			hasPkgPair = true
		} else if pair != singlePkgPair {
			return false
		}

		if prev, exists := baseToHeadPkg[lp.base]; exists && prev != lp.head.pkg {
			return false
		}
		if prev, exists := headToBasePkg[lp.head]; exists && prev != lp.base.pkg {
			return false
		}
		baseToHeadPkg[lp.base] = lp.head.pkg
		headToBasePkg[lp.head] = lp.base.pkg
	}

	return diffCount > 0
}

func isBuiltinAliasPair(a, b leafName) bool {
	if a.pkg != "" || b.pkg != "" {
		return false
	}
	switch {
	case (a.ident == "byte" && b.ident == "uint8") || (a.ident == "uint8" && b.ident == "byte"):
		return true
	case (a.ident == "rune" && b.ident == "int32") || (a.ident == "int32" && b.ident == "rune"):
		return true
	default:
		return false
	}
}

func packagesShareAllowedBoundary(pkgB, pkgH string, ctx typeArgContext) bool {
	stdB := capslock.IsStdlibPackage(pkgB)
	stdH := capslock.IsStdlibPackage(pkgH)
	if stdB && stdH {
		return true
	}
	if stdB != stdH {
		return false
	}

	if _, ok := ctx.basePackages[pkgB]; !ok {
		return false
	}
	if _, ok := ctx.basePackages[pkgH]; !ok {
		return false
	}

	baseModB := resolveModuleInMap(pkgB, ctx.baseModules)
	baseModH := resolveModuleInMap(pkgH, ctx.baseModules)
	if baseModB == "" || baseModB != baseModH {
		return false
	}

	unionModB, _, _ := resolveModule(pkgB, ctx.baseModules, ctx.headModules)
	unionModH, _, _ := resolveModule(pkgH, ctx.baseModules, ctx.headModules)
	if unionModB != baseModB || unionModH != baseModB {
		return false
	}
	return true
}

func resolveModuleInMap(pkgDir string, mods map[string]string) string {
	bestMod := ""
	for modPath := range mods {
		if modPath == "" {
			continue
		}
		if pkgDir == modPath || strings.HasPrefix(pkgDir, modPath+"/") {
			if len(modPath) > len(bestMod) {
				bestMod = modPath
			}
		}
	}
	return bestMod
}

type typeKind uint8

const (
	kindNamed typeKind = iota + 1
	kindPointer
	kindSlice
	kindArray
	kindMap
	kindChan
	kindFunc
	kindStruct
	kindInterface
	kindParen
)

type chanDir uint8

const (
	chanBoth chanDir = iota
	chanSend
	chanRecv
)

type typeNode struct {
	kind         typeKind
	leaf         leafName
	args         []typeNode
	elem         *typeNode
	arrayLen     string
	key          *typeNode
	val          *typeNode
	chanDir      chanDir
	params       []funcParam
	results      []funcParam
	resultParens bool
	fields       []structField
	ifaceElems   []ifaceElem
}

type funcParam struct {
	name     string
	variadic bool
	typ      typeNode
}

type structField struct {
	embedded bool
	names    []string
	typ      typeNode
	tag      string
}

type ifaceElem struct {
	isMethod bool
	name     string
	sig      *typeNode
	terms    []typeTerm
}

type typeTerm struct {
	tilde bool
	typ   typeNode
}

func collectSkeletonAndLeaves(a, b typeNode, out *[]leafPair) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case kindNamed:
		if len(a.args) != len(b.args) {
			return false
		}
		*out = append(*out, leafPair{base: a.leaf, head: b.leaf})
		for i := range a.args {
			if !collectSkeletonAndLeaves(a.args[i], b.args[i], out) {
				return false
			}
		}
		return true

	case kindPointer, kindSlice, kindParen:
		return collectSkeletonAndLeaves(*a.elem, *b.elem, out)

	case kindArray:
		if a.arrayLen != b.arrayLen {
			return false
		}
		return collectSkeletonAndLeaves(*a.elem, *b.elem, out)

	case kindMap:
		return collectSkeletonAndLeaves(*a.key, *b.key, out) &&
			collectSkeletonAndLeaves(*a.val, *b.val, out)

	case kindChan:
		if a.chanDir != b.chanDir {
			return false
		}
		return collectSkeletonAndLeaves(*a.elem, *b.elem, out)

	case kindFunc:
		if a.resultParens != b.resultParens ||
			len(a.params) != len(b.params) ||
			len(a.results) != len(b.results) {
			return false
		}
		for i := range a.params {
			if a.params[i].name != b.params[i].name || a.params[i].variadic != b.params[i].variadic {
				return false
			}
			if !collectSkeletonAndLeaves(a.params[i].typ, b.params[i].typ, out) {
				return false
			}
		}
		for i := range a.results {
			if a.results[i].name != b.results[i].name || a.results[i].variadic != b.results[i].variadic {
				return false
			}
			if !collectSkeletonAndLeaves(a.results[i].typ, b.results[i].typ, out) {
				return false
			}
		}
		return true

	case kindStruct:
		if len(a.fields) != len(b.fields) {
			return false
		}
		for i := range a.fields {
			af, bf := a.fields[i], b.fields[i]
			if af.embedded != bf.embedded || af.tag != bf.tag || len(af.names) != len(bf.names) {
				return false
			}
			for j := range af.names {
				if af.names[j] != bf.names[j] {
					return false
				}
			}
			if !collectSkeletonAndLeaves(af.typ, bf.typ, out) {
				return false
			}
		}
		return true

	case kindInterface:
		if len(a.ifaceElems) != len(b.ifaceElems) {
			return false
		}
		for i := range a.ifaceElems {
			ae, be := a.ifaceElems[i], b.ifaceElems[i]
			if ae.isMethod != be.isMethod {
				return false
			}
			if ae.isMethod {
				if ae.name != be.name {
					return false
				}
				if !collectSkeletonAndLeaves(*ae.sig, *be.sig, out) {
					return false
				}
				continue
			}
			if len(ae.terms) != len(be.terms) {
				return false
			}
			for j := range ae.terms {
				if ae.terms[j].tilde != be.terms[j].tilde {
					return false
				}
				if !collectSkeletonAndLeaves(ae.terms[j].typ, be.terms[j].typ, out) {
					return false
				}
			}
		}
		return true

	default:
		return false
	}
}

type tokKind uint8

const (
	tokEOF tokKind = iota
	tokLBrack
	tokRBrack
	tokLParen
	tokRParen
	tokLBrace
	tokRBrace
	tokComma
	tokSemi
	tokStar
	tokArrow
	tokEllipsis
	tokTilde
	tokPipe
	tokString
	tokChar
	tokInt
	tokWord
)

type typeToken struct {
	kind          tokKind
	text          string
	newlineBefore bool
}

func lexTypeExpr(src string) ([]typeToken, bool) {
	var tokens []typeToken
	i := 0
	nlBefore := false
	for i < len(src) {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			if c == '\n' {
				nlBefore = true
			}
			i++
			continue
		}
		if c == '/' && i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '*') {
			end, ok := scanComment(src, i)
			if !ok {
				return nil, false
			}
			if strings.ContainsRune(src[i:end], '\n') {
				nlBefore = true
			}
			i = end
			continue
		}

		emit := func(kind tokKind, text string) {
			tokens = append(tokens, typeToken{kind: kind, text: text, newlineBefore: nlBefore})
			nlBefore = false
		}

		switch c {
		case '[':
			emit(tokLBrack, "[")
			i++
		case ']':
			emit(tokRBrack, "]")
			i++
		case '(':
			emit(tokLParen, "(")
			i++
		case ')':
			emit(tokRParen, ")")
			i++
		case '{':
			emit(tokLBrace, "{")
			i++
		case '}':
			emit(tokRBrace, "}")
			i++
		case ',':
			emit(tokComma, ",")
			i++
		case ';':
			emit(tokSemi, ";")
			i++
		case '*':
			emit(tokStar, "*")
			i++
		case '~':
			emit(tokTilde, "~")
			i++
		case '|':
			emit(tokPipe, "|")
			i++
		case '<':
			if i+1 < len(src) && src[i+1] == '-' {
				emit(tokArrow, "<-")
				i += 2
				continue
			}
			return nil, false
		case '.':
			if i+2 < len(src) && src[i+1] == '.' && src[i+2] == '.' {
				emit(tokEllipsis, "...")
				i += 3
				continue
			}
			return nil, false
		case '"', '`':
			end, ok := scanLiteral(src, i)
			if !ok {
				return nil, false
			}
			lit := src[i:end]
			if _, err := strconv.Unquote(lit); err != nil {
				return nil, false
			}
			emit(tokString, lit)
			i = end
		case '\'':
			end, ok := scanLiteral(src, i)
			if !ok {
				return nil, false
			}
			lit := src[i:end]
			if _, err := strconv.Unquote(lit); err != nil {
				return nil, false
			}
			emit(tokChar, lit)
			i = end
		default:
			r, _ := utf8.DecodeRuneInString(src[i:])
			if r == utf8.RuneError && !utf8.ValidString(src[i:]) {
				return nil, false
			}
			if unicode.IsLetter(r) || r == '_' || (c >= '0' && c <= '9') {
				end := scanWordOrPath(src, i)
				word := src[i:end]
				if c >= '0' && c <= '9' && !strings.ContainsAny(word, "./") {
					if _, err := strconv.ParseInt(word, 0, 64); err != nil {
						return nil, false
					}
					emit(tokInt, word)
				} else {
					emit(tokWord, word)
				}
				i = end
				continue
			}
			return nil, false
		}
	}
	tokens = append(tokens, typeToken{kind: tokEOF, newlineBefore: nlBefore})
	return tokens, true
}

func scanWordOrPath(src string, start int) int {
	i := start
	for i < len(src) {
		c := src[i]
		if c == '.' && i+2 < len(src) && src[i+1] == '.' && src[i+2] == '.' {
			break
		}
		if c == '/' && i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '*') {
			break
		}
		if c < utf8.RuneSelf {
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
				c == '_' || c == '.' || c == '/' || c == '-' || c == '+' || c == '~' {
				i++
				continue
			}
			break
		}
		r, size := utf8.DecodeRuneInString(src[i:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			i += size
			continue
		}
		break
	}
	return i
}

type typeParser struct {
	tokens []typeToken
	pos    int
	depth  int
}

func parseTypeArgList(inner string) ([]typeNode, bool) {
	tokens, ok := lexTypeExpr(inner)
	if !ok {
		return nil, false
	}
	p := &typeParser{tokens: tokens}
	args, ok := p.parseTypeList(tokEOF)
	if !ok || len(args) == 0 {
		return nil, false
	}
	if p.cur().kind != tokEOF {
		return nil, false
	}
	return args, true
}

func (p *typeParser) cur() typeToken {
	if p.pos >= len(p.tokens) {
		return typeToken{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *typeParser) peek(offset int) typeToken {
	idx := p.pos + offset
	if idx < 0 || idx >= len(p.tokens) {
		return typeToken{kind: tokEOF}
	}
	return p.tokens[idx]
}

func (p *typeParser) next() typeToken {
	tok := p.cur()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *typeParser) parseTypeList(stop tokKind) ([]typeNode, bool) {
	if p.cur().kind == stop {
		return nil, false
	}
	var list []typeNode
	for {
		t, ok := p.parseType()
		if !ok {
			return nil, false
		}
		list = append(list, t)
		if p.cur().kind != tokComma {
			break
		}
		p.next()
	}
	return list, true
}

func (p *typeParser) parseType() (typeNode, bool) {
	if p.depth >= maxTypeParseDepth {
		return typeNode{}, false
	}
	p.depth++
	defer func() { p.depth-- }()

	tok := p.cur()
	switch tok.kind {
	case tokStar:
		p.next()
		elem, ok := p.parseType()
		if !ok {
			return typeNode{}, false
		}
		return typeNode{kind: kindPointer, elem: &elem}, true

	case tokLBrack:
		p.next()
		if p.cur().kind == tokRBrack {
			p.next()
			elem, ok := p.parseType()
			if !ok {
				return typeNode{}, false
			}
			return typeNode{kind: kindSlice, elem: &elem}, true
		}
		lenTok := p.cur()
		if lenTok.kind != tokInt && lenTok.kind != tokChar {
			return typeNode{}, false
		}
		p.next()
		if p.cur().kind != tokRBrack {
			return typeNode{}, false
		}
		p.next()
		elem, ok := p.parseType()
		if !ok {
			return typeNode{}, false
		}
		return typeNode{kind: kindArray, arrayLen: lenTok.text, elem: &elem}, true

	case tokArrow:
		p.next()
		if p.cur().kind != tokWord || p.cur().text != "chan" {
			return typeNode{}, false
		}
		p.next()
		elem, ok := p.parseType()
		if !ok {
			return typeNode{}, false
		}
		return typeNode{kind: kindChan, chanDir: chanRecv, elem: &elem}, true

	case tokLParen:
		p.next()
		inner, ok := p.parseType()
		if !ok {
			return typeNode{}, false
		}
		if p.cur().kind != tokRParen {
			return typeNode{}, false
		}
		p.next()
		return typeNode{kind: kindParen, elem: &inner}, true

	case tokWord:
		switch tok.text {
		case "map":
			return p.parseMapType()
		case "chan":
			return p.parseChanType()
		case "func":
			p.next()
			return p.parseSignature()
		case "struct":
			return p.parseStructType()
		case "interface":
			return p.parseInterfaceType()
		default:
			return p.parseNamedOrGenericType()
		}

	default:
		return typeNode{}, false
	}
}

func (p *typeParser) parseMapType() (typeNode, bool) {
	p.next()
	if p.cur().kind != tokLBrack {
		return typeNode{}, false
	}
	p.next()
	key, ok := p.parseType()
	if !ok {
		return typeNode{}, false
	}
	if p.cur().kind != tokRBrack {
		return typeNode{}, false
	}
	p.next()
	val, ok := p.parseType()
	if !ok {
		return typeNode{}, false
	}
	return typeNode{kind: kindMap, key: &key, val: &val}, true
}

func (p *typeParser) parseChanType() (typeNode, bool) {
	p.next()
	dir := chanBoth
	if p.cur().kind == tokArrow {
		dir = chanSend
		p.next()
	}
	elem, ok := p.parseType()
	if !ok {
		return typeNode{}, false
	}
	return typeNode{kind: kindChan, chanDir: dir, elem: &elem}, true
}

func (p *typeParser) parseNamedOrGenericType() (typeNode, bool) {
	tok := p.next()
	if tok.kind != tokWord {
		return typeNode{}, false
	}
	pkg, ident, ok := splitNamedType(tok.text)
	if !ok {
		return typeNode{}, false
	}
	node := typeNode{
		kind: kindNamed,
		leaf: leafName{pkg: pkg, ident: ident},
	}
	if p.cur().kind == tokLBrack {
		p.next()
		args, ok := p.parseTypeList(tokRBrack)
		if !ok || p.cur().kind != tokRBrack {
			return typeNode{}, false
		}
		p.next()
		node.args = args
	}
	return node, true
}

func (p *typeParser) parseSignature() (typeNode, bool) {
	if p.cur().kind != tokLParen {
		return typeNode{}, false
	}
	params, ok := p.parseParamList(true)
	if !ok {
		return typeNode{}, false
	}
	var results []funcParam
	resultParens := false
	if p.cur().kind == tokLParen {
		resultParens = true
		results, ok = p.parseParamList(false)
		if !ok {
			return typeNode{}, false
		}
	} else if canStartType(p.cur()) {
		resType, ok := p.parseType()
		if !ok {
			return typeNode{}, false
		}
		results = []funcParam{{typ: resType}}
	}
	return typeNode{
		kind:         kindFunc,
		params:       params,
		results:      results,
		resultParens: resultParens,
	}, true
}

func (p *typeParser) parseParamList(allowVariadic bool) ([]funcParam, bool) {
	if p.cur().kind != tokLParen {
		return nil, false
	}
	p.next()
	if p.cur().kind == tokRParen {
		p.next()
		return nil, true
	}

	type rawParam struct {
		name      string
		maybeName string
		variadic  bool
		hasType   bool
		typ       typeNode
	}

	var raw []rawParam
	sawNamed := false
	sawUnnamedOnly := false

	for {
		tok := p.cur()
		switch {
		case tok.kind == tokEllipsis:
			if !allowVariadic {
				return nil, false
			}
			p.next()
			t, ok := p.parseType()
			if !ok {
				return nil, false
			}
			raw = append(raw, rawParam{variadic: true, hasType: true, typ: t})
			sawUnnamedOnly = true

		case isPlainIdentToken(tok) && (p.peek(1).kind == tokComma || p.peek(1).kind == tokRParen):
			p.next()
			raw = append(raw, rawParam{maybeName: tok.text})

		case isPlainIdentToken(tok) && p.peek(1).kind == tokEllipsis:
			if !allowVariadic {
				return nil, false
			}
			p.next()
			p.next()
			t, ok := p.parseType()
			if !ok {
				return nil, false
			}
			raw = append(raw, rawParam{name: tok.text, variadic: true, hasType: true, typ: t})
			sawNamed = true

		case isPlainIdentToken(tok) && canStartType(p.peek(1)) && !(p.peek(1).kind == tokLBrack && p.isGenericArgsBracket(1)):
			p.next()
			t, ok := p.parseType()
			if !ok {
				return nil, false
			}
			raw = append(raw, rawParam{name: tok.text, hasType: true, typ: t})
			sawNamed = true

		default:
			t, ok := p.parseType()
			if !ok {
				return nil, false
			}
			raw = append(raw, rawParam{hasType: true, typ: t})
			sawUnnamedOnly = true
		}

		if p.cur().kind == tokComma {
			p.next()
			if p.cur().kind == tokRParen {
				break
			}
			continue
		}
		break
	}

	if p.cur().kind != tokRParen {
		return nil, false
	}
	p.next()

	if sawNamed && sawUnnamedOnly {
		return nil, false
	}

	out := make([]funcParam, len(raw))
	if sawNamed {
		var curType *typeNode
		for i := len(raw) - 1; i >= 0; i-- {
			r := raw[i]
			if r.variadic && (i != len(raw)-1 || (i > 0 && !raw[i-1].hasType)) {
				return nil, false
			}
			if r.hasType {
				if r.name == "" {
					return nil, false
				}
				t := r.typ
				curType = &t
				out[i] = funcParam{name: r.name, variadic: r.variadic, typ: r.typ}
				continue
			}
			if curType == nil {
				return nil, false
			}
			out[i] = funcParam{name: r.maybeName, typ: *curType}
		}
		return out, true
	}

	for i, r := range raw {
		if r.variadic && i != len(raw)-1 {
			return nil, false
		}
		if r.hasType {
			out[i] = funcParam{variadic: r.variadic, typ: r.typ}
			continue
		}
		out[i] = funcParam{
			typ: typeNode{kind: kindNamed, leaf: leafName{ident: r.maybeName}},
		}
	}
	return out, true
}

func (p *typeParser) parseStructType() (typeNode, bool) {
	p.next()
	if p.cur().kind != tokLBrace {
		return typeNode{}, false
	}
	p.next()

	var fields []structField
	for p.cur().kind != tokRBrace {
		if p.cur().kind == tokEOF {
			return typeNode{}, false
		}
		if p.cur().kind == tokSemi {
			p.next()
			continue
		}
		field, ok := p.parseStructField()
		if !ok {
			return typeNode{}, false
		}
		fields = append(fields, field)

		if p.cur().kind == tokSemi {
			p.next()
		} else if p.cur().kind != tokRBrace && !p.cur().newlineBefore {
			return typeNode{}, false
		}
	}
	p.next()
	return typeNode{kind: kindStruct, fields: fields}, true
}

func (p *typeParser) parseStructField() (structField, bool) {
	tok := p.cur()
	var field structField

	switch {
	case tok.kind == tokStar:
		p.next()
		inner, ok := p.parseNamedOrGenericType()
		if !ok {
			return structField{}, false
		}
		field = structField{embedded: true, typ: typeNode{kind: kindPointer, elem: &inner}}

	case isPlainIdentToken(tok):
		next := p.peek(1)
		switch {
		case next.kind == tokSemi || next.kind == tokRBrace || next.kind == tokString || next.newlineBefore:
			inner, ok := p.parseNamedOrGenericType()
			if !ok {
				return structField{}, false
			}
			field = structField{embedded: true, typ: inner}
		case next.kind == tokLBrack && p.isGenericArgsBracket(1):
			inner, ok := p.parseNamedOrGenericType()
			if !ok {
				return structField{}, false
			}
			field = structField{embedded: true, typ: inner}
		case next.kind == tokComma:
			var names []string
			for {
				if !isPlainIdentToken(p.cur()) {
					return structField{}, false
				}
				names = append(names, p.next().text)
				if p.cur().kind != tokComma {
					break
				}
				p.next()
			}
			typ, ok := p.parseType()
			if !ok {
				return structField{}, false
			}
			field = structField{names: names, typ: typ}
		default:
			name := p.next().text
			typ, ok := p.parseType()
			if !ok {
				return structField{}, false
			}
			field = structField{names: []string{name}, typ: typ}
		}

	case tok.kind == tokWord && !isTypeKeyword(tok.text):
		inner, ok := p.parseNamedOrGenericType()
		if !ok {
			return structField{}, false
		}
		field = structField{embedded: true, typ: inner}

	default:
		return structField{}, false
	}

	if p.cur().kind == tokString && !p.cur().newlineBefore {
		field.tag = p.next().text
	}
	return field, true
}

func (p *typeParser) parseInterfaceType() (typeNode, bool) {
	p.next()
	if p.cur().kind != tokLBrace {
		return typeNode{}, false
	}
	p.next()

	var elems []ifaceElem
	for p.cur().kind != tokRBrace {
		if p.cur().kind == tokEOF {
			return typeNode{}, false
		}
		if p.cur().kind == tokSemi {
			p.next()
			continue
		}
		elem, ok := p.parseInterfaceElem()
		if !ok {
			return typeNode{}, false
		}
		elems = append(elems, elem)

		if p.cur().kind == tokSemi {
			p.next()
		} else if p.cur().kind != tokRBrace && !p.cur().newlineBefore {
			return typeNode{}, false
		}
	}
	p.next()
	return typeNode{kind: kindInterface, ifaceElems: elems}, true
}

func (p *typeParser) parseInterfaceElem() (ifaceElem, bool) {
	if isPlainIdentToken(p.cur()) && p.peek(1).kind == tokLParen {
		name := p.next().text
		sig, ok := p.parseSignature()
		if !ok {
			return ifaceElem{}, false
		}
		return ifaceElem{isMethod: true, name: name, sig: &sig}, true
	}

	var terms []typeTerm
	for {
		tilde := false
		if p.cur().kind == tokTilde {
			tilde = true
			p.next()
		}
		typ, ok := p.parseType()
		if !ok {
			return ifaceElem{}, false
		}
		terms = append(terms, typeTerm{tilde: tilde, typ: typ})
		if p.cur().kind != tokPipe {
			break
		}
		p.next()
	}
	return ifaceElem{terms: terms}, true
}

func (p *typeParser) isGenericArgsBracket(brackOffset int) bool {
	openIdx := p.pos + brackOffset
	if openIdx >= len(p.tokens) || p.tokens[openIdx].kind != tokLBrack {
		return false
	}
	if openIdx+1 < len(p.tokens) && p.tokens[openIdx+1].kind == tokRBrack {
		return false
	}
	depth := 1
	i := openIdx + 1
	for i < len(p.tokens) && depth > 0 {
		switch p.tokens[i].kind {
		case tokLBrack:
			depth++
		case tokRBrack:
			depth--
		case tokEOF:
			return false
		}
		i++
	}
	if depth != 0 {
		return false
	}
	if i >= len(p.tokens) {
		return true
	}
	after := p.tokens[i]
	return after.newlineBefore || !canStartType(after)
}

func canStartType(tok typeToken) bool {
	switch tok.kind {
	case tokStar, tokLBrack, tokArrow, tokLParen, tokWord:
		return true
	default:
		return false
	}
}

func isTypeKeyword(s string) bool {
	switch s {
	case "map", "chan", "func", "struct", "interface":
		return true
	default:
		return false
	}
}

func isGoKeyword(s string) bool {
	switch s {
	case "break", "case", "chan", "const", "continue",
		"default", "defer", "else", "fallthrough", "for",
		"func", "go", "goto", "if", "import",
		"interface", "map", "package", "range", "return",
		"select", "struct", "switch", "type", "var":
		return true
	default:
		return false
	}
}

func isPlainIdentToken(tok typeToken) bool {
	return tok.kind == tokWord && isGoIdent(tok.text) && !isGoKeyword(tok.text)
}

func isGoIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' {
				return false
			}
		} else {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
				return false
			}
		}
	}
	return true
}

func splitNamedType(word string) (pkg, ident string, ok bool) {
	if word == "" || isGoKeyword(word) {
		return "", "", false
	}
	dot := strings.LastIndexByte(word, '.')
	if dot < 0 {
		if !isGoIdent(word) {
			return "", "", false
		}
		return "", word, true
	}
	pkg = word[:dot]
	ident = word[dot+1:]
	if !isGoIdent(ident) || isGoKeyword(ident) {
		return "", "", false
	}
	if !isValidImportPath(pkg) {
		return "", "", false
	}
	return pkg, ident, true
}

func isValidImportPath(pkg string) bool {
	if pkg == "" || pkg[0] == '/' || pkg[len(pkg)-1] == '/' {
		return false
	}
	for seg := range strings.SplitSeq(pkg, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		if seg[0] == '.' || seg[len(seg)-1] == '.' {
			return false
		}
	}
	return true
}

func scanBalancedBracket(s string, start int) (int, bool) {
	depth := 1
	i := start + 1
	for i < len(s) && depth > 0 {
		switch s[i] {
		case '[':
			depth++
			i++
		case ']':
			depth--
			i++
		case '"', '`', '\'':
			end, ok := scanLiteral(s, i)
			if !ok {
				return 0, false
			}
			i = end
		case '/':
			if i+1 < len(s) && (s[i+1] == '/' || s[i+1] == '*') {
				end, ok := scanComment(s, i)
				if !ok {
					return 0, false
				}
				i = end
				continue
			}
			i++
		default:
			i++
		}
	}
	if depth != 0 {
		return 0, false
	}
	return i, true
}

func scanLiteral(s string, start int) (int, bool) {
	quote := s[start]
	if quote == '`' {
		end := strings.IndexByte(s[start+1:], '`')
		if end < 0 {
			return 0, false
		}
		return start + 1 + end + 1, true
	}
	i := start + 1
	for i < len(s) {
		c := s[i]
		if c == '\n' {
			return 0, false
		}
		if c == '\\' {
			if i+1 >= len(s) {
				return 0, false
			}
			i += 2
			continue
		}
		if c == quote {
			return i + 1, true
		}
		i++
	}
	return 0, false
}

func scanComment(s string, start int) (int, bool) {
	if s[start+1] == '/' {
		nl := strings.IndexByte(s[start+2:], '\n')
		if nl < 0 {
			return len(s), true
		}
		return start + 2 + nl + 1, true
	}
	end := strings.Index(s[start+2:], "*/")
	if end < 0 {
		return 0, false
	}
	return start + 2 + end + 2, true
}

func demotedNewFunctions(grantNewFuncs []string, demotedPaths []capslock.CallPath) []string {
	if len(grantNewFuncs) == 0 || len(demotedPaths) == 0 {
		return nil
	}
	demotedNames := make(map[string]struct{})
	for _, cp := range demotedPaths {
		for _, step := range cp.Steps {
			if step.Name != "" {
				demotedNames[step.Name] = struct{}{}
			}
		}
	}
	var out []string
	for _, fn := range grantNewFuncs {
		if _, ok := demotedNames[fn]; ok {
			out = append(out, fn)
		}
	}
	return out
}
