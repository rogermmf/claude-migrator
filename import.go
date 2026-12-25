package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// skipOnMerge reports whether a staged TOP-LEVEL entry of the Claude Desktop
// data folder is left alone by a merge import, so the destination machine
// keeps its own (login, caches, device identity, secrets). The merge itself
// walks the whole root with importRules(rootDesktop, true), which applies the
// same decision at depth 1 and the always-refused lists at every depth.
func skipOnMerge(name string) bool {
	r := importRules(rootDesktop, true)
	return r.SkipDir(name, name) || r.SkipFile(name, name)
}

// mergedClaudeJSON computes what a merge import writes to the live
// ~/.claude.json: the live file, with the archive's "projects" and
// "mcpServers" entries laid over it -- so the local account always stays.
// ok is false when nothing may be written:
//   - the live file exists but does not parse (Claude Code may be mid-write;
//     rebuilding it from {} would drop the sign-in and every other setting);
//   - the staged file does not parse.
//
// A missing live file is fine: it is created.
func mergedClaudeJSON(staged, live string, tokens []*Token) (out []byte, why string, ok bool) {
	raw, err := os.ReadFile(staged)
	if err != nil {
		return nil, fmt.Sprintf("cannot read the backup's .claude.json (%v)", err), false
	}
	s := string(raw)
	for _, t := range tokens {
		s = t.sub(s, true)
	}
	var sm map[string]interface{}
	if err := json.Unmarshal([]byte(s), &sm); err != nil {
		return nil, fmt.Sprintf("the backup's .claude.json does not parse (%v)", err), false
	}
	base := map[string]interface{}{}
	if lb, err := os.ReadFile(live); err == nil {
		var lm map[string]interface{}
		if err := json.Unmarshal(lb, &lm); err != nil {
			return nil, fmt.Sprintf("this machine's .claude.json does not parse (%v) -- Claude Code may be writing it right now", err), false
		}
		if lm != nil {
			base = lm
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Sprintf("cannot read this machine's .claude.json (%v)", err), false
	}
	for _, k := range []string{"projects", "mcpServers"} {
		if sv, ok := sm[k].(map[string]interface{}); ok {
			bv, _ := base[k].(map[string]interface{})
			if bv == nil {
				bv = map[string]interface{}{}
			}
			for kk, vv := range sv {
				bv[kk] = vv
			}
			base[k] = bv
		}
	}
	b, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return nil, err.Error(), false
	}
	return b, "", true
}

func mergeClaudeJSON(staged, live string, tokens []*Token, cb func(string)) {
	b, why, ok := mergedClaudeJSON(staged, live, tokens)
	if !ok {
		logln(cb, "    WARNING: .claude.json left exactly as it was: %s. Your Claude Code project list and MCP servers were not merged; run Import again once Claude Code is closed.", why)
		return
	}
	if cur, err := os.ReadFile(live); err == nil && bytes.Equal(cur, b) {
		logln(cb, "    .claude.json already up to date (kept local account)")
		return
	}
	if err := writeFileBytes(live, b); err != nil {
		logln(cb, "    WARNING: could not write .claude.json: %v", err)
		return
	}
	logln(cb, "    merged .claude.json (kept local account)")
}

// announceConnectors tells the user which connectors were deliberately NOT
// carried over (pairings are machine-bound) and pops the reconnect list in the UI.
func announceConnectors(core string, cb func(string)) {
	set := map[string]bool{}
	if cj := readJSON(filepath.Join(core, "connectors.json")); cj != nil {
		arr, _ := cj["connectors"].([]interface{})
		for _, x := range arr {
			if s, _ := x.(string); s != "" {
				set[s] = true
			}
		}
	}
	// An archive made before 3.32 recorded no Code-tab connectors: read them
	// from the archive's own session records too.
	for _, n := range enumerateConnectors(filepath.Join(core, "cowork"), filepath.Join(core, "claude_code"),
		filepath.Join(core, "claude_code_home", ".claude.json")) {
		set[n] = true
	}
	names := []string{}
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return
	}
	logln(cb, "  Connectors are machine-bound and were NOT carried over (prevents this machine driving the old computer's browser).")
	logln(cb, "  Reconnect on this machine: %s", strings.Join(names, ", "))
	if cb != nil {
		b, _ := json.Marshal(names)
		cb("@@POP@@" + string(b))
	}
}

