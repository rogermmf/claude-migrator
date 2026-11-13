package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const CORE = "01_Claude_Core"

const EXTRA = "02_Claude_Extra"

const SKILLSBK = "skills_backup"

const VAULTSUB = "data_vault"

func skillName(p string) string {
	data, _ := os.ReadFile(p)
	re := regexp.MustCompile("(?mi)^\\s*name:\\s*(.+?)\\s*$")
	if m := re.FindStringSubmatch(string(data)); m != nil {
		return strings.Trim(strings.TrimSpace(m[1]), "\"'")
	}
	return filepath.Base(filepath.Dir(p))
}

// findSkills lists skill folders (a folder holding SKILL.md) inside Claude's
// two roots. The walk honours the same export rules as the archive itself: a
// skill under an excluded directory (vm_bundles, node_modules, sessions, a
// secret folder...) is not found, so skills_backup can never become a side
// channel for something the core backup leaves out.
func findSkills(cowork, claudeCode string) []map[string]string {
	out := []map[string]string{}
	seen := map[string]bool{}
	for _, rt := range []struct {
		root string
		kind rootKind
	}{{cowork, rootDesktop}, {claudeCode, rootCode}} {
		root := rt.root
		if !isDir(root) {
			continue
		}
		forEachKept(root, exportRules(rt.kind), func(p, rel string, data []byte) {
			if !strings.EqualFold(filepath.Base(p), "SKILL.md") {
				return
			}
			dir := filepath.Dir(p)
			if seen[dir] {
				return
			}
			seen[dir] = true
			typ := "skill"
			pl := strings.ToLower(strings.ReplaceAll(dir, "\\", "/"))
			if strings.Contains(pl, "plugin_") {
				typ = "plugin"
			} else if strings.Contains(pl, "/user/") {
				typ = "user"
			} else if strings.Contains(pl, "example") {
				typ = "example"
			}
			out = append(out, map[string]string{"name": skillName(p), "type": typ, "path": dir})
		})
	}
	return out
}

