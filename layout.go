package main

import (
	"path/filepath"
)

// ---------------------------------------------------------------------------
// Everything this tool believes about Claude Desktop's on-disk layout lives
// here, so a future Claude release only needs this one file re-checked.
//
// Sources (verified July 2026):
//   - Claude Desktop "User identity and local data" documentation
//   - Claude Code Desktop "Schedule recurring tasks" documentation
//   - Claude Desktop changelog
// ---------------------------------------------------------------------------

// secretDirs are directories holding live credentials for helper processes.
// They are per-machine and short-lived, and the app re-creates them on demand.
// They must never enter an archive and must never be restored -- including from
// an archive written by an older version of this tool, at any depth.
var secretDirs = map[string]bool{
	// file-based credentials for Code tab sessions (Google Cloud ADC / AWS config)
	"ccd-session-secrets": true,
}

// secretGlobs are file-name patterns holding live credentials or host identity.
//
//	host-creds-<random-id>.json holds the resolved inference credential
//	(bearer token or API key) plus the endpoint, for worker processes.
var secretGlobs = []string{
	"host-creds-*.json",
	".credentials.json", "*.credentials.json",
	".audit-key", "*.audit-key",
	"buddy-tokens.json",
	"ant-device-registry.json", "ant-did",
}

// secretTrees are directory names that are machine-bound pairings rather than
// credentials proper, but must never travel for the same reason.
var secretTrees = map[string]bool{
	"ChromeNativeHost": true,
}

// topOnlyExcludeDirs are excluded ONLY at the top level of a captured root, and
// only for the walks that opt in (see skipWalkDir's "/name" convention).
// "claude-code" at the root of Claude's data folder is the downloaded,
// architecture-specific runtime; deeper in the tree -- or anywhere in the user's
// own folders -- the same name can legitimately be a plugin or their own code,
// and must be kept.
var topOnlyExcludeDirs = map[string]bool{
	"claude-code": true,
}

// machineCoworkRoots records the Claude data folders this machine actually has,
// as resolved at startup (including the Windows MSIX redirect and the non-C:
// drive sweep). userFilesRoot's home-relative fallbacks are only valid for one
// of these -- exporting some other install must not sweep in the local home's
// files, but a perfectly normal install on D: must not be treated as foreign.
var machineCoworkRoots []string

func registerMachineCoworkRoot(p string) {
	if p == "" {
		return
	}
	for _, e := range machineCoworkRoots {
		if norm(e) == norm(p) {
			return
		}
	}
	machineCoworkRoots = append(machineCoworkRoots, p)
}

// isSecretName reports whether an entry is credential or pairing material.
func isSecretName(name string) bool {
	return secretDirs[name] || secretTrees[name] || matchGlob(name, secretGlobs)
}

// isDefaultCoworkRoot reports whether the folder the user selected is this
// machine's own Claude data folder. The user-files fallbacks below are relative
// to the local home, so they are only valid for the local install -- exporting
// some other install (an external drive, another user's folder) must not sweep
// in the local home's Claude files.
func isDefaultCoworkRoot(coworkRoot, home string) bool {
	if coworkRoot == "" || home == "" {
		return false
	}
	for _, e := range machineCoworkRoots {
		if norm(coworkRoot) == norm(e) {
			return true
		}
	}
	def, _, _ := defaultRoots(osName(), home)
	if norm(coworkRoot) == norm(def) {
		return true
	}
	// Windows MSIX redirect of the same install
	msix := filepath.Join(home, "AppData", "Local", "Packages", "Claude_pzs8sxrjxfjjc", "LocalCache", "Roaming", "Claude")
	return norm(coworkRoot) == norm(msix)
}

// userFilesRoot resolves the folder where Claude writes user-visible outputs:
// artifacts, scheduled-task results and (on current builds) Cowork project
// working folders under Projects/.
//
// Resolution order:
//  1. coworkUserFilesPath from the selected install's claude_desktop_config.json
//  2. ~/Claude           -- current default
//  3. ~/Documents/Claude -- legacy installs
//
// Steps 2 and 3 only apply when the selected folder is this machine's own Claude
// install. Returns "" when nothing is found.
func userFilesRoot(coworkRoot, home string) string {
	if coworkRoot != "" {
		if cfg := readJSON(filepath.Join(coworkRoot, "claude_desktop_config.json")); cfg != nil {
			if p, _ := cfg["coworkUserFilesPath"].(string); p != "" && isDir(p) {
				return p
			}
		}
	}
	if !isDefaultCoworkRoot(coworkRoot, home) {
		return ""
	}
	for _, cand := range []string{
		filepath.Join(home, "Claude"),
		filepath.Join(home, "Documents", "Claude"),
	} {
		if isDir(cand) {
			return cand
		}
	}
	return ""
}