// probeLayout sanity-checks that Claude's on-disk layout still looks like what
// this version understands, so a Claude app update that changes the storage
// format produces a visible warning instead of a silently useless backup.
func probeLayout(cowork string) []string {
	warns := []string{}
	if !isDir(cowork) {
		return append(warns, "Claude Desktop data folder not found -- is Claude installed on this machine?")
	}
	if w := probeCodeTab(cowork); w != "" {
		warns = append(warns, w)
	}
	lam := filepath.Join(cowork, "local-agent-mode-sessions")
	if !isDir(lam) {
		return append(warns, "Unexpected layout: no local-agent-mode-sessions inside the Claude folder. Claude's storage format may have changed -- check for a newer Claude Migrator.")
	}
	seen, parsed := 0, 0
	filepath.WalkDir(lam, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "local_") || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		seen++
		if m := readJSON(p); m != nil {
			if _, ok := m["sessionId"]; ok {
				parsed++
			} else if _, ok := m["title"]; ok {
				parsed++
			} else if _, ok := m["userSelectedFolders"]; ok {
				parsed++
			}
		}
		return nil
	})
	if seen == 0 {
		warns = append(warns, "No conversations found in Claude's data folder. If you know you have chats, Claude's storage format may have changed -- check for a newer Claude Migrator.")
	} else if parsed == 0 {
		warns = append(warns, "Conversations found but none match a known format. Claude's storage may have changed -- check for a newer Claude Migrator before trusting this backup.")
	}
	// The space registry is where project names and their connected folders live.
	// Test for the FILE, not for names inside it: a registry whose spaces have no
	// display name is still a registry, and a missing file is the real signal.
	regFound := false
	filepath.WalkDir(lam, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == "spaces.json" {
			regFound = true
		}
		return nil
	})
	if !regFound {
		warns = append(warns, "No project registry (spaces.json) found. Project names may show as folder names, and projects with no open chat may be missed -- check for a newer Claude Migrator.")
	}
	// Artifacts and scheduled tasks live outside the data folder; if that root
	// cannot be located they would silently not travel.
	home, _ := os.UserHomeDir()
	if userFilesRoot(cowork, home) == "" {
		warns = append(warns, "Claude's user-files folder (artifacts + scheduled task results, normally ~/Claude) was not found, so those will not be included. If you have artifacts or scheduled tasks, check for a newer Claude Migrator.")
	}
	return warns
}

// probeCodeTab checks the Code tab's session records
// (claude-code-sessions/**/local_*.json): when records exist but none has a
// known shape, Claude's storage has changed. No records at all is fine -- the
// Code tab may simply never have been used.
func probeCodeTab(cowork string) string {
	seen, parsed := 0, 0
	filepath.WalkDir(filepath.Join(cowork, "claude-code-sessions"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "local_") || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		seen++
		if m := readJSON(p); m != nil {
			_, a := m["cliSessionId"]
			_, b := m["cwd"]
			_, c := m["sessionId"]
			if a || b || c {
				parsed++
			}
		}
		return nil
	})
	if seen > 0 && parsed == 0 {
		return "Code-tab sessions found but none match a known format. Claude's storage may have changed -- check for a newer Claude Migrator before trusting this backup."
	}
	return ""
}

// verifyImport re-resolves every restored conversation exactly the way Claude
// does (projects/<munge(cwd)>/<cliSessionId>.jsonl) and reports whether it will
// actually resume, plus whether the connected data folders exist. Cowork
// sessions keep their transcripts in a per-session .claude home next to the
// record; Code-tab sessions (claude-code-sessions/**/local_*.json) keep theirs
// in the Claude Code home.
func verifyImport(coworkPhys, ccPhys string, cb func(string)) {
	cw, cwOK, folders := verifyCowork(coworkPhys)
	code, codeOK := verifyCodeTab(coworkPhys, ccPhys)
	fmiss := 0
	for f := range folders {
		if !isDir(f) {
			fmiss++
		}
	}
	if cw > 0 || len(folders) > 0 {
		logln(cb, "  Verify: conversations resumable: %d/%d", cwOK, cw)
		if cwOK < cw {
			logln(cb, "  WARNING: %d conversation(s) may not resume -- try re-running Import over the same package.", cw-cwOK)
		}
		logln(cb, "  Verify: connected folders present: %d/%d", len(folders)-fmiss, len(folders))
	}
	if code > 0 {
		logln(cb, "  Verify: Code-tab sessions resumable: %d/%d", codeOK, code)
		if codeOK < code {
			logln(cb, "  WARNING: %d Code-tab session(s) may not resume -- their transcript was not found under the Claude Code projects folder.", code-codeOK)
		}
	}
}

func verifyCowork(coworkPhys string) (tot, ok int, folders map[string]bool) {
	folders = map[string]bool{}
	filepath.WalkDir(filepath.Join(coworkPhys, "local-agent-mode-sessions"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "local_") || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		m := readJSON(p)
		if m == nil {
			return nil
		}
		if usf, _ := m["userSelectedFolders"].([]interface{}); usf != nil {
			for _, x := range usf {
				if fs, _ := x.(string); fs != "" {
					folders[fs] = true
				}
			}
		}
		cli, _ := m["cliSessionId"].(string)
		cwd, _ := m["cwd"].(string)
		if cli == "" || cwd == "" {
			return nil
		}
		pj := filepath.Join(strings.TrimSuffix(p, ".json"), ".claude", "projects")
		if !isDir(pj) {
			return nil
		}
		tot++
		if isFile(filepath.Join(pj, mungeCC(cwd), cli+".jsonl")) {
			ok++
		}
		return nil
	})
	return tot, ok, folders
}

