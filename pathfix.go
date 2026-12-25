package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ---------------------------------------------------------------------------
// Saved folder paths that still point at another computer (v3.32, C6/C7).
//
// A machine migrated by an older Migrator (or by hand) can still hold folder
// paths from the old computer in Claude's registry files: a Windows drive path
// on a Mac, or /Users/<old name> after a same-OS move to a new user name.
// detectForeign finds them -- by KEY, in the registry files listed in
// layout.go's pathRegistry, never in free text -- and `fixpaths` repairs the
// ones it can map to a folder that exists here.
// ---------------------------------------------------------------------------

// hostInfo is "this machine" as the detector sees it. Exists is injectable so
// the pure functions can be tested for any OS from any OS.
type hostInfo struct {
	OS     string // "darwin", "windows", "linux", ...
	Home   string // this machine's home folder, in this OS's syntax
	Exists func(string) bool
}

func liveHost() hostInfo {
	home, _ := os.UserHomeDir()
	return hostInfo{OS: osName(), Home: home, Exists: func(p string) bool { return filepath.IsAbs(p) && exists(p) }}
}

// foldCase reports whether this OS compares path names case-insensitively
// (macOS and Windows by default; Linux does not).
func (h hostInfo) foldCase() bool { return h.OS == "darwin" || h.OS == "windows" }

func (h hostInfo) samePath(a, b string) bool {
	na, nb := strings.TrimRight(strings.ReplaceAll(a, "\\", "/"), "/"), strings.TrimRight(strings.ReplaceAll(b, "\\", "/"), "/")
	if h.foldCase() {
		return strings.EqualFold(na, nb)
	}
	return na == nb
}

var gitBashRe = regexp.MustCompile(`^/[A-Za-z]/(?i:users)/`)

// pathShape classifies a string: "win" (drive letter), "unc" (\\server),
// "gitbash" (/c/Users/...), "posix" (/...) or "" when it is not an absolute
// path at all (which the detector ignores).
func pathShape(p string) string {
	switch {
	case len(p) >= 2 && winRootRe.MatchString(p) && (len(p) == 2 || p[2] == '\\' || p[2] == '/'):
		return "win"
	case strings.HasPrefix(p, `\\`):
		return "unc"
	case gitBashRe.MatchString(p):
		return "gitbash"
	case strings.HasPrefix(p, "/"):
		return "posix"
	}
	return ""
}

// homeParts splits a home-rooted path into the users-root prefix, the user
// name and the rest: X:\Users\<n>\rest, /x/Users/<n>/rest, /Users/<n>/rest,
// /home/<n>/rest. ok is false for anything else (a drive root, a UNC share,
// /opt/...), which can never be mapped.
func homeParts(p string) (usersRoot []string, user string, rest []string, ok bool) {
	shape := pathShape(p)
	_, segs := segSplit(p, map[bool]string{true: "windows"}[shape == "win"])
	switch shape {
	case "win":
		if len(segs) >= 3 && strings.EqualFold(segs[1], "Users") {
			return segs[:2], segs[2], segs[3:], true
		}
	case "gitbash":
		if len(segs) >= 3 {
			return segs[:2], segs[2], segs[3:], true
		}
	case "posix":
		if len(segs) >= 2 && (strings.EqualFold(segs[0], "Users") || segs[0] == "home") {
			return segs[:1], segs[1], segs[2:], true
		}
	}
	return nil, "", nil, false
}

