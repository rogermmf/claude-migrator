package main

import (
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

var restJSON = "(?P<rest>(?:(?:\\\\\\\\|/)[^\"\\r\\n]*)?)"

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

func rewriteFile(path string, tokens []*Token) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	out, n := rewriteBytes(data, isJSONName(path), tokens)
	if n > 0 && string(out) != string(data) {
		os.WriteFile(path, out, 0644)
	}
}

func rewriteTree(root string, tokens []*Token) {
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && looksLikeText(p) {
			rewriteFile(p, tokens)
		}
		return nil
	})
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

// renameMungedProjectDirs renames the children of every "projects" directory
// under root whose names encode a source-machine absolute path (munged to
// dashes) so they match this machine's paths. Covers both the embedded
// per-session .claude homes inside Cowork sessions and the Claude Code home.
func renameMungedProjectDirs(root string, tokens []*Token) {
	type mp struct{ from, to string }
	maps := []mp{}
	for _, t := range tokens {
		if t.src == "" || t.dst == "" {
			continue
		}
		f, d := mungeCC(t.src), mungeCC(t.dst)
		if !strings.EqualFold(f, d) {
			maps = append(maps, mp{f, d})
		}
	}
	if len(maps) == 0 {
		return
	}
	sort.Slice(maps, func(i, j int) bool { return len(maps[i].from) > len(maps[j].from) })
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
			for _, m := range maps {
				if mungedPrefixMatch(n, m.from) {
					nn := m.to + n[len(m.from):]
					if nn != n {
						oldP, newP := filepath.Join(p, n), filepath.Join(p, nn)
						if !exists(newP) {
							os.Rename(oldP, newP)
						} else {
							// target already exists (e.g. a retry created it):
							// move over anything it doesn't have yet.
							if kids, _ := os.ReadDir(oldP); kids != nil {
								for _, k := range kids {
									if !exists(filepath.Join(newP, k.Name())) {
										os.Rename(filepath.Join(oldP, k.Name()), filepath.Join(newP, k.Name()))
									}
								}
							}
							os.Remove(oldP)
						}
					}
					break
				}
			}
		}
		return nil
	})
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