// verifyCodeTab resolves Code-tab sessions: <ccPhys>/projects/<munge(cwd)>/
// <cliSessionId>.jsonl, trying originCwd too (the folder the session started in).
func verifyCodeTab(coworkPhys, ccPhys string) (tot, ok int) {
	if ccPhys == "" {
		return 0, 0
	}
	filepath.WalkDir(filepath.Join(coworkPhys, "claude-code-sessions"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "local_") || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		m := readJSON(p)
		if m == nil {
			return nil
		}
		cli, _ := m["cliSessionId"].(string)
		cwd, _ := m["cwd"].(string)
		if cli == "" || cwd == "" {
			return nil
		}
		tot++
		origin, _ := m["originCwd"].(string)
		for _, c := range []string{cwd, origin} {
			if c != "" && isFile(filepath.Join(ccPhys, "projects", mungeCC(c), cli+".jsonl")) {
				ok++
				break
			}
		}
		return nil
	})
	return tot, ok
}

// importPkg restores a package. It returns nil on success (a dry run included)
// and an error when the import stopped; every error is also logged as an
// "ERROR" line, and an import that stopped never logs "IMPORT complete".
func importPkg(pkgDir, mainDest, destOS, destHome, restoreTo, vaultBaseIn string, merge, dryRun bool, cb func(string)) error {
	if isFile(pkgDir) && strings.HasSuffix(strings.ToLower(pkgDir), ".zip") {
		tmp, err := os.MkdirTemp("", "cmimp")
		if err != nil {
			logln(cb, "ERROR temp: %v", err)
			return err
		}
		defer os.RemoveAll(tmp)
		logln(cb, "Extracting %s ...", pkgDir)
		progN, progPct, progTot = 0, -1, 0
		if zr, e := zip.OpenReader(pkgDir); e == nil {
			for _, zf := range zr.File {
				if !zf.FileInfo().IsDir() {
					progTot++
				}
			}
			zr.Close()
		}
		progCb = cb
		defer func() { progCb = nil }()
		if err := unzip(pkgDir, tmp); err != nil {
			logln(cb, "ERROR unzip: %v", err)
			return err
		}
		pkgDir = tmp
		if cb != nil {
			cb("@@S@@Restoring files + rewriting paths\u2026")
			cb("@@P@@65")
		}
	}
	if destOS == "" {
		destOS = osName()
	}
	if destHome == "" {
		destHome, _ = os.UserHomeDir()
	}
	core := filepath.Join(pkgDir, CORE)
	manifest := readJSON(filepath.Join(core, "manifest.json"))
	if manifest == nil {
		logln(cb, "ERROR: no manifest in package")
		return errors.New("no manifest in package")
	}
	srcOS, _ := manifest["source_os"].(string)
	srcHome, _ := manifest["source_home"].(string)
	mainSrc := ""
	if mf, _ := manifest["main_folder"].(map[string]interface{}); mf != nil {
		mainSrc, _ = mf["source_path"].(string)
	}
	getsrc := func(k string) string {
		rts, _ := manifest["roots"].(map[string]interface{})
		if rts == nil {
			return ""
		}
		r, _ := rts[k].(map[string]interface{})
		if r == nil {
			return ""
		}
		s, _ := r["source_path"].(string)
		return s
	}
	srcCowork, srcCC := getsrc("cowork"), getsrc("claude_code")
	natCowork, natCC, natCCJ := defaultRoots(destOS, destHome)
	phys := func(p, sub string) string {
		if restoreTo != "" {
			return filepath.Join(restoreTo, sub)
		}
		return p
	}
	physCowork, physCC, physCCJ := phys(natCowork, "cowork"), phys(natCC, "claude_code"), phys(natCCJ, ".claude.json")
	logln(cb, "IMPORT (%s -> %s)%s", srcOS, destOS, map[bool]string{true: " [merge]", false: " [replace]"}[merge])

	tokens := []*Token{newToken("cowork", srcCowork, srcOS, natCowork), newToken("claude_code", srcCC, srcOS, natCC),
		newToken("main", mainSrc, srcOS, mainDest), newToken("home", srcHome, srcOS, destHome)}
	_ = vaultBaseIn
	type place struct {
		name, dest string
		isMain     bool
	}
	placements := []place{}
	if vm, _ := manifest["vault"].(map[string]interface{}); vm != nil {
		if ents, _ := vm["entries"].([]interface{}); ents != nil {
			for _, e := range ents {
				ent, _ := e.(map[string]interface{})
				if ent == nil {
					continue
				}
				if cp, _ := ent["copied"].(bool); !cp {
					continue
				}
				nm, _ := ent["name"].(string)
				esrc, _ := ent["src"].(string)
				isM, _ := ent["is_main"].(bool)
				if (isM || (mainSrc != "" && norm(esrc) == norm(mainSrc))) && mainDest != "" {
					placements = append(placements, place{nm, mainDest, true})
				} else {
					nd := rewritePathString(esrc, orderTokens(tokens))
					if norm(nd) == norm(esrc) && srcOS != destOS {
						// The folder lived outside every known root (home/main/
						// Claude), so cross-OS its original path is meaningless
						// on this machine -- park it under <home>/ClaudeData/<name>
						// and rewrite references to match.
						nd = joinDest(joinDest(destHome, "ClaudeData"), nm)
					}
					if norm(nd) != norm(esrc) {
						tokens = append(tokens, newToken("data:"+nm, esrc, srcOS, nd))
					}
					placements = append(placements, place{nm, nd, false})
				}
			}
		}
	}
	ufDest := ""
	if sc := filepath.Join(core, "claude_user_files"); isDir(sc) {
		// Claude's user-files folder is a well-known location that MOVED between
		// releases (~/Documents/Claude -> ~/Claude). Rewriting the source path
		// verbatim would drop a legacy machine's artifacts and scheduled tasks
		// where a current Claude never looks, so the destination decides.
		ufDest = userFilesDest(destHome, physCowork)
		if ufSrc := getsrc("user_files"); ufSrc != "" && norm(ufSrc) != norm(ufDest) {
			tokens = append(tokens, newToken("userfiles", ufSrc, srcOS, ufDest))
		}
	}
	tokens = orderTokens(tokens)

	// Claude rewrites its settings when it quits: restoring underneath a running
	// Claude is lost or races. Only this machine's own live roots are guarded;
	// a dry run, or a restore redirected elsewhere, is always allowed.
	if !dryRun && restoreTo == "" && isThisHome(destHome) {
		if running := claudeRunning(); len(running) > 0 {
			logln(cb, "ERROR: %s", runningMessage(running))
			return errors.New("claude is running")
		}
	}

	// claude_desktop_config.json travels, but coworkUserFilesPath inside it points
	// at a folder on THIS machine. Keep the destination's value across the restore
	// instead of overwriting it with the old computer's path.
	liveCfgPath := filepath.Join(physCowork, "claude_desktop_config.json")
	keepUFP := ""
	if cfg := readJSON(liveCfgPath); cfg != nil {
		keepUFP, _ = cfg["coworkUserFilesPath"].(string)
	}
	// The config is pointed at the folder the user files actually went to. When
	// the destination's own setting was valid, userFilesDest already returned it
	// and this is a no-op; when it was stale (unplugged drive, path from an older
	// machine) or when the config just came from the old computer, this is what
	// stops Claude looking somewhere nothing was written.
	want := ufDest
	if want == "" {
		want = keepUFP // nothing restored -- at least don't inherit the old machine's path
	}
	scCowork := filepath.Join(core, "cowork")
	scCC := filepath.Join(core, "claude_code")
	scUF := filepath.Join(core, "claude_user_files")
	scCCJ := filepath.Join(core, "claude_code_home", ".claude.json")
	logw := func(r *Rules) *Rules {
		r.Warn = func(m string) { logln(cb, "%s", m) }
		return r
	}

	// ---- plan: the dry run prints it, the real run acts on it. Nothing on this
	// machine changes until all of it succeeds. ----
	pf := &preflight{tokens: tokens}
	planRules := func(label string, k rootKind, r *Rules) *Rules {
		if dryRun {
			logw(r) // the restore walk logs withheld files; the dry run logs them here
		}
		r.Skipped = func(rel string) {
			if label == "user_files" || isRefusedSecret(k, rel) {
				pf.refused = append(pf.refused, label+"/"+rel)
			} else {
				pf.keptLocal = append(pf.keptLocal, label+"/"+rel)
			}
		}
		return r
	}
	if isDir(scCowork) {
		pf.plan(scCowork, physCowork, "cowork", planRules("cowork", rootDesktop, importRules(rootDesktop, merge)), merge)
	}
	if isDir(scUF) && ufDest != "" {
		pf.plan(scUF, phys(ufDest, "user_files"), "user_files", planRules("user_files", rootDesktop, userFilesRules()), true)
	}
	if isDir(scCC) {
		pf.plan(scCC, physCC, "claude_code", planRules("claude_code", rootCode, importRules(rootCode, merge)), merge)
	}
	coworkReplaced := isDir(scCowork) && !merge
	cfgFrom := ""
	if coworkReplaced {
		if cfg := readJSON(filepath.Join(scCowork, "claude_desktop_config.json")); cfg != nil {
			cfgFrom, _ = cfg["coworkUserFilesPath"].(string)
			if cfgFrom != want && want != "" {
				pf.repoint = [2]string{cfgFrom, want}
			}
		}
	} else if want != "" {
		if cfg := readJSON(liveCfgPath); cfg != nil {
			if cur, _ := cfg["coworkUserFilesPath"].(string); cur != want {
				pf.add(liveCfgPath, "cowork", "claude_desktop_config.json")
				pf.repoint = [2]string{cur, want}
			}
		}
	}
	restoreCCJ := isFile(scCCJ)
	var ccjBytes []byte
	if restoreCCJ && merge && isFile(physCCJ) {
		if b, _, ok := mergedClaudeJSON(scCCJ, physCCJ, tokens); ok {
			if cur, err := os.ReadFile(physCCJ); err != nil || !bytes.Equal(cur, b) {
				pf.add(physCCJ, "claude_code_home", ".claude.json")
			}
		}
	}
	if restoreCCJ && !merge {
		b, _, err := scrubClaudeJSON(scCCJ)
		if err != nil {
			// fail closed: never move the live file away for a copy we cannot scrub
			logln(cb, "  WARNING: the backup's .claude.json does not parse (%v) -- this machine's .claude.json is left as it is.", err)
			restoreCCJ = false
		} else {
			ccjBytes = b
		}
	}
	// replace mode moves whole live roots aside; that move IS their safety copy
	moves := []string{}
	if coworkReplaced {
		moves = append(moves, physCowork)
	}
	if isDir(scCC) && !merge {
		moves = append(moves, physCC)
	}
	if restoreCCJ && !merge {
		moves = append(moves, physCCJ)
	}
	vs := filepath.Join(pkgDir, EXTRA, VAULTSUB)
	if isDir(vs) {
		for _, pl := range placements {
			if !pl.isMain && isDir(filepath.Join(vs, pl.name)) {
				moves = append(moves, phys(pl.dest, filepath.Join("vault", pl.name)))
			}
		}
	}
	safeBase := destHome
	if restoreTo != "" {
		safeBase = restoreTo
	}

	if dryRun {
		logln(cb, "DRY RUN (preview) -- nothing will be written.")
		if isDir(scCowork) {
			logln(cb, "  Would restore Cowork: %d file(s) -> %s", pf.files["cowork"], physCowork)
			conv := 0
			filepath.WalkDir(filepath.Join(scCowork, "local-agent-mode-sessions"), func(p string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), "local_") && strings.HasSuffix(d.Name(), ".json") {
					conv++
				}
				return nil
			})
			logln(cb, "  Conversations in package: %d", conv)
		}
		if isDir(scCC) {
			logln(cb, "  Would restore Claude Code (CLI): %d file(s) -> %s", pf.files["claude_code"], physCC)
		}
		if isDir(scUF) && ufDest != "" {
			logln(cb, "  Would restore user files (artifacts + scheduled tasks): %d file(s) -> %s", pf.files["user_files"], ufDest)
		}
		for _, m := range moves {
			if exists(m) {
				logln(cb, "  Would move aside (kept whole as the safety copy): %s -> %s%s%s", m, strings.TrimRight(m, "/\\"), backupInfix, nowStamp())
			}
		}
		for _, c := range pf.copies {
			logln(cb, "  Would overwrite (different content): %s", c.live)
		}
		if len(pf.copies) > 0 {
			logln(cb, "  Safety copy: %d file(s), %s, would be copied first to %s", len(pf.copies), humanBytes(pf.bytes),
				filepath.Join(safeBase, preRestorePrefix+nowStamp()))
		} else {
			logln(cb, "  Safety copy: not needed -- nothing on this machine would be replaced with different content.")
		}
		for _, rw := range pf.rewrites {
			logln(cb, "  Would rewrite %d path(s) in %s", rw.n, rw.rel)
		}
		for _, k := range pf.keptJSON {
			logln(cb, "  Would leave paths in %s as they are (rewriting them would break its JSON)", k)
		}
		for _, d := range planImportRenames(scCowork, physCowork, scCC, physCC, tokens) {
			logln(cb, "  Would rename transcript folder in %s: %s -> %s", d.Parent, d.From, d.To)
		}
		for _, r := range pf.refused {
			logln(cb, "  Would NOT restore (sign-in, key or machine-bound): %s", r)
		}
		if merge && len(pf.keptLocal) > 0 {
			logln(cb, "  Keeping this machine's own: %s", strings.Join(pf.keptLocal, ", "))
		}
		if pf.repoint[1] != "" {
			logln(cb, "  Would re-point claude_desktop_config.json coworkUserFilesPath: %q -> %q", pf.repoint[0], pf.repoint[1])
		}
		if restoreCCJ {
			if merge {
				logln(cb, "  Would merge .claude.json projects + MCP servers (keeps this machine's login) -> %s", physCCJ)
			} else {
				logln(cb, "  Would restore .claude.json without its sign-in fields -> %s", physCCJ)
			}
		}
		for _, pl := range placements {
			st := ""
			if isDir(pl.dest) {
				st = " (exists -- will merge)"
				if !pl.isMain {
					st = " (exists -- moved aside first)"
				}
			}
			logln(cb, "  Would place data folder %s -> %s%s", pl.name, pl.dest, st)
		}
		if pf.err != nil {
			logln(cb, "  WARNING: the real import would stop here: could not check what it would overwrite (%v).", pf.err)
		}
		if cb != nil {
			cb("@@P@@100")
		}
		announceConnectors(core, cb)
		logln(cb, "PREVIEW complete. Nothing was changed. Click \"Bring everything in\" to apply.")
		return nil
	}

	if pf.err != nil {
		logln(cb, "ERROR: could not check what this import would overwrite (%v). Nothing was restored -- this machine is unchanged.", pf.err)
		return pf.err
	}
	if len(pf.copies) > 0 {
		logln(cb, "  Safety copy: %d file(s), %s, are copied first...", len(pf.copies), humanBytes(pf.bytes))
		dir, n, err := makeSafetyCopies(safeBase, pf.copies)
		if err != nil {
			logln(cb, "ERROR: could not make the pre-restore safety copy (%v). Nothing was restored -- this machine is unchanged.", err)
			return err
		}
		logln(cb, "  Safety copy: %d file(s) this import replaces were copied first to %s", n, dir)
	} else {
		logln(cb, "  Safety copy: not needed -- nothing on this machine is replaced with different content.")
	}
	moved := map[string]string{}
	var movedOrder []string
	for _, p := range moves {
		to, err := backup(p, cb)
		if err != nil {
			// put back whatever this loop already moved, so the machine is unchanged
			for i := len(movedOrder) - 1; i >= 0; i-- {
				orig := movedOrder[i]
				if rerr := fsRename(moved[orig], orig); rerr != nil {
					logln(cb, "  WARNING: could not move %s back to %s (%v) -- move it back by hand.", moved[orig], orig, rerr)
				} else {
					logln(cb, "  put back: %s", orig)
				}
			}
			logln(cb, "ERROR: could not move %s aside before replacing it (%v). Nothing was restored.", p, err)
			return err
		}
		if to != "" {
			moved[p] = to
			movedOrder = append(movedOrder, p)
		}
	}

	// ---- restore ----
	keptJSON := 0 // JSON files/lines the safety net left un-rewritten
	if isDir(scCowork) {
		if merge {
			logln(cb, "  Merging Cowork (keeping login/projects) -> %s", physCowork)
			os.MkdirAll(physCowork, 0755)
			keptJSON += mergeTreeRewrite(scCowork, physCowork, tokens, logw(importRules(rootDesktop, true)))
		} else {
			copyTree(scCowork, physCowork, logw(importRules(rootDesktop, false)))
			keptJSON += rewriteTree(physCowork, tokens)
		}
	}
	if want != "" {
		if cfg := readJSON(liveCfgPath); cfg != nil {
			if cur, _ := cfg["coworkUserFilesPath"].(string); cur != want {
				cfg["coworkUserFilesPath"] = want
				writeJSON(liveCfgPath, cfg)
				logln(cb, "    user-files location on this machine: %s", want)
			}
		}
	}
	if isDir(scUF) && ufDest != "" {
		logln(cb, "  Restoring user files (artifacts + scheduled tasks) -> %s", ufDest)
		keptJSON += mergeTreeRewrite(scUF, phys(ufDest, "user_files"), tokens, logw(userFilesRules()))
	}
	if cb != nil {
		cb("@@P@@80")
	}
	if isDir(scCC) {
		if merge {
			logln(cb, "  Merging Claude Code (keeping credentials) -> %s", physCC)
			os.MkdirAll(physCC, 0755)
			keptJSON += mergeTreeRewrite(scCC, physCC, tokens, logw(importRules(rootCode, true)))
		} else {
			copyTree(scCC, physCC, logw(importRules(rootCode, false)))
			keptJSON += rewriteTree(physCC, tokens)
		}
	}
	if keptJSON > 0 {
		logln(cb, "  Left %d JSON file(s)/line(s) with their old paths: rewriting them would have broken the JSON.", keptJSON)
	}
	renameMungedProjectDirs(physCowork, tokens)
	renameMungedProjectDirs(physCC, tokens)
	if cb != nil {
		cb("@@P@@90")
	}
	if restoreCCJ {
		if merge {
			mergeClaudeJSON(scCCJ, physCCJ, tokens, cb)
		} else {
			// the archive's copy, with the sign-in fields an older Migrator kept
			// removed again -- this machine signs in for itself
			writeFileBytes(physCCJ, ccjBytes)
			rewriteFile(physCCJ, tokens)
		}
	}
	if isDir(vs) && len(placements) > 0 {
		logln(cb, "  Pulling data folders...")
		for _, pl := range placements {
			st := filepath.Join(vs, pl.name)
			if !isDir(st) {
				continue
			}
			if pl.isMain {
				tgt := phys(pl.dest, filepath.Join("main", pl.name))
				if exists(tgt) {
					logln(cb, "    main already at %s -- left untouched", pl.dest)
					continue
				}
				os.MkdirAll(filepath.Dir(tgt), 0755)
				copyTree(st, tgt, noRules())
			} else {
				// the existing folder, if any, was moved aside in the pre-flight
				copyTree(st, phys(pl.dest, filepath.Join("vault", pl.name)), noRules())
			}
		}
	}
	logln(cb, "  Verifying restored setup...")
	verifyImport(physCowork, physCC, cb)
	announceConnectors(core, cb)
	if cb != nil {
		cb("@@P@@100")
	}
	logln(cb, "IMPORT complete. Relaunch Claude, sign in again, reinstall plugins.")
	return nil
}

