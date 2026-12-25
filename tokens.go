package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var sepRe = regexp.MustCompile("[\\\\/]+")

var winRootRe = regexp.MustCompile("^[A-Za-z]:")

// The rest of a matched path. It must START with a separator: a token matches
// a whole path segment or nothing (see Token.sub for the end-of-path case).
var restText = "(?P<rest>(?:(?:\\\\\\\\|[\\\\/])(?:\\\\\\\\|[\\\\/]|[^\\s\"'`,;<>|?*\\r\\n])*)?)"

// In JSON text the rest may contain escaped backslashes (a \\ pair is one
// separator) but stops at any OTHER escape. A path quoted inside a JSON string
// -- "cmd": "cd \"C:\\Users\\Bob\\proj\" && ls" -- ends at the \" : consuming
// that backslash as a separator would drop it and leave a bare quote, i.e. an
// invalid JSON line (P3).
var restJSON = "(?P<rest>(?:(?:\\\\\\\\|/)(?:\\\\\\\\|[^\"\\\\\\r\\n])*)?)"

// ----- path helpers -----

// segSplit splits a path into its kind and segments. Kinds:
//
//	"win"   drive-letter path (C:\Users\Bob), or a relative path with a windows hint
//	"unc"   \\server\share\... (the leading \\ is part of the kind, not a segment)
//	"posix" everything else
func segSplit(p, hint string) (string, []string) {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "\"")
	kind := ""
	if strings.HasPrefix(p, "\\\\") {
		kind = "unc"
	} else if winRootRe.MatchString(p) {
		kind = "win"
	} else if strings.HasPrefix(p, "/") {
		kind = "posix"
	} else if hint == "windows" {
		kind = "win"
	} else {
		kind = "posix"
	}
	parts := sepRe.Split(p, -1)
	segs := []string{}
	for _, s := range parts {
		if s != "" {
			segs = append(segs, s)
		}
	}
	return kind, segs
}

func renderPath(kind string, segs []string, isJSON bool) string {
	switch kind {
	case "win", "unc":
		sep, lead := "\\", "\\\\"
		if isJSON {
			sep, lead = "\\\\", "\\\\\\\\"
		}
		if kind == "unc" {
			return lead + strings.Join(segs, sep)
		}
		return strings.Join(segs, sep)
	}
	return "/" + strings.Join(segs, "/")
}

// ----- token -----
type Token struct {
	name, src, srcOS, dst string
	reText, reJSON        *regexp.Regexp
}

// tokenForms lists every spelling of a source path that can appear in a file:
//
//	windows  C:\Users\Bob, C:\\Users\\Bob (JSON-escaped), C:/Users/Bob, and the
//	         Git-Bash / MSYS spelling /c/Users/Bob (matching is case-insensitive,
//	         so /C/Users/Bob too)
//	unc      \\nas\share, \\\\nas\\share (JSON-escaped), //nas/share -- the
//	         leading slashes are part of the form, so they are consumed by a match
//	         instead of being left in front of the rewritten path
//	posix    /Users/bob
func tokenForms(src, srcOS string) []string {
	kind, segs := segSplit(src, srcOS)
	formset := map[string]bool{}
	switch kind {
	case "win":
		formset[strings.Join(segs, "\\")] = true
		formset[strings.Join(segs, "\\\\")] = true
		formset[strings.Join(segs, "/")] = true
		if len(segs) > 0 && len(segs[0]) == 2 && segs[0][1] == ':' {
			gb := append([]string{strings.ToLower(segs[0][:1])}, segs[1:]...)
			formset["/"+strings.Join(gb, "/")] = true
		}
	case "unc":
		formset["\\\\"+strings.Join(segs, "\\")] = true
		formset["\\\\\\\\"+strings.Join(segs, "\\\\")] = true
		formset["//"+strings.Join(segs, "/")] = true
	default:
		formset["/"+strings.Join(segs, "/")] = true
	}
	forms := []string{}
	for f := range formset {
		forms = append(forms, f)
	}
	sort.Slice(forms, func(i, j int) bool {
		if len(forms[i]) != len(forms[j]) {
			return len(forms[i]) > len(forms[j])
		}
		return forms[i] < forms[j]
	})
	return forms
}