// userHomeOf renders the home folder a home-rooted path belongs to, in the
// path's own syntax (C:\Users\Bob, /Users/bob, /home/bob).
func userHomeOf(p string) (string, bool) {
	root, user, _, ok := homeParts(p)
	if !ok {
		return "", false
	}
	segs := append(append([]string{}, root...), user)
	if pathShape(p) == "win" {
		return strings.Join(segs, `\`), true
	}
	return "/" + strings.Join(segs, "/"), true
}

// isForeignPath reports whether a saved path points at another computer:
//   - a path in another OS's syntax (a drive letter, UNC share or Git-Bash
//     /c/Users/... on macOS/Linux; /Users/... or /home/... on Windows), or
//   - a home-rooted path in this OS's syntax whose user home is not this
//     machine's home and does not exist here (a move to a new user name).
//
// A path that exists on this machine is never foreign. A path that is simply
// missing (a deleted project, an unplugged drive) is not foreign either.
func isForeignPath(p string, h hostInfo) bool {
	shape := pathShape(p)
	if shape == "" || h.Exists(p) {
		return false
	}
	sameOSHome := func() bool {
		uh, ok := userHomeOf(p)
		if !ok {
			return false // not home-rooted: at most missing
		}
		return !h.samePath(uh, h.Home) && !h.Exists(uh)
	}
	if h.OS == "windows" {
		switch shape {
		case "posix":
			_, _, _, ok := homeParts(p)
			return ok
		case "win":
			return sameOSHome()
		}
		return false
	}
	switch shape {
	case "win", "unc", "gitbash":
		return true
	case "posix":
		return sameOSHome()
	}
	return false
}

// mapForeignPath re-roots a foreign home-rooted path under this machine's home
// in this OS's syntax: C:\Users\Bob\proj -> /Users/me/proj. ok is true only
// when the mapped path EXISTS here; anything else is reported, never guessed.
func mapForeignPath(p string, h hostInfo) (string, bool) {
	_, _, rest, ok := homeParts(p)
	if !ok || h.Home == "" {
		return "", false
	}
	out := h.Home
	for _, s := range rest {
		out = joinDest(out, s)
	}
	if !h.Exists(out) {
		return out, false
	}
	return out, true
}

// ---------------------------------------------------------------------------
// Raw JSON string scanner. The repair edits only the bytes of the detected
// string values (and object keys): the file is never decoded and re-encoded,
// so key order, number precision and formatting are untouched.
// ---------------------------------------------------------------------------

type jsonStr struct {
	Segs       []string // key path: key names, "[]" for array elements, "{}" for an object key
	IsKey      bool
	Obj        int // for keys: which object they belong to
	Start, End int // byte range of the literal, quotes included
	Val        string
}

// jsonStrings lists every string literal of a valid JSON document with its key
// path and byte range. ok is false when raw is not valid JSON.
func jsonStrings(raw []byte) ([]jsonStr, bool) {
	if !json.Valid(raw) {
		return nil, false
	}
	type frame struct {
		arr       bool
		key       string
		obj       int
		expectKey bool
	}
	segsOf := func(st []frame) []string {
		s := make([]string, 0, len(st))
		for _, f := range st {
			if f.arr {
				s = append(s, "[]")
			} else {
				s = append(s, f.key)
			}
		}
		return s
	}
	var st []frame
	var out []jsonStr
	nobj := 0
	for i := 0; i < len(raw); {
		c := raw[i]
		switch c {
		case '{':
			nobj++
			st = append(st, frame{obj: nobj, expectKey: true})
			i++
		case '[':
			st = append(st, frame{arr: true})
			i++
		case '}', ']':
			st = st[:len(st)-1]
			i++
		case ',':
			if n := len(st); n > 0 && !st[n-1].arr {
				st[n-1].expectKey = true
			}
			i++
		case ':':
			st[len(st)-1].expectKey = false
			i++
		case '"':
			j := i + 1
			for j < len(raw) && raw[j] != '"' {
				if raw[j] == '\\' {
					j++
				}
				j++
			}
			end := j + 1
			var v string
			json.Unmarshal(raw[i:end], &v)
			n := len(st)
			if n > 0 && !st[n-1].arr && st[n-1].expectKey {
				st[n-1].key = v
				out = append(out, jsonStr{Segs: append(segsOf(st[:n-1]), "{}"), IsKey: true, Obj: st[n-1].obj, Start: i, End: end, Val: v})
			} else {
				out = append(out, jsonStr{Segs: segsOf(st), Start: i, End: end, Val: v})
			}
			i = end
		default:
			i++
		}
	}
	return out, true
}

// splitKeyPath turns "a.b[].c{}" into ["a","b","[]","c","{}"].
func splitKeyPath(k string) []string {
	out := []string{}
	for _, part := range strings.Split(k, ".") {
		suffix := []string{}
		for {
			if strings.HasSuffix(part, "[]") {
				part = strings.TrimSuffix(part, "[]")
				suffix = append([]string{"[]"}, suffix...)
			} else if strings.HasSuffix(part, "{}") {
				part = strings.TrimSuffix(part, "{}")
				suffix = append([]string{"{}"}, suffix...)
			} else {
				break
			}
		}
		if part != "" {
			out = append(out, part)
		}
		out = append(out, suffix...)
	}
	return out
}

func keyPathMatch(spec, segs []string) bool {
	if len(spec) != len(segs) {
		return false
	}
	for i := range spec {
		switch spec[i] {
		case "[]", "{}":
			if segs[i] != spec[i] {
				return false
			}
		case "*":
			if segs[i] == "[]" || segs[i] == "{}" {
				return false
			}
		default:
			if segs[i] != spec[i] {
				return false
			}
		}
	}
	return true
}

// pathHit is one foreign saved path found in a registry file.
type pathHit struct {
	Key        string // the registry key path it matched
	From       string // the saved value
	To         string // the mapped value ("" = could not map)
	Why        string // why it could not be mapped
	IsKey, Cwd bool
	Start, End int
}

// detectForeign is the pure detector: it returns every value at one of the
// given key paths that isForeignPath, with its mapping. Nothing outside those
// keys is ever looked at. An object key is only mapped when the new key is
// not already present in the same object (a duplicate key would silently lose
// one of the two entries).
func detectForeign(raw []byte, keys, cwdKeys []string, h hostInfo) ([]pathHit, bool) {
	strs, ok := jsonStrings(raw)
	if !ok {
		return nil, false
	}
	specs := make([][]string, len(keys))
	for i, k := range keys {
		specs[i] = splitKeyPath(k)
	}
	isCwd := map[string]bool{}
	for _, k := range cwdKeys {
		isCwd[k] = true
	}
	objKeys := map[int]map[string]bool{}
	for _, s := range strs {
		if s.IsKey {
			if objKeys[s.Obj] == nil {
				objKeys[s.Obj] = map[string]bool{}
			}
			objKeys[s.Obj][s.Val] = true
		}
	}
	newKeys := map[int]map[string]bool{}
	hits := []pathHit{}
	for _, s := range strs {
		for i, sp := range specs {
			if !keyPathMatch(sp, s.Segs) || !isForeignPath(s.Val, h) {
				continue
			}
			hit := pathHit{Key: keys[i], From: s.Val, IsKey: s.IsKey, Cwd: isCwd[keys[i]], Start: s.Start, End: s.End}
			to, ok := mapForeignPath(s.Val, h)
			switch {
			case !ok && to == "":
				hit.Why = "no user folder in it to re-root"
			case !ok:
				hit.Why = "not found here: " + to
			case s.IsKey && (objKeys[s.Obj][to] || newKeys[s.Obj][to]):
				hit.Why = "already present as " + to
			default:
				hit.To = to
				if s.IsKey {
					if newKeys[s.Obj] == nil {
						newKeys[s.Obj] = map[string]bool{}
					}
					newKeys[s.Obj][to] = true
				}
			}
			hits = append(hits, hit)
			break
		}
	}
	return hits, true
}

// replaceJSONStrings replaces whole string literals at the hits' byte ranges
// with the JSON encoding of their To value. Only hits with a To are applied.
// The result must still be valid JSON, or an error is returned and the caller
// keeps the original.
func replaceJSONStrings(raw []byte, hits []pathHit) ([]byte, error) {
	hs := []pathHit{}
	for _, h := range hits {
		if h.To != "" {
			hs = append(hs, h)
		}
	}
	sort.Slice(hs, func(i, j int) bool { return hs[i].Start > hs[j].Start })
	out := append([]byte{}, raw...)
	for _, h := range hs {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(h.To); err != nil {
			return raw, err
		}
		lit := bytes.TrimRight(b.Bytes(), "\n")
		out = append(append(append([]byte{}, out[:h.Start]...), lit...), out[h.End:]...)
	}
	if !json.Valid(out) {
		return raw, errors.New("the edited file would not be valid JSON")
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Scanning the registry files of one machine
// ---------------------------------------------------------------------------

// fixRoots are the roots a scan or repair covers. The CLI defaults them to
// this machine's own roots; tests point them at temp folders.
type fixRoots struct {
	Cowork, ClaudeCode, CCJSON string
}

type fileScan struct {
	File string
	Spec registryFile
	Hits []pathHit
}

// registryFilesOf lists the registry files present under the roots.
func registryFilesOf(r fixRoots) []struct {
	path string
	spec registryFile
} {
	type pf = struct {
		path string
		spec registryFile
	}
	out := []pf{}
	for _, sp := range pathRegistry {
		switch {
		case sp.Root == regCCJSON:
			if r.CCJSON != "" && isFile(r.CCJSON) {
				out = append(out, pf{r.CCJSON, sp})
			}
		case r.Cowork == "":
		case sp.Under == "":
			if p := filepath.Join(r.Cowork, sp.Name); isFile(p) {
				out = append(out, pf{p, sp})
			}
		default:
			filepath.WalkDir(filepath.Join(r.Cowork, sp.Under), func(p string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() && matchGlob(d.Name(), []string{sp.Name}) {
					out = append(out, pf{p, sp})
				}
				return nil
			})
		}
	}
	return out
}

// scanForeign reads every registry file and returns those holding a foreign
// saved path. Files that do not parse are skipped (and never edited).
func scanForeign(r fixRoots, h hostInfo) []fileScan {
	out := []fileScan{}
	for _, f := range registryFilesOf(r) {
		fi, err := os.Stat(f.path)
		if err != nil || fi.Size() > maxRewriteBytes {
			continue
		}
		raw, err := os.ReadFile(f.path)
		if err != nil {
			continue
		}
		hits, ok := detectForeign(raw, f.spec.Keys, f.spec.CwdKeys, h)
		if ok && len(hits) > 0 {
			out = append(out, fileScan{File: f.path, Spec: f.spec, Hits: hits})
		}
	}
	return out
}

// foreignSummary counts the foreign values and the files holding them.
func foreignSummary(scans []fileScan) (values, files int) {
	for _, s := range scans {
		values += len(s.Hits)
	}
	return values, len(scans)
}

// ---------------------------------------------------------------------------
// Repair: `ClaudeMigrator fixpaths [--dry-run]` and the UI's Repair button
// ---------------------------------------------------------------------------

// fixPlan is everything one repair would do.
type fixPlan struct {
	Scans   []fileScan
	Renames []dirRename
	Changes int // values that will be rewritten
	Unmap   int // values reported as "could not map"
}

func planFix(r fixRoots, h hostInfo) fixPlan {
	p := fixPlan{Scans: scanForeign(r, h)}
	maps := []mungeMap{}
	seen := map[string]bool{}
	for _, s := range p.Scans {
		for _, hit := range s.Hits {
			if hit.To == "" {
				p.Unmap++
				continue
			}
			p.Changes++
			if hit.Cwd && !seen[hit.From] {
				seen[hit.From] = true
				maps = append(maps, mungeMap{mungeCC(hit.From), mungeCC(hit.To)})
			}
		}
	}
	if len(maps) > 0 {
		// transcripts of the Claude Code CLI and the Code tab, and the
		// per-session Claude Code homes inside Cowork sessions
		if r.ClaudeCode != "" {
			p.Renames = append(p.Renames, planMungedRenames(r.ClaudeCode, maps)...)
		}
		if r.Cowork != "" {
			p.Renames = append(p.Renames, planMungedRenames(filepath.Join(r.Cowork, "local-agent-mode-sessions"), maps)...)
		}
	}
	return p
}

// printFixPlan lists every change: file, key, from -> to; every folder rename;
// every value that could not be mapped.
func printFixPlan(p fixPlan, cb func(string)) {
	for _, s := range p.Scans {
		logln(cb, "  %s", s.File)
		for _, hit := range s.Hits {
			k := hit.Key
			if hit.IsKey {
				k += " (key)"
			}
			if hit.To != "" {
				logln(cb, "    %s: %s -> %s", k, hit.From, hit.To)
			} else {
				logln(cb, "    could not map %s: %s (%s) -- left as it is", k, hit.From, hit.Why)
			}
		}
	}
	for _, d := range p.Renames {
		logln(cb, "  transcript folder %s: %s -> %s", d.Parent, d.From, d.To)
	}
}

// fixPaths runs the repair. live says the roots are this machine's own Claude
// data (then a non-dry run refuses while Claude is running). It returns the
// process exit code: 0 clean or fixed, 1 on any error, 2 refused.
func fixPaths(r fixRoots, h hostInfo, live, dryRun bool, cb func(string)) int {
	if dryRun {
		logln(cb, "REPAIR SAVED PATHS -- preview (nothing will be written)")
	} else {
		logln(cb, "REPAIR SAVED PATHS")
		if live {
			if running := claudeRunning(); len(running) > 0 {
				logln(cb, "ERROR: %s", runningMessage(running))
				return 2
			}
		}
	}
	p := planFix(r, h)
	if p.Changes == 0 && len(p.Renames) == 0 {
		if p.Unmap > 0 {
			printFixPlan(p, cb)
			logln(cb, "Nothing to repair. %d saved path(s) point at folders that do not exist on this computer and were left as they are -- reconnect those folders in Claude.", p.Unmap)
		} else {
			logln(cb, "Nothing to repair: no saved folder path points at another computer.")
		}
		return 0
	}
	printFixPlan(p, cb)
	if dryRun {
		logln(cb, "PREVIEW complete: %d value(s) would be rewritten, %d transcript folder(s) renamed, %d could not be mapped. Nothing was changed.", p.Changes, len(p.Renames), p.Unmap)
		return 0
	}
	stamp := nowStamp()
	errs, fixed := 0, 0
	for _, s := range p.Scans {
		raw, err := os.ReadFile(s.File)
		if err != nil {
			logln(cb, "  ERROR: cannot read %s (%v) -- left as it is", s.File, err)
			errs++
			continue
		}
		// re-detect on the bytes about to be edited: Claude may have written the
		// file since the plan was made
		hits, ok := detectForeign(raw, s.Spec.Keys, s.Spec.CwdKeys, h)
		if !ok {
			logln(cb, "  ERROR: %s no longer parses -- left as it is", s.File)
			errs++
			continue
		}
		n := 0
		for _, hit := range hits {
			if hit.To != "" {
				n++
			}
		}
		if n == 0 {
			continue
		}
		out, err := replaceJSONStrings(raw, hits)
		if err != nil {
			logln(cb, "  ERROR: %s: %v -- left as it is", s.File, err)
			errs++
			continue
		}
		if err := writeWithOriginal(s.File, out, stamp); err != nil {
			logln(cb, "  ERROR: %s: %v -- left as it is", s.File, err)
			errs++
			continue
		}
		fixed += n
		logln(cb, "  repaired %d value(s) in %s (original kept as %s)", n, s.File, filepath.Base(s.File)+beforePathfixInfx+stamp)
	}
	for _, d := range p.Renames {
		if err := applyDirRename(d); err != nil {
			logln(cb, "  ERROR: could not rename %s -> %s (%v)", filepath.Join(d.Parent, d.From), d.To, err)
			errs++
		}
	}
	if errs > 0 {
		logln(cb, "REPAIR finished with %d error(s): %d value(s) rewritten. Files with an error were left exactly as they were.", errs, fixed)
		return 1
	}
	logln(cb, "REPAIR complete: %d value(s) rewritten, %d transcript folder(s) renamed, %d left as they are. Start Claude again.", fixed, len(p.Renames), p.Unmap)
	return 0
}

// writeWithOriginal keeps the current file as <name>.before-pathfix-<stamp>
// (mode preserved) and then replaces it with out (mode preserved). If the
// original cannot be kept, the file is not changed.
func writeWithOriginal(path string, out []byte, stamp string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	mode := fi.Mode().Perm()
	orig := path + beforePathfixInfx + stamp
	if err := copyExactMode(path, orig, mode); err != nil {
		os.Remove(orig)
		return fmt.Errorf("could not keep the original (%v)", err)
	}
	tmp := path + ".pathfix-tmp-" + stamp
	if err := os.WriteFile(tmp, out, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	os.Chmod(tmp, mode)
	if err := fsRename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// copyExactMode is copyExact with the given mode on the new file.
func copyExactMode(src, dst string, mode os.FileMode) error {
	if err := copyExact(src, dst); err != nil {
		return err
	}
	return os.Chmod(dst, mode)
}

// ---------------------------------------------------------------------------
// Is Claude running? (C9)
// ---------------------------------------------------------------------------

// claudeRunning returns the names of running Claude Desktop / Claude Code
// processes. It is a variable so tests can inject it. When the process list
// cannot be read it returns nothing (the check cannot block what it cannot see).
var claudeRunning = func() []string { return matchClaudeProcesses(listProcessNames()) }

func listProcessNames() []string {
	var out []byte
	var err error
	if osName() == "windows" {
		out, err = exec.Command("tasklist", "/FO", "CSV", "/NH").Output()
	} else {
		out, err = exec.Command("ps", "-A", "-o", "comm=").Output()
	}
	if err != nil {
		return nil
	}
	names := []string{}
	for _, ln := range strings.Split(string(out), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "\"") { // tasklist CSV: "image.exe","pid",...
			if i := strings.Index(ln[1:], "\""); i >= 0 {
				ln = ln[1 : i+1]
			}
		}
		names = append(names, ln)
	}
	return names
}

// matchClaudeProcesses keeps the process names whose executable name is
// exactly one of claudeProcessNames (case-insensitively for .exe names).
func matchClaudeProcesses(names []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, n := range names {
		base := n
		if i := strings.LastIndexAny(base, `/\`); i >= 0 {
			base = base[i+1:]
		}
		for _, want := range claudeProcessNames {
			hit := base == want
			if strings.HasSuffix(strings.ToLower(want), ".exe") {
				hit = strings.EqualFold(base, want)
			}
			if hit && !seen[base] {
				seen[base] = true
				out = append(out, base)
			}
		}
	}
	return out
}

func runningMessage(names []string) string {
	return "Claude is running on this computer (" + strings.Join(names, ", ") + "). Claude rewrites its settings when it quits, " +
		"so changes made underneath it are lost. Quit Claude Desktop (Quit from its menu, not just closing the window) and " +
		"close every terminal running Claude Code, then try again. Nothing was changed."
}

// ---------------------------------------------------------------------------
// Scan health warnings (C6)
// ---------------------------------------------------------------------------

// leftoverRestoreCopies finds copies earlier imports left behind: siblings
// named <root>__backup__* of each live root, and ~/ClaudeMigratorPreRestore_*.
// It only reads; nothing is ever deleted automatically.
func leftoverRestoreCopies(liveRoots []string, home string) ([]string, int64) {
	found := map[string]bool{}
	paths := []string{}
	add := func(p string) {
		if !found[p] {
			found[p] = true
			paths = append(paths, p)
		}
	}
	for _, root := range liveRoots {
		if root == "" {
			continue
		}
		dir, base := filepath.Dir(root), filepath.Base(root)
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), base+backupInfix) {
				add(filepath.Join(dir, e.Name()))
			}
		}
	}
	if home != "" {
		ents, _ := os.ReadDir(home)
		for _, e := range ents {
			if e.IsDir() && strings.HasPrefix(e.Name(), preRestorePrefix) {
				add(filepath.Join(home, e.Name()))
			}
		}
	}
	sort.Strings(paths)
	var total int64
	for _, p := range paths {
		filepath.WalkDir(p, func(q string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if fi, e := d.Info(); e == nil {
					total += fi.Size()
				}
			}
			return nil
		})
	}
	return paths, total
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
}

// healthWarnings are the scan's extra warnings: saved paths that still point
// at another computer, and leftover restore copies. It also returns the number
// of foreign values, which turns on the UI's Repair control.
func healthWarnings(r fixRoots, h hostInfo) ([]string, int) {
	warns := []string{}
	vals, files := foreignSummary(scanForeign(r, h))
	if vals > 0 {
		warns = append(warns, fmt.Sprintf("%d saved folder path(s) in %d file(s) still point at another computer. "+
			"Use \"Repair saved paths\" below (or run: ClaudeMigrator fixpaths --dry-run) to see and fix them.", vals, files))
	}
	paths, total := leftoverRestoreCopies([]string{r.Cowork, r.ClaudeCode, r.CCJSON}, h.Home)
	if len(paths) > 0 {
		warns = append(warns, fmt.Sprintf("%d leftover restore cop(ies) from earlier imports use %s: %s. "+
			"They are full copies of old Claude data, old sign-in files included. Once you have confirmed the restore "+
			"worked, you can delete them. Claude Migrator never deletes them for you.",
			len(paths), humanBytes(total), strings.Join(paths, ", ")))
	}
	return warns, vals
}