// ---------------------------------------------------------------------------
// Pre-restore safety copy
// ---------------------------------------------------------------------------

type plannedCopy struct{ live, label, rel string }

// preflight is the import's plan. It collects every LIVE file a non-dry import
// is about to overwrite with different content (the safety copy), and for the
// dry run every rewrite, every refused entry and the config re-point. Planning
// walks the archive with the very same rules and enumeration the restore uses
// (forEachMergeWrite) and computes the exact bytes the restore will write
// (incomingBytesN: scrubbed, path-rewritten, JSON safety net), so it cannot
// miss a file the restore writes.
type preflight struct {
	tokens    []*Token
	copies    []plannedCopy
	seen      map[string]bool
	bytes     int64          // total size of the live files in copies
	files     map[string]int // files each root would restore
	rewrites  []rewriteNote  // files whose paths would be rewritten
	keptJSON  []string       // files the JSON safety net would leave as they are
	refused   []string       // entries refused as sign-in / key / machine-bound
	keptLocal []string       // merge: this machine's own top-level entries kept
	repoint   [2]string      // claude_desktop_config.json coworkUserFilesPath from -> to
	err       error
}

type rewriteNote struct {
	rel string
	n   int
}

func (pf *preflight) add(live, label, rel string) {
	if pf.seen == nil {
		pf.seen = map[string]bool{}
	}
	if pf.seen[live] {
		return
	}
	pf.seen[live] = true
	if fi, err := os.Stat(live); err == nil {
		pf.bytes += fi.Size()
	}
	pf.copies = append(pf.copies, plannedCopy{live, label, rel})
}