func newToken(name, src, srcOS, dst string) *Token {
	t := &Token{name: name, src: src, srcOS: srcOS, dst: dst}
	if src == "" || dst == "" {
		return t
	}
	alts := []string{}
	for _, f := range tokenForms(src, srcOS) {
		alts = append(alts, regexp.QuoteMeta(f))
	}
	alt := "(?i)(?:" + strings.Join(alts, "|") + ")"
	t.reText = regexp.MustCompile(alt + restText)
	t.reJSON = regexp.MustCompile(alt + restJSON)
	return t
}

// segmentContinues reports whether text[i] continues the path segment that
// ends just before it -- i.e. a token matched only PART of a name, as the
// token C:\Users\Bob does inside C:\Users\Bobby. A '.' continues the segment
// only when a name character follows ("Bob.old" vs a sentence ending "Bob.").
//
// Residual: whitespace ends a match, because prose ("files in C:\Users\Bob are")
// is far more common than one user name extending another by a space
// ("Bob" and "Bob Smith" on the same source machine).
func segmentContinues(text string, i int) bool {
	if i >= len(text) {
		return false
	}
	c := text[i]
	switch {
	case c >= 0x80, c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		return true
	case strings.IndexByte("_-~$#%+@&=!", c) >= 0:
		return true
	case c == '.':
		return segmentContinues(text, i+1)
	}
	return false
}

func (t *Token) sub(text string, isJSON bool) string {
	out, _ := t.subCount(text, isJSON)
	return out
}

// subCount rewrites every occurrence of the token in text and reports how many
// it rewrote. An occurrence counts only on a path-segment boundary: it must be
// followed by a separator (any form, JSON-escaped included) or by the end of
// the path.
func (t *Token) subCount(text string, isJSON bool) (string, int) {
	if t.reText == nil {
		return text, 0
	}
	re := t.reText
	if isJSON {
		re = t.reJSON
	}
	dk, dsegs := segSplit(t.dst, "")
	var b strings.Builder
	last, n := 0, 0
	for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
		rest := ""
		if len(m) >= 4 && m[2] >= 0 {
			rest = text[m[2]:m[3]]
		}
		if rest == "" && segmentContinues(text, m[1]) {
			continue // matched only part of a longer name: leave it alone
		}
		b.WriteString(text[last:m[0]])
		restSegs := []string{}
		for _, s := range sepRe.Split(rest, -1) {
			if s != "" {
				restSegs = append(restSegs, s)
			}
		}
		all := append(append([]string{}, dsegs...), restSegs...)
		b.WriteString(renderPath(dk, all, isJSON))
		last = m[1]
		n++
	}
	if n == 0 {
		return text, 0
	}
	b.WriteString(text[last:])
	return b.String(), n
}

func orderTokens(tokens []*Token) []*Token {
	out := []*Token{}
	for _, t := range tokens {
		if t.src != "" && t.dst != "" {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i].src) > len(out[j].src) })
	return out
}

func isJSONName(path string) bool {
	l := strings.ToLower(path)
	return strings.HasSuffix(l, ".json") || strings.HasSuffix(l, ".jsonl")
}

// rewriteBytes is the pure core of the path rewrite: it applies every token,
// then the munged (project-directory) form of every token, and reports how many
// replacements it made. It touches nothing on disk.
func rewriteBytes(data []byte, isJSON bool, tokens []*Token) ([]byte, int) {
	text := string(data)
	total := 0
	for _, t := range tokens {
		var n int
		text, n = t.subCount(text, isJSON)
		total += n
	}
	for _, t := range tokens {
		if t.src != "" && t.dst != "" {
			var n int
			text, n = replaceMunged(text, mungeCC(t.src), mungeCC(t.dst))
			total += n
		}
	}
	if total == 0 {
		return data, 0
	}
	return []byte(text), total
}

// rewriteForFile is rewriteBytes plus the JSON safety net (P3): a file named
// *.json that parsed before the rewrite and would not parse after it is left
// exactly as it was; for *.jsonl the same rule applies line by line. kept counts
// the files/lines left unchanged for that reason. Pure: it touches nothing on disk.
func rewriteForFile(data []byte, name string, tokens []*Token) (out []byte, n, kept int) {
	l := strings.ToLower(name)
	switch {
	case strings.HasSuffix(l, ".jsonl"):
		lines := bytes.SplitAfter(data, []byte("\n"))
		var b bytes.Buffer
		for _, ln := range lines {
			nl, c := rewriteBytes(ln, true, tokens)
			if c > 0 && json.Valid(bytes.TrimSpace(ln)) && !json.Valid(bytes.TrimSpace(nl)) {
				nl, c = ln, 0
				kept++
			}
			b.Write(nl)
			n += c
		}
		if n == 0 {
			return data, 0, kept
		}
		return b.Bytes(), n, kept
	case strings.HasSuffix(l, ".json"):
		o, c := rewriteBytes(data, true, tokens)
		if c > 0 && json.Valid(data) && !json.Valid(o) {
			return data, 0, 1
		}
		return o, c, 0
	}
	o, c := rewriteBytes(data, isJSONName(name), tokens)
	return o, c, 0
}