// userFilesDest decides where user files belong on the DESTINATION machine.
//
// It deliberately does not path-rewrite the source location. The user-files root
// is a well-known folder whose location changed between Claude releases
// (~/Documents/Claude -> ~/Claude): translating the source path verbatim would
// drop a legacy machine's artifacts and scheduled tasks into ~/Documents/Claude
// on a current machine, where Claude never looks for them.
//
//  1. the destination's own coworkUserFilesPath, when Claude is already installed
//  2. an existing <home>/Claude
//  3. an existing <home>/Documents/Claude (destination is a legacy install)
//  4. <home>/Claude -- the current default
func userFilesDest(destHome, liveCoworkRoot string) string {
	if liveCoworkRoot != "" {
		if cfg := readJSON(filepath.Join(liveCoworkRoot, "claude_desktop_config.json")); cfg != nil {
			// only trust it if it exists or could be created -- a stale setting
			// pointing at an unplugged drive must not swallow the restore
			if p, _ := cfg["coworkUserFilesPath"].(string); p != "" && (isDir(p) || isDir(filepath.Dir(p))) {
				return p
			}
		}
	}
	current := joinDest(destHome, "Claude")
	legacy := joinDest(joinDest(destHome, "Documents"), "Claude")
	if isDir(current) {
		return current
	}
	if isDir(legacy) {
		return legacy
	}
	return current
}

func init() {
	// Single source of truth: splice the secret lists into every exclusion set,
	// so adding one entry above is genuinely enough.
	for k := range secretDirs {
		excludeDirs[k] = true
		coworkMergeSkip[k] = true
	}
	for k := range secretTrees {
		excludeDirs[k] = true
		coworkMergeSkip[k] = true
	}
	for k := range topOnlyExcludeDirs {
		excludeDirs["/"+k] = true // depth-1 of a captured root only
		coworkMergeSkip[k] = true // and the merge loop skips it by name
	}
	for _, g := range secretGlobs {
		if !matchGlobExact(excludeGlobs, g) {
			excludeGlobs = append(excludeGlobs, g)
		}
	}
}

func matchGlobExact(list []string, want string) bool {
	for _, g := range list {
		if g == want {
			return true
		}
	}
	return false
}

// importSkipDirs / importSkipGlobs are what import refuses to write, at every
// depth, in BOTH merge and replace mode. They are derived from the export
// exclusions so the two can never drift apart.
func importSkipDirs() map[string]bool {
	m := map[string]bool{}
	for k := range secretDirs {
		m[k] = true
	}
	for k := range secretTrees {
		m[k] = true
	}
	return m
}

func importSkipGlobs() []string { return secretGlobs }

// importSkipDirsRoot is for restores that walk a whole captured root (replace
// mode). The per-entry merge loop must NOT use it: re-rooting the walk at each
// top-level entry would move the depth-1 rule down a level and start dropping
// plugins named "claude-code".
func importSkipDirsRoot() map[string]bool {
	m := importSkipDirs()
	for k := range topOnlyExcludeDirs {
		m["/"+k] = true
	}
	return m
}

// userFilesExcludeDirs / userFilesExcludeGlobs guard Claude's user-files folder.
// It is the user's own content, so the filter is light -- but credential material
// is refused here too, at every depth.
func userFilesExcludeDirs() map[string]bool {
	m := map[string]bool{}
	for k := range dataExcludeDirs {
		m[k] = true
	}
	for k := range secretDirs {
		m[k] = true
	}
	return m
}

func userFilesExcludeGlobs() []string {
	return append(append([]string{}, dataExcludeGlobs...), secretGlobs...)
}

// inUserFiles reports whether a folder the user chose to vault already lives
// inside Claude's user-files root, which the core backup captures in full.
// Without this, picking a project under ~/Claude/Projects would copy the same
// bytes into the archive twice. It takes the ALREADY-RESOLVED root so the
// counting pass and the writing pass cannot disagree mid-export.
func inUserFiles(src, userFiles string) bool {
	if userFiles == "" || src == "" {
		return false
	}
	return norm(src) == norm(userFiles) || isSub(src, userFiles)
}