// plan walks one staged root. compare=true means the restore merges into the
// live root, so live files overwritten with different content are planned for
// the safety copy (replace mode moves the whole root aside instead).
func (pf *preflight) plan(staged, live, label string, r *Rules, compare bool) {
	if pf.files == nil {
		pf.files = map[string]int{}
	}
	forEachMergeWrite(staged, live, r, func(p, out string, data []byte) {
		pf.files[label]++
		rel, _ := filepath.Rel(live, out)
		inc, n, kept, err := incomingBytesN(p, data, pf.tokens)
		if err != nil {
			if compare && pf.err == nil {
				pf.err = fmt.Errorf("%s: %v", out, err)
			}
			return
		}
		if n > 0 {
			pf.rewrites = append(pf.rewrites, rewriteNote{label + "/" + filepath.ToSlash(rel), n})
		}
		if kept > 0 {
			pf.keptJSON = append(pf.keptJSON, label+"/"+filepath.ToSlash(rel))
		}
		if !compare || pf.err != nil {
			return
		}
		d, err := overwritesWithBytes(p, out, inc)
		if err != nil {
			pf.err = fmt.Errorf("%s: %v", out, err)
			return
		}
		if d {
			pf.add(out, label, rel)
		}
	})
}

// planMerge is plan for a merge into live (kept for the tests' sake).
func (pf *preflight) planMerge(staged, live, label string, r *Rules) {
	pf.plan(staged, live, label, r, true)
}