// rewriteFile rewrites one file in place and reports how many replacements it
// made and how many JSON files/lines the safety net left unchanged.
func rewriteFile(path string, tokens []*Token) (int, int) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	out, n, kept := rewriteForFile(data, path, tokens)
	if n > 0 && !bytes.Equal(out, data) {
		os.WriteFile(path, out, 0644)
	}
	return n, kept
}

// rewriteTree rewrites every text file under root; it returns the number of
// JSON files/lines the safety net left unchanged.
func rewriteTree(root string, tokens []*Token) int {
	kept := 0
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && looksLikeText(p) {
			_, k := rewriteFile(p, tokens)
			kept += k
		}
		return nil
	})
	return kept
}

// mungeCC reproduces Claude Code's project-directory naming: every character
// that is not [A-Za-z0-9] becomes '-'. Claude resolves a session transcript at
// .claude/projects/<mungeCC(cwd)>/<sessionId>.jsonl, so after a cross-machine
// import these directory names must be renamed to match the rewritten cwd —
// otherwise resuming fails with "No conversation found with session ID ...".
func mungeCC(p string) string {
	var b strings.Builder
	for _, r := range p {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// replaceFold is a case-insensitive literal string replacement.
func replaceFold(s, from, to string) string {
	out, _ := replaceFoldBounded(s, from, to, nil)
	return out
}

// replaceFoldBounded is replaceFold that only replaces an occurrence when ok
// accepts it (ok == nil accepts all), and reports the count.
func replaceFoldBounded(s, from, to string, ok func(s string, start, end int) bool) (string, int) {
	if from == "" || from == to {
		return s, 0
	}
	lf := strings.ToLower(from)
	ls := strings.ToLower(s)
	if len(ls) != len(s) || len(lf) != len(from) {
		// non-ASCII case folding changed a length: fall back to exact matching
		lf, ls = from, s
	}
	var b strings.Builder
	i, n := 0, 0
	for {
		j := strings.Index(ls[i:], lf)
		if j < 0 {
			if n == 0 {
				return s, 0
			}
			b.WriteString(s[i:])
			return b.String(), n
		}
		st, en := i+j, i+j+len(from)
		if ok != nil && !ok(s, st, en) {
			b.WriteString(s[i : st+1])
			i = st + 1
			continue
		}
		b.WriteString(s[i:st])
		b.WriteString(to)
		i = en
		n++
	}
}

func isAlnum(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// mungedBoundary accepts a munged-name occurrence only when it is a whole
// prefix of a munged name: not preceded by a name character or '-' (so
// "-Users-bob" is not found inside "-Volumes-x-Users-bob"), and followed by '-'
// or the end of the name (so "-Users-Bob" is not found inside "-Users-Bobby").
//
// Residual: munging is lossy. "/Users/bob/x" and the different user
// "/Users/bob-x" munge to the same "-Users-bob-x", and so do "Bob-by" and
// "Bob/by"; no rule over the munged text alone can tell them apart.
func mungedBoundary(s string, start, end int) bool {
	if start > 0 && (isAlnum(s[start-1]) || s[start-1] == '-') {
		return false
	}
	return end >= len(s) || !isAlnum(s[end])
}

// replaceMunged replaces the munged form of a source path with that of its
// destination, on munged-name boundaries only.
func replaceMunged(s, from, to string) (string, int) {
	return replaceFoldBounded(s, from, to, mungedBoundary)
}

// mungedPrefixMatch reports whether dir name n starts with the munged path
// from, on a boundary: n is exactly from, or continues with '-'.
func mungedPrefixMatch(n, from string) bool {
	if len(n) < len(from) || !strings.EqualFold(n[:len(from)], from) {
		return false
	}
	return len(n) == len(from) || n[len(from)] == '-'
}

// mungeMap is one transcript-folder re-encoding: the munged form of an old
// working folder and the munged form of the new one.
type mungeMap struct{ from, to string }

// dirRename is one planned rename of a child of a "projects" folder.
type dirRename struct{ Parent, From, To string }

func mungeMapsFromTokens(tokens []*Token) []mungeMap {
	maps := []mungeMap{}
	for _, t := range tokens {
		if t.src == "" || t.dst == "" {
			continue
		}
		maps = append(maps, mungeMap{mungeCC(t.src), mungeCC(t.dst)})
	}
	return maps
}

// planMungedRenames lists -- without changing anything -- every child of a
// "projects" folder under root whose name encodes a mapped folder (munged to
// dashes, on a munged-name boundary) and the name it gets. The longest mapping
// wins. Deeper folders come first, so applying the list in order never renames
// a parent before its children. Both the import (and its dry run) and the
// fixpaths repair use it.
func planMungedRenames(root string, maps []mungeMap) []dirRename {
	ms := []mungeMap{}
	for _, m := range maps {
		if m.from != "" && !strings.EqualFold(m.from, m.to) {
			ms = append(ms, m)
		}
	}
	out := []dirRename{}
	if len(ms) == 0 || root == "" {
		return out
	}
	sort.SliceStable(ms, func(i, j int) bool { return len(ms[i].from) > len(ms[j].from) })
	filepath.WalkDir(root, func(p string, dd os.DirEntry, err error) error {
		if err != nil || !dd.IsDir() || dd.Name() != "projects" {
			return nil
		}
		ents, _ := os.ReadDir(p)
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			n := e.Name()
			for _, m := range ms {
				if mungedPrefixMatch(n, m.from) {
					if nn := m.to + n[len(m.from):]; nn != n {
						out = append(out, dirRename{p, n, nn})
					}
					break
				}
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		return strings.Count(out[i].Parent, string(os.PathSeparator)) > strings.Count(out[j].Parent, string(os.PathSeparator))
	})
	return out
}

// applyDirRename performs one planned rename. When the target already exists
// (e.g. a retry created it) it moves over only what the target does not have
// yet, and removes the old folder only if that left it empty.
func applyDirRename(d dirRename) error {
	oldP, newP := filepath.Join(d.Parent, d.From), filepath.Join(d.Parent, d.To)
	if !exists(newP) {
		return os.Rename(oldP, newP)
	}
	kids, err := os.ReadDir(oldP)
	if err != nil {
		return err
	}
	for _, k := range kids {
		if !exists(filepath.Join(newP, k.Name())) {
			if err := os.Rename(filepath.Join(oldP, k.Name()), filepath.Join(newP, k.Name())); err != nil {
				return err
			}
		}
	}
	os.Remove(oldP)
	return nil
}

// renameMungedProjectDirs renames the children of every "projects" directory
// under root whose names encode a source-machine absolute path (munged to
// dashes) so they match this machine's paths. Covers both the embedded
// per-session .claude homes inside Cowork sessions and the Claude Code home.
func renameMungedProjectDirs(root string, tokens []*Token) {
	for _, d := range planMungedRenames(root, mungeMapsFromTokens(tokens)) {
		applyDirRename(d)
	}
}

func norm(p string) string {
	if p == "" {
		return p
	}
	p = strings.ReplaceAll(p, "\\", "/")
	return strings.ToLower(strings.TrimRight(p, "/"))
}

func isSub(child, parent string) bool {
	if child == "" || parent == "" {
		return false
	}
	c, pa := norm(child), norm(parent)
	return c == pa || strings.HasPrefix(c, pa+"/")
}

func rewritePathString(p string, tokens []*Token) string {
	for _, t := range tokens {
		p = t.sub(p, false)
	}
	return p
}

func parentOf(p string) string {
	kind, segs := segSplit(p, "")
	if len(segs) <= 1 {
		return p
	}
	return renderPath(kind, segs[:len(segs)-1], false)
}

func joinDest(base, name string) string {
	kind, segs := segSplit(base, "")
	segs = append(segs, name)
	return renderPath(kind, segs, false)
}

var winPathRe2 = regexp.MustCompile("[A-Za-z]:(?:\\\\\\\\|\\\\|/)[^\"'<>|?*\\r\\n;,]+")

var posixPathRe2 = regexp.MustCompile("/(?:Users|home)/[^\"'<>|?*\\r\\n;,:]+")

func cleanPath2(p string) string {
	p = strings.Trim(strings.TrimSpace(p), "\"'")
	p = strings.ReplaceAll(p, "\\\\", "\\")
	p = strings.TrimRight(p, ").,;]")
	return p
}
