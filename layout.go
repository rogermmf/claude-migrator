package main

import (
	"fmt"
	"path/filepath"
	"strings"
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

// ---------------------------------------------------------------------------
// Exclusion lists. Every walk in the tool takes its policy from a *Rules value
// built by one of the constructors further down (exportRules, importRules,
// userFilesRules, skillRules, dataRules), and every constructor is assembled
// from the lists below -- so adding a name here is genuinely enough, and the
// export filter, the import refusal and the counting/size passes cannot drift.
// ---------------------------------------------------------------------------

// secretDirs are directories holding live credentials for helper processes.
// They are per-machine and short-lived, and the app re-creates them on demand.
// They must never enter an archive and must never be restored -- including from
// an archive written by an older version of this tool, at any depth.
var secretDirs = map[string]bool{
	// file-based credentials for Code tab sessions (Google Cloud ADC / AWS config)
	"ccd-session-secrets": true,
}

// secretGlobs are file-name patterns holding live credentials, key material,
// host identity or the signed-in account. Refused at ANY depth, in every walk
// (Claude's data folders and the user-files folder alike).
//
//	host-creds-<random-id>.json holds the resolved inference credential
//	(bearer token or API key) plus the endpoint, for worker processes.
//	link-key is per-pairing key material (0600) next to spaces-present markers.
//	ssh-remote-server-state.json / remote-control-state.json hold remote
//	pairing tokens and identities once remote sessions are used.
//	.claude.json.<anything> are Claude Code's own backup / temp copies of
//	~/.claude.json: full copies of the signed-in account (oauthAccount, userID).
//	Only the file named exactly ".claude.json" travels, and only scrubbed.
var secretGlobs = []string{
	"host-creds-*.json",
	".credentials.json", "*.credentials.json",
	".audit-key", "*.audit-key",
	"link-key",
	"buddy-tokens.json",
	"ant-device-registry.json", "ant-did",
	"ssh-remote-server-state.json", "remote-control-state.json",
	".claude.json.*", ".claude.json~", ".claude.json__backup__*",
}

// secretTrees are directory names that are machine-bound pairings rather than
// credentials proper, but must never travel for the same reason.
var secretTrees = map[string]bool{
	"ChromeNativeHost": true,
}

// browserCredentialStores are Chromium's sign-in stores. Claude Desktop is an
// Electron app, so its data folder holds the same files a browser profile does:
// the cookie jar (session cookies), trust tokens and network state. These names
// are reserved by Chromium, so they are refused at ANY depth inside Claude's own
// data folders (a nested copy, e.g. in a webview partition, is the same kind of
// store) -- but not in the user's own folders, where "Cookies" may be a recipe.
var browserCredentialStores = []string{
	"Cookies", "Cookies-journal",
	"Trust Tokens", "Trust Tokens-journal",
	"Network Persistent State",
}

// Depth-1-only names. These names are common deeper in the tree (a plugin's
// config.json, a folder of the user's own called "sessions"), so they are
// excluded ONLY as a direct child of the named root, and only for that root:
// a Desktop-root rule never fires in the Claude Code root and vice versa, and
// none of them fires in the user-files folder, the vault or a skill folder.
// A name matches a file or a directory.

// coreTopOnly applies to depth 1 of BOTH Claude roots.
//
//	claude-code: the downloaded, architecture-specific runtime. Deeper in the
//	tree -- or anywhere in the user's own folders -- the same name can
//	legitimately be a plugin or their own code, and must be kept.
var coreTopOnly = map[string]bool{
	"claude-code": true,
}

// desktopTopOnly applies to depth 1 of the Claude Desktop data folder only.
//
//	config.json   Electron app store: holds the oauth:tokenCache* keys
//	Preferences   holds the webauthn metadata secret + device-id salt
//	Local State   holds os_crypt.encrypted_key, the key that wraps the rest
//	fcache        a cache FILE (the "fcache" entry in excludeDirs only ever
//	              matched a directory, so the file used to travel)
var desktopTopOnly = map[string]bool{
	"config.json": true,
	"Preferences": true,
	"Local State": true,
	"fcache":      true,
}

// codeTopOnly applies to depth 1 of the Claude Code home (~/.claude) only.
//
//	sessions  live per-process registry (<pid>.json) plus per-process key
//	          files (<pid>.<hex>.key, 0600). Meaningless on another machine
//	          and key material besides.
var codeTopOnly = map[string]bool{
	"sessions": true,
}

// desktopKeepIn lists, per top-level directory of the Claude Desktop data
// folder, directory names that excludeDirs would otherwise drop below it.
// "Claude Extensions/<ext>/node_modules" IS the installed extension: without it
// the restored extension is registered as installed but cannot run.
var desktopKeepIn = map[string]map[string]bool{
	"Claude Extensions": {"node_modules": true},
}

// excludeDirs are directory names left out of Claude's data folders at any
// depth on EXPORT: caches, logs, runtimes, VM images, and per-machine state.
var excludeDirs = map[string]bool{
	"Cache": true, "cache": true, "Code Cache": true, "GPUCache": true, "DawnCache": true,
	"DawnGraphiteCache": true, "GraphiteDawnCache": true, "DawnWebGPUCache": true,
	"ShaderCache": true, "GrShaderCache": true,
	"blob_storage": true, "Service Worker": true, "Crashpad": true, "CrashpadMetrics": true,
	"logs": true, "Log": true, "Local Storage": true, "Session Storage": true, "IndexedDB": true,
	"Network": true, "Partitions": true, "component_crx_cache": true, "extensions_crx_cache": true,
	"node_modules": true, ".git": true, ".bin": true, "vm_bundles": true,
	"claude-code-vm": true, "pending-uploads": true, "sentry": true, "fcache": true,
	"file-history": true, "debug": true, "telemetry": true, "statsig": true, "ide": true, "tasks": true,
}

// excludeGlobs are file-name patterns left out of Claude's data folders at any
// depth on EXPORT (locks, logs, window state, server-side caches).
var excludeGlobs = []string{"window-state.json", "cowork-clientdata-cache.json", "cowork-gb-cache.json",
	"cowork-policy-limits-cache.json", "*.lock", "LOCK", "*.ldb", "*.log", "*.tmp", "*.old", ".DS_Store",
	"Thumbs.db", "Singleton*", "*.sock", "lockfile", "history.jsonl",
	// originals kept beside a file by `fixpaths` (a local undo copy, never data)
	"*.before-pathfix-*"}

// dataExcludeDirs / dataExcludeGlobs guard the user's own folders (vault,
// user files): the filter is deliberately light.
var dataExcludeDirs = map[string]bool{".git": true}

var dataExcludeGlobs = []string{".DS_Store", "Thumbs.db", "*.tmp"}

// coworkMergeSkip are TOP-LEVEL names of the Claude Desktop data folder that a
// MERGE import leaves alone so the destination keeps its own (login, caches,
// device identity). Replace mode restores the whole root, so it does not use
// this list -- which is why every credential-bearing name ALSO sits in one of
// the always-refused lists above.
var coworkMergeSkip = map[string]bool{"window-state.json": true, "sentry": true, "pending-uploads": true,
	"claude-code-vm": true, "Local Storage": true, "IndexedDB": true, "Session Storage": true, "Network": true,
	"Cache": true, "Code Cache": true, "GPUCache": true, "DawnCache": true, "DawnGraphiteCache": true,
	"GraphiteDawnCache": true, "DawnWebGPUCache": true, "ShaderCache": true, "GrShaderCache": true,
	"blob_storage": true, "Service Worker": true, "Crashpad": true, "vm_bundles": true}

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
	// Windows: every folder this same install may use (Claude-Data and its
	// subfolders, the classic folder, the MSIX redirect). An older copy left by
	// a move is still this machine's own data.
	for _, c := range windowsCoworkCandidates(filepath.Join(home, "AppData", "Roaming"), filepath.Join(home, "AppData", "Local")) {
		if norm(coworkRoot) == norm(c) {
			return true
		}
	}
	if osName() == "windows" {
		for _, c := range windowsCoworkCandidates(winAppData(home), winLocalAppData(home)) {
			if norm(coworkRoot) == norm(c) {
				return true
			}
		}
	}
	return false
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

// ---------------------------------------------------------------------------
// Walk policies
// ---------------------------------------------------------------------------

// rootKind names which captured root a walk covers, so depth-1 rules fire only
// in the root they belong to.
type rootKind int

const (
	rootDesktop rootKind = iota // Claude Desktop data folder ("cowork")
	rootCode                    // Claude Code home (~/.claude)
)

// Rules is one walk's exclusion policy. Every tree walk in the tool -- export,
// import, counting and sizing -- decides through SkipDir / SkipFile, so the
// counting pass and the writing pass cannot disagree.
type Rules struct {
	Dirs   map[string]bool            // directory names excluded at any depth
	Globs  []string                   // entry-name globs excluded at any depth (files and dirs)
	Top    map[string]bool            // exact names excluded only at depth 1 of THIS walk
	KeepIn map[string]map[string]bool // top-level dir -> Dirs names that are kept below it
	// ScrubClaudeJSON: a file named exactly ".claude.json" has the sign-in keys
	// removed; one that does not parse is withheld (fail closed).
	ScrubClaudeJSON bool
	Warn            func(string) // optional: told about every withheld file
	// Skipped is optional: told the root-relative path of every entry the rules
	// leave out (a skipped directory once, not its contents). The dry run uses
	// it to list what an import refuses to restore.
	Skipped func(rel string)
}

func (r *Rules) skipped(rel string) {
	if r != nil && r.Skipped != nil {
		r.Skipped(filepath.ToSlash(rel))
	}
}

func (r *Rules) warn(f string, a ...interface{}) {
	if r != nil && r.Warn != nil {
		r.Warn(fmt.Sprintf(f, a...))
	}
}

// SkipDir reports whether the directory at rel (relative to the walk root,
// named name) is left out together with everything below it.
func (r *Rules) SkipDir(rel, name string) bool {
	if r == nil || rel == "." || rel == "" {
		return false
	}
	if rel == name && r.Top[name] {
		return true
	}
	if matchGlob(name, r.Globs) {
		return true
	}
	if r.Dirs[name] {
		// a KeepIn exemption can never re-admit credential material
		if top := firstSeg(rel); top != rel && r.KeepIn[top][name] && !isSecretName(name) {
			return false
		}
		return true
	}
	return false
}

// SkipFile reports whether the file at rel (relative to the walk root) is left
// out.
func (r *Rules) SkipFile(rel, name string) bool {
	if r == nil {
		return false
	}
	return (rel == name && r.Top[name]) || matchGlob(name, r.Globs)
}

func firstSeg(rel string) string {
	rel = filepath.ToSlash(rel)
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return rel
}

func unionSets(sets ...map[string]bool) map[string]bool {
	m := map[string]bool{}
	for _, s := range sets {
		for k, v := range s {
			if v {
				m[k] = true
			}
		}
	}
	return m
}

func concatGlobs(lists ...[]string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, l := range lists {
		for _, g := range l {
			if !seen[g] {
				seen[g] = true
				out = append(out, g)
			}
		}
	}
	return out
}

func topOnlyFor(k rootKind) map[string]bool {
	if k == rootDesktop {
		return unionSets(coreTopOnly, desktopTopOnly)
	}
	return unionSets(coreTopOnly, codeTopOnly)
}

// exportRules is what EXPORT leaves out of a whole Claude root.
func exportRules(k rootKind) *Rules {
	r := &Rules{
		Dirs:            unionSets(excludeDirs, secretDirs, secretTrees),
		Globs:           concatGlobs(excludeGlobs, secretGlobs, browserCredentialStores),
		Top:             topOnlyFor(k),
		ScrubClaudeJSON: true,
	}
	if k == rootDesktop {
		r.KeepIn = desktopKeepIn
	}
	return r
}

// importRules is what IMPORT refuses to write into a whole Claude root, in
// BOTH merge and replace mode -- so an archive written by an older Migrator,
// which still carried these, cannot put them back. Merge mode additionally
// keeps the destination's own top-level login/cache entries (coworkMergeSkip).
func importRules(k rootKind, merge bool) *Rules {
	r := &Rules{
		Dirs:            unionSets(secretDirs, secretTrees),
		Globs:           concatGlobs(secretGlobs, browserCredentialStores),
		Top:             topOnlyFor(k),
		ScrubClaudeJSON: true,
	}
	if merge && k == rootDesktop {
		r.Top = unionSets(r.Top, coworkMergeSkip)
	}
	return r
}

// userFilesRules guards Claude's user-files folder (export and import). It is
// the user's own content, so the filter is light -- but credential material is
// refused here too, at every depth.
func userFilesRules() *Rules {
	return &Rules{
		Dirs:            unionSets(dataExcludeDirs, secretDirs, secretTrees),
		Globs:           concatGlobs(dataExcludeGlobs, secretGlobs),
		ScrubClaudeJSON: true,
	}
}

// skillRules guards the skills_backup copy of each skill folder: the standard
// exclusions and every secret name, but no depth-1 rules (a skill folder is not
// a Claude root).
func skillRules() *Rules {
	return &Rules{
		Dirs:            unionSets(excludeDirs, secretDirs, secretTrees),
		Globs:           concatGlobs(excludeGlobs, secretGlobs, browserCredentialStores),
		ScrubClaudeJSON: true,
	}
}

// dataRules guards the user's own vaulted data folders: only VCS internals and
// OS litter are left out.
func dataRules() *Rules {
	return &Rules{Dirs: unionSets(dataExcludeDirs), Globs: concatGlobs(dataExcludeGlobs)}
}

// noRules filters nothing (main-folder copies, plain counts).
func noRules() *Rules { return &Rules{} }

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

// ---------------------------------------------------------------------------
// Saved-folder registry (v3.32): the ONLY files and keys the foreign-path
// detector reads and the `fixpaths` repair edits. Values are inspected by key,
// never as free text -- tool descriptions and transcripts legitimately quote
// other people's paths. Key paths: "a.b" nests, "x[]" is every element of an
// array, "x{}" is every KEY of an object (the key is the path), "*" is any key.
// ---------------------------------------------------------------------------

type regRoot int

const (
	regDesktop regRoot = iota // under the Claude Desktop data folder
	regCCJSON                 // the file ~/.claude.json itself
)

type registryFile struct {
	Root  regRoot
	Under string   // sub-folder walked recursively; "" = only the top of the root
	Name  string   // file-name glob
	Keys  []string // key paths holding a saved folder or file path
	// CwdKeys are the keys whose value is a session's working folder. Claude
	// stores that session's transcripts under projects/<mungeCC(value)>, so a
	// repaired value also renames that folder.
	CwdKeys []string
}

var pathRegistry = []registryFile{
	{Root: regDesktop, Under: "local-agent-mode-sessions", Name: "local_*.json",
		Keys:    []string{"cwd", "userSelectedFolders[]", "folderMountNames{}", "fsDetectedFiles[].hostPath"},
		CwdKeys: []string{"cwd"}},
	{Root: regDesktop, Under: "local-agent-mode-sessions", Name: "spaces.json",
		Keys: []string{"spaces[].folders[].path"}},
	{Root: regDesktop, Under: "local-agent-mode-sessions", Name: "scheduled-tasks.json",
		Keys: []string{"scheduledTasks[].filePath", "scheduledTasks[].cwd", "scheduledTasks[].userSelectedFolders[]"}},
	{Root: regDesktop, Under: "claude-code-sessions", Name: "local_*.json",
		Keys:    []string{"cwd", "originCwd", "worktreePath", "shellFolders[]"},
		CwdKeys: []string{"cwd", "originCwd"}},
	{Root: regDesktop, Under: "claude-code-sessions", Name: "scheduled-tasks.json",
		Keys: []string{"scheduledTasks[].filePath", "scheduledTasks[].cwd", "scheduledTasks[].userSelectedFolders[]"}},
	{Root: regDesktop, Under: "", Name: "claude_desktop_config.json",
		Keys: []string{"coworkUserFilesPath", "preferences.localAgentModeTrustedFolders[]",
			"preferences.remoteFolderConsentMemory[]", "preferences.launchPreviewPersistedWorkspaces[]",
			"preferences.remoteSessionFolderGrants.*[]", "preferences.routineFolderGrants.*.*",
			"preferences.routineFolderGrants.*.*[]"}},
	{Root: regCCJSON, Name: ".claude.json", Keys: []string{"projects{}"}, CwdKeys: []string{"projects{}"}},
}

// claudeProcessNames are the exact executable names of Claude Desktop and the
// Claude Code CLI. Matching is exact (never a substring), so this tool's own
// process ("ClaudeMigrator") and unrelated helpers never match. Windows names
// compare case-insensitively, as Windows does.
var claudeProcessNames = []string{"Claude", "claude", "Claude.exe", "claude.exe"}

// Leftover restore copies made by earlier imports: replace mode moves a live
// root aside as <root>__backup__<stamp>; merge mode copies what it overwrites
// into ~/ClaudeMigratorPreRestore_<stamp>.
const (
	backupInfix       = "__backup__"
	preRestorePrefix  = "ClaudeMigratorPreRestore_"
	beforePathfixInfx = ".before-pathfix-"
)