// overwritesWithDifferent reports whether writing staged file p (or data) over
// live would change live: false when live does not exist or is a directory
// (nothing to lose), or when its bytes equal the incoming bytes (size first,
// then content). An error means the comparison itself failed -- the caller
// treats that as "cannot guarantee a safety copy" and aborts.
func overwritesWithDifferent(p, live string, data []byte, tokens []*Token) (bool, error) {
	if _, err := os.Stat(live); os.IsNotExist(err) {
		return false, nil
	}
	inc, err := incomingBytes(p, data, tokens)
	if err != nil {
		return false, err
	}
	return overwritesWithBytes(p, live, inc)
}

// overwritesWithBytes is overwritesWithDifferent with the incoming bytes
// already computed (nil = the staged file is copied verbatim).
func overwritesWithBytes(p, live string, inc []byte) (bool, error) {
	li, err := os.Stat(live)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if li.IsDir() {
		return false, nil
	}
	if inc != nil {
		if li.Size() != int64(len(inc)) {
			return true, nil
		}
		cur, err := os.ReadFile(live)
		if err != nil {
			return false, err
		}
		return !bytes.Equal(cur, inc), nil
	}
	// copied verbatim (too large / binary): compare the files themselves
	si, err := os.Stat(p)
	if err != nil {
		return false, err
	}
	if si.Size() != li.Size() {
		return true, nil
	}
	same, err := sameFileBytes(p, live)
	return !same, err
}