func export(cowork, claudeCode, ccjson, mainPath, mainLabel, outDir, name, sourceOS string,
	includeSkills bool, vaultFolders []string, vaultDest string, includeMain bool, cb func(string)) string {
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	if name == "" {
		name = backupName()
	}
	os.MkdirAll(outDir, 0755)
	zipPath := filepath.Join(outDir, name+".zip")
	f, err := os.Create(zipPath)
	if err != nil {
		logln(cb, "ERROR creating zip: %v", err)
		return ""
	}
	zw := zip.NewWriter(f)
	logln(cb, "EXPORT -> %s", zipPath)
	progCb = cb
	progN = 0
	progPct = -1
	progTot = 0
	if isDir(cowork) {
		progTot += countTree(cowork, exportRules(rootDesktop))
	}
	if isDir(claudeCode) {
		progTot += countTree(claudeCode, exportRules(rootCode))
	}
	skills := []map[string]string{}
	if includeSkills {
		skills = findSkills(cowork, claudeCode)
		for _, sk := range skills {
			progTot += countTree(sk["path"], skillRules())
		}
	}
	ufp := userFilesRoot(cowork, home)
	for _, src := range vaultFolders {
		sameMain := mainPath != "" && norm(src) == norm(mainPath)
		strictIn := mainPath != "" && isSub(src, mainPath) && !sameMain
		if isDir(src) && !strictIn && !(sameMain && !includeMain) && !inUserFiles(src, ufp) {
			progTot += countTree(src, dataRules())
		}
	}
	if isDir(ufp) {
		progTot += countTree(ufp, userFilesRules())
	}
	defer func() { progCb = nil }()
	roots := map[string]interface{}{}
	// the writing passes log every file they withhold (a .claude.json copy that
	// does not parse cannot be scrubbed, so it is left out rather than shipped)
	withWarn := func(r *Rules) *Rules {
		r.Warn = func(s string) { logln(cb, "%s", s) }
		return r
	}
	if isDir(cowork) {
		fl, b := zipAddTree(zw, cowork, "01_Claude_Core/cowork", withWarn(exportRules(rootDesktop)))
		roots["cowork"] = map[string]interface{}{"present": true, "source_path": cowork, "files": fl, "bytes": b}
		logln(cb, "  [Core] Cowork: %d files, %.1f MB", fl, float64(b)/1e6)
	} else {
		roots["cowork"] = map[string]interface{}{"present": false, "source_path": cowork}
	}
	if isDir(ufp) {
		fl, b := zipAddTree(zw, ufp, "01_Claude_Core/claude_user_files", withWarn(userFilesRules()))
		roots["user_files"] = map[string]interface{}{"present": true, "source_path": ufp, "files": fl, "bytes": b}
		logln(cb, "  [Core] User files (artifacts, scheduled tasks, project folders) from %s: %d files, %.1f MB", ufp, fl, float64(b)/1e6)
		if fl == 0 {
			logln(cb, "    WARNING: that folder read as empty. If it is not empty, this backup is missing your artifacts and scheduled tasks -- check the folder's permissions, then export again.")
		}
	}
	if isDir(claudeCode) {
		fl, _ := zipAddTree(zw, claudeCode, "01_Claude_Core/claude_code", withWarn(exportRules(rootCode)))
		roots["claude_code"] = map[string]interface{}{"present": true, "source_path": claudeCode, "files": fl}
	} else {
		roots["claude_code"] = map[string]interface{}{"present": false, "source_path": claudeCode}
	}
	if isFile(ccjson) {
		scrubbed, dropped, err := scrubClaudeJSON(ccjson)
		switch {
		case err != nil:
			// Unreadable config: it may still contain an API key, so it is left
			// out rather than shipped blind. Claude Code rebuilds this file.
			logln(cb, "  WARNING: could not read .claude.json (%v) -- leaving it out of the backup so no"+
				" credential is copied blind. Your Claude Code project list will rebuild itself.", err)
			roots["claude_code_json"] = map[string]interface{}{"present": false, "source_path": ccjson, "skipped": "unreadable"}
		default:
			// scrubbed is the file's own bytes when nothing had to be dropped
			zipAddFileBytes(zw, "01_Claude_Core/claude_code_home/.claude.json", scrubbed)
			if dropped > 0 {
				logln(cb, "  Left %d sign-in field(s) out of .claude.json -- you sign in again on the new machine.", dropped)
			}
			roots["claude_code_json"] = map[string]interface{}{"present": true, "source_path": ccjson}
		}
	} else {
		roots["claude_code_json"] = map[string]interface{}{"present": false, "source_path": ccjson}
	}
	if includeSkills {
		used := map[string]bool{}
		n := 0
		for _, sk := range skills {
			base := safeName(sk["name"])
			nm := base
			i := 2
			for used[sk["type"]+"/"+nm] {
				nm = base + "_" + fmt.Sprint(i)
				i++
			}
			used[sk["type"]+"/"+nm] = true
			zipAddTree(zw, sk["path"], "02_Claude_Extra/skills_backup/"+sk["type"]+"/"+nm, withWarn(skillRules()))
			n++
		}
		if n > 0 {
			logln(cb, "  [Extra] Backed up %d skills", n)
		}
	}
	vaultEntries := []map[string]interface{}{}
	if len(vaultFolders) > 0 {
		logln(cb, "  [Extra] Vaulting data folder(s)...")
		used := map[string]bool{}
		for _, src := range vaultFolders {
			sameMain := mainPath != "" && norm(src) == norm(mainPath)
			strictIn := mainPath != "" && isSub(src, mainPath) && !sameMain
			base := safeName(filepath.Base(strings.TrimRight(src, "/\\")))
			nm := base
			i := 2
			for used[nm] {
				nm = base + "_" + fmt.Sprint(i)
				i++
			}
			used[nm] = true
			ent := map[string]interface{}{"src": src, "name": nm, "inside_main": strictIn || sameMain, "is_main": sameMain, "copied": false}
			if inUserFiles(src, ufp) {
				// already captured in the core as part of Claude's user-files
				// folder -- copying it again would double the archive
				logln(cb, "    already in the core backup (Claude user files): %s", src)
				vaultEntries = append(vaultEntries, ent)
				continue
			}
			if strictIn {
				logln(cb, "    skip (inside main): %s", src)
			} else if sameMain && !includeMain {
				logln(cb, "    skip main folder -- migrate yourself: %s", src)
			} else if isDir(src) {
				fl, b := zipAddTree(zw, src, "02_Claude_Extra/data_vault/"+nm, dataRules())
				ent["copied"] = true
				ent["files"] = fl
				ent["bytes"] = b
				logln(cb, "    vaulted %s (%d files)", src, fl)
			} else {
				logln(cb, "    not found: %s", src)
			}
			vaultEntries = append(vaultEntries, ent)
		}
	}
	manifest := map[string]interface{}{
		"tool": TOOL, "version": VERSION, "schema": 3, "created_utc": time.Now().UTC().Format(time.RFC3339),
		"source_os": sourceOS, "source_hostname": host, "source_home": home, "roots": roots,
		"main_folder": map[string]interface{}{"label": mainLabel, "source_path": mainPath},
		"vault":       map[string]interface{}{"built": len(vaultEntries) > 0, "external": false, "entries": vaultEntries},
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	zipAddFileBytes(zw, "01_Claude_Core/manifest.json", mb)
	ob, _ := json.MarshalIndent(map[string]interface{}{"tool": TOOL, "version": VERSION, "source_os": sourceOS,
		"include_skills": includeSkills, "data_backup": len(vaultFolders) > 0}, "", "  ")
	zipAddFileBytes(zw, "migration_options.json", ob)
	zipAddFileBytes(zw, "README_RESTORE.txt", []byte("Open Claude Migrator on the new computer, choose Import, pick this .zip.\nThen relaunch Claude, sign in again, and reinstall plugins.\n"))
	zipAddFileBytes(zw, "connections.html", []byte(connectionsHTML(enumerateConnections(cowork, claudeCode, ccjson, true), findSkills(cowork, claudeCode), enumerateConnectors(cowork, claudeCode, ccjson), host)))
	if cl := enumerateConnectors(cowork, claudeCode, ccjson); len(cl) > 0 {
		sort.Strings(cl)
		cb2, _ := json.Marshal(map[string]interface{}{"connectors": cl})
		zipAddFileBytes(zw, CORE+"/connectors.json", cb2)
		logln(cb, "  Connectors recorded: %d (machine-bound -- you'll reconnect them after import)", len(cl))
	}
	zw.Close()
	f.Close()
	if cb != nil {
		cb("@@S@@Verifying archive\u2026")
		cb("@@P@@97")
	}
	if zr, err := zip.OpenReader(zipPath); err == nil {
		n := len(zr.File)
		zr.Close()
		logln(cb, "  verified zip: %d entries", n)
	} else {
		logln(cb, "  WARNING: zip verify failed: %v", err)
	}
	if cb != nil {
		cb("@@P@@100")
	}
	logln(cb, "EXPORT done -> %s", zipPath)
	return zipPath
}

// credentialJSONKeys are top-level keys of a .claude.json that hold sign-in
// material or device identity rather than configuration. They are removed on
// export (from ~/.claude.json and from every copy named .claude.json inside the
// captured roots) and from every .claude.json an import writes from an archive:
// the user signs in on the new machine anyway, and a backup zip is a file that
// gets emailed, synced and uploaded.
var credentialJSONKeys = []string{"primaryApiKey", "customApiKeyResponses", "oauthAccount", "userID",
	"machineID", "accessToken", "refreshToken"}

// scrubClaudeJSON returns the file with those keys removed and how many were
// dropped. It fails CLOSED: an unparseable file returns an error so the caller
// leaves it out entirely, rather than shipping a file that may still hold a key.
// When nothing had to be dropped it returns the file's own bytes unchanged.
func scrubClaudeJSON(path string) ([]byte, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	return scrubClaudeJSONBytes(raw)
}

// scrubClaudeJSONBytes is scrubClaudeJSON for bytes already in memory. The
// returned slice is never nil on success.
func scrubClaudeJSONBytes(raw []byte) ([]byte, int, error) {
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, 0, err
	}
	dropped := 0
	for _, k := range credentialJSONKeys {
		if _, ok := m[k]; ok {
			delete(m, k)
			dropped++
		}
	}
	if dropped == 0 {
		if raw == nil {
			raw = []byte{}
		}
		return raw, 0, nil
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, 0, err
	}
	return b, dropped, nil
}