// isRefusedSecret reports whether an entry the import rules leave out is
// credential, key or machine-bound material (as opposed to this machine's own
// caches and window state that a merge keeps).
func isRefusedSecret(k rootKind, rel string) bool {
	name := filepath.Base(filepath.FromSlash(rel))
	if isSecretName(name) || matchGlob(name, browserCredentialStores) {
		return true
	}
	return !strings.Contains(rel, "/") && topOnlyFor(k)[name]
}

// isThisHome reports whether destHome is this machine's own home folder.
func isThisHome(destHome string) bool {
	h, err := os.UserHomeDir()
	return err == nil && destHome != "" && norm(h) == norm(destHome)
}

// planImportRenames is what renameMungedProjectDirs will do after the restore:
// the transcript folders that arrive from the archive (planned on the staged
// tree, reported at their live location) plus any already-live folder the same
// rule renames.
func planImportRenames(scCowork, physCowork, scCC, physCC string, tokens []*Token) []dirRename {
	maps := mungeMapsFromTokens(tokens)
	out := []dirRename{}
	seen := map[string]bool{}
	add := func(d dirRename) {
		k := d.Parent + "\x00" + d.From
		if !seen[k] {
			seen[k] = true
			out = append(out, d)
		}
	}
	for _, pr := range [][2]string{{scCowork, physCowork}, {scCC, physCC}} {
		if isDir(pr[0]) {
			for _, d := range planMungedRenames(pr[0], maps) {
				if rel, err := filepath.Rel(pr[0], d.Parent); err == nil {
					d.Parent = filepath.Join(pr[1], rel)
				}
				add(d)
			}
		}
		if isDir(pr[1]) {
			for _, d := range planMungedRenames(pr[1], maps) {
				add(d)
			}
		}
	}
	return out
}

func sameFileBytes(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	ba, bb := make([]byte, 1<<16), make([]byte, 1<<16)
	for {
		na, ea := io.ReadFull(fa, ba)
		nb, eb := io.ReadFull(fb, bb)
		if na != nb || !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		aEnd := ea == io.EOF || ea == io.ErrUnexpectedEOF
		bEnd := eb == io.EOF || eb == io.ErrUnexpectedEOF
		if ea != nil && !aEnd {
			return false, ea
		}
		if eb != nil && !bEnd {
			return false, eb
		}
		if aEnd || bEnd {
			return aEnd && bEnd, nil
		}
	}
}

// makeSafetyCopies copies every planned live file to
// <base>/ClaudeMigratorPreRestore_<stamp>/<root-label>/<relative path>
// (directories 0700, files 0600). Any failure -- the folder cannot be created,
// a read error, a short write -- is returned, and the caller aborts the import
// before changing anything.
func makeSafetyCopies(base string, copies []plannedCopy) (string, int, error) {
	dir := filepath.Join(base, "ClaudeMigratorPreRestore_"+nowStamp())
	for i := 2; exists(dir); i++ {
		dir = filepath.Join(base, fmt.Sprintf("ClaudeMigratorPreRestore_%s_%d", nowStamp(), i))
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return dir, 0, err
	}
	n := 0
	for _, c := range copies {
		dst := filepath.Join(dir, c.label, c.rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return dir, n, err
		}
		if err := copyExact(c.live, dst); err != nil {
			return dir, n, fmt.Errorf("%s: %v", c.live, err)
		}
		n++
	}
	return dir, n, nil
}

// copyExact copies src to a NEW file dst (mode 0600) and fails on any read
// error, short write or close error.
func copyExact(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if err == nil && n != fi.Size() {
		err = io.ErrShortWrite
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
