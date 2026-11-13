package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// selftestV332 covers the v3.32 safety work. Every value below is a fake marker
// ("FAKE-..."); no real credential is ever read. Each group was mutation-tested
// (docs/MUTANTS.md lists the mutant that each check kills).
func selftestV332(check func(string, bool)) {
	work, _ := os.MkdirTemp("", "cm332")
	defer os.RemoveAll(work)
	savedStamp, savedRename := nowStamp, fsRename
	defer func() { nowStamp, fsRename = savedStamp, savedRename }()
	nowStamp = func() string { return "T332" }

	w := func(rel, body string) {
		p := filepath.Join(work, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0755)
		os.WriteFile(p, []byte(body), 0644)
	}
	curOS := "darwin"
	if osName() == "windows" {
		curOS = "windows"
	}

	// ---- fixture: today's real nesting (local-agent-mode-sessions/<acct>/<org>/...) ----
	desk := filepath.Join(work, "src", "desk")
	cc := filepath.Join(work, "src", "cc")
	uf := filepath.Join(work, "src", "uf")
	lam := "src/desk/local-agent-mode-sessions/acct/org/"
	w("src/desk/claude_desktop_config.json", "{\"coworkUserFilesPath\":\""+ns2j(uf)+"\"}")
	// Electron / Chromium sign-in stores at the top of the Desktop data folder
	w("src/desk/config.json", "{\"oauth:tokenCache\":\"FAKE-OAUTH-TOKENCACHE\",\"lastKnownAccountUuid\":\"u\"}")
	w("src/desk/Preferences", "{\"electron\":{\"webauthn\":{\"metadata_secret\":\"FAKE-WEBAUTHN-SECRET\"}}}")
	w("src/desk/Local State", "{\"os_crypt\":{\"encrypted_key\":\"FAKE-OS-CRYPT-KEY\"}}")
	w("src/desk/Cookies", "FAKE-COOKIE-JAR")
	w("src/desk/Cookies-journal", "FAKE-COOKIE-JOURNAL")
	w("src/desk/Network Persistent State", "FAKE-NET-STATE")
	w("src/desk/Trust Tokens", "FAKE-TRUST-TOKENS")
	w("src/desk/Trust Tokens-journal", "FAKE-TRUST-JOURNAL")
	w("src/desk/ssh-remote-server-state.json", "{\"tokens\":{\"h\":\"FAKE-SSH-TOKEN\"}}")
	w("src/desk/remote-control-state.json", "{\"identities\":{\"i\":\"FAKE-REMOTE-ID\"}}")
	w("src/desk/spaces-present/h1/h2/link-key", "FAKE-LINK-KEY")
	w("src/desk/spaces-present/h1/h2/present", "ok")
	w("src/desk/.claude.json.backup.3", "{\"oauthAccount\":{\"emailAddress\":\"FAKE-DESK-BACKUP\"}}")
	// L1: caches under current and old names, fcache as a FILE
	w("src/desk/GraphiteDawnCache/data_0", "graphite")
	w("src/desk/DawnGraphiteCache/data_0", "dawn")
	w("src/desk/fcache", "top fcache")
	w("src/desk/Claude Extensions/ext1/manifest.json", "{\"name\":\"ext1\"}")
	w("src/desk/Claude Extensions/ext1/node_modules/dep/index.js", "EXT-NODE-MODULE-KEEP")
	w("src/desk/Claude Extensions/ext1/node_modules/dep/.credentials.json", "FAKE-EXT-CRED")
	// a top-level "sessions" folder in the DESKTOP root is not the Code root's one
	w("src/desk/sessions/keep.json", "DESK-SESSIONS-KEEP")
	// common names deeper in the tree must keep travelling
	w(lam+"rpm/plugin_x/config.json", "{\"PLUGIN-CONFIG-KEEP\":1}")
	w(lam+"rpm/plugin_x/Preferences", "PLUGIN-PREFS-KEEP")
	w(lam+"rpm/plugin_x/Local State", "PLUGIN-LOCALSTATE-KEEP")
	w(lam+"rpm/plugin_x/fcache", "NESTED-FCACHE-KEEP")
	w(lam+"rpm/plugin_x/node_modules/m.js", "NM-ELSEWHERE")
	// S3: a skill with secrets and excluded dirs inside, and one under vm_bundles
	w(lam+"rpm/plugin_x/skills/good/SKILL.md", "---\nname: good-skill\n---\n")
	w(lam+"rpm/plugin_x/skills/good/node_modules/x.js", "SKILL-NM")
	w(lam+"rpm/plugin_x/skills/good/.credentials.json", "FAKE-SKILL-CRED")
	w(lam+"rpm/plugin_x/skills/good/link-key", "FAKE-SKILL-LINK")
	w("src/desk/vm_bundles/skills/hidden/SKILL.md", "---\nname: hidden-skill\n---\n")
	// sessions, spaces, and per-session Claude Code homes (.claude/.claude.json)
	w(lam+"spaces.json", "{\"spaces\":[]}")
	w(lam+"same.md", "identical bytes\n")
	w(lam+"samesize.md", "AAAA\n")
	w(lam+"local_s1.json", "{\"sessionId\":\"local_s1\",\"title\":\"T\"}")
	w(lam+"local_s1/.claude/.claude.json", "{\"oauthAccount\":{\"emailAddress\":\"FAKE-ACCOUNT-EMAIL\"},\"userID\":\"FAKE-USER-ID\",\"machineID\":\"FAKE-MACHINE-ID\",\"projects\":{\"/proj\":{\"NESTED-PROJECTS-KEEP\":true}}}")
	w(lam+"local_s1/.claude/backups/.claude.json.backup.1700000000", "{\"oauthAccount\":{\"emailAddress\":\"FAKE-BACKUP-EMAIL\"}}")
	w(lam+"local_s2/.claude/.claude.json", "{\"oauthAccount\":{\"emailAddress\":\"FAKE-BROKEN-EMAIL\"")
	// Claude Code root
	w("src/cc/config.json", "CC-CONFIG-KEEP")
	w("src/cc/Preferences", "CC-PREFS-KEEP")
	w("src/cc/settings.json", "{\"x\":1}")
	w("src/cc/sessions/123.json", "{\"pid\":123,\"note\":\"FAKE-SESSION-REG\"}")
	w("src/cc/sessions/123.abc.key", "FAKE-SESSION-KEY")
	w("src/cc/plugins/data/p1/sessions/s.json", "NESTED-SESSIONS-KEEP")
	w("src/cc/.claude.json", "{\"userID\":\"FAKE-CC-USER\",\"machineID\":\"FAKE-CC-MACHINE\",\"projects\":{\"/p\":{\"CC-NESTED-KEEP\":1}}}")
	w("src/cc/backups/.claude.json.backup.1700", "FAKE-CC-BACKUP")
	w("src/cc/.claude.json.tmp.1.2", "FAKE-CC-TMP")
	// user-files root: the user's own folder -- only true secrets are refused here
	w("src/uf/config.json", "UF-CONFIG-KEEP")
	w("src/uf/sessions/a.md", "UF-SESSIONS-KEEP")
	w("src/uf/Cookies", "UF-COOKIES-RECIPE")
	// ~/.claude.json
	ccj := filepath.Join(work, "src", ".claude.json")
	w("src/.claude.json", "{\"oauthAccount\":{\"emailAddress\":\"FAKE-TOP-EMAIL\"},\"userID\":\"FAKE-TOP-UID\",\"machineID\":\"FAKE-TOP-MID\",\"projects\":{\"/proj\":{}}}")

	out := filepath.Join(work, "out")
	expMsgs := []string{}
	pkg := export(desk, cc, ccj, "", "MAIN", out, "P332", curOS, true, nil, "", false, func(m string) { expMsgs = append(expMsgs, m) })
	ents := zipEntries(pkg)
	C := "01_Claude_Core/cowork/"
	K := "01_Claude_Core/claude_code/"
	U := "01_Claude_Core/claude_user_files/"
	L := C + "local-agent-mode-sessions/acct/org/"

	fmt.Println("== v3.32 S1: Desktop sign-in stores never travel ==")
	check("S1 export built (positive control)", isFile(pkg) && ents[C+"claude_desktop_config.json"])
	check("S1 Desktop config.json / Preferences / Local State not exported",
		!ents[C+"config.json"] && !ents[C+"Preferences"] && !ents[C+"Local State"])
	check("S1 Chromium Cookies / Trust Tokens / Network Persistent State not exported",
		!ents[C+"Cookies"] && !ents[C+"Cookies-journal"] && !ents[C+"Trust Tokens"] &&
			!ents[C+"Trust Tokens-journal"] && !ents[C+"Network Persistent State"])
	check("S1 link-key and remote pairing state not exported",
		!ents[C+"spaces-present/h1/h2/link-key"] && ents[C+"spaces-present/h1/h2/present"] &&
			!ents[C+"ssh-remote-server-state.json"] && !ents[C+"remote-control-state.json"])
	check("S1 Claude Code sessions/ (per-process keys) not exported",
		!anyPrefix(ents, K+"sessions/"))
	check("S1 nested config.json / Preferences / Local State still travel",
		ents[L+"rpm/plugin_x/config.json"] && ents[L+"rpm/plugin_x/Preferences"] && ents[L+"rpm/plugin_x/Local State"])
	check("S1 Desktop-only rules do not fire in the Claude Code root",
		ents[K+"config.json"] && ents[K+"Preferences"])
	check("S1 Code-only sessions rule does not fire in the Desktop root", ents[C+"sessions/keep.json"])
	check("S1 a nested sessions/ in the Claude Code root still travels", ents[K+"plugins/data/p1/sessions/s.json"])
	check("S1 user-files config.json / sessions / Cookies still travel",
		ents[U+"config.json"] && ents[U+"sessions/a.md"] && ents[U+"Cookies"])
	check("S1 no fake credential marker anywhere in the archive", !zipContainsSecret(pkg, "FAKE-"))
	n, b := zipPrefixStats(pkg, C)
	check("S1 count + size passes agree with the archive (Desktop root)",
		n > 0 && countTree(desk, exportRules(rootDesktop)) == n && dirSizeExcluding(desk, exportRules(rootDesktop)) == b)
	n, b = zipPrefixStats(pkg, K)
	check("S1 count + size passes agree with the archive (Claude Code root)",
		n > 0 && countTree(cc, exportRules(rootCode)) == n && dirSizeExcluding(cc, exportRules(rootCode)) == b)

	fmt.Println("== v3.32 S2: every .claude.json copy is scrubbed ==")
	check("S2 nested .claude.json travels scrubbed (account, userID, machineID gone; config kept)",
		ents[L+"local_s1/.claude/.claude.json"] &&
			zipEntryContains(pkg, L+"local_s1/.claude/.claude.json", "NESTED-PROJECTS-KEEP") &&
			!zipEntryContains(pkg, L+"local_s1/.claude/.claude.json", "oauthAccount") &&
			!zipEntryContains(pkg, L+"local_s1/.claude/.claude.json", "machineID"))
	check("S2 ~/.claude/.claude.json scrubbed too", ents[K+".claude.json"] &&
		zipEntryContains(pkg, K+".claude.json", "CC-NESTED-KEEP") && !zipEntryContains(pkg, K+".claude.json", "machineID"))
	check("S2 machineID dropped from the top-level ~/.claude.json",
		zipEntryContains(pkg, "01_Claude_Core/claude_code_home/.claude.json", "/proj") &&
			!zipEntryContains(pkg, "01_Claude_Core/claude_code_home/.claude.json", "machineID"))
	check("S2 .claude.json backup / tmp copies not exported",
		!ents[L+"local_s1/.claude/backups/.claude.json.backup.1700000000"] && !ents[K+"backups/.claude.json.backup.1700"] &&
			!ents[K+".claude.json.tmp.1.2"] && !ents[C+".claude.json.backup.3"])
	check("S2 an unparseable nested .claude.json is withheld, with a warning",
		!ents[L+"local_s2/.claude/.claude.json"] && strings.Contains(strings.Join(expMsgs, "\n"), "local_s2/.claude/.claude.json"))
	cleanCCJ := filepath.Join(work, "clean.claude.json")
	os.WriteFile(cleanCCJ, []byte("{\"projects\":{\"/clean-proj\":{}}}"), 0644)
	cleanPkg := export(filepath.Join(work, "nonexistent"), "", cleanCCJ, "", "MAIN", out, "CLEAN", curOS, false, nil, "", false, nil)
	check("S2 a .claude.json with nothing to drop still travels intact",
		zipEntryContains(cleanPkg, "01_Claude_Core/claude_code_home/.claude.json", "/clean-proj"))

	fmt.Println("== v3.32 S3: the skills walk honours the exclusions ==")
	SK := "02_Claude_Extra/skills_backup/plugin/good-skill/"
	check("S3 skill backed up (positive control)", ents[SK+"SKILL.md"])
	check("S3 a skill under an excluded folder is not backed up", !anyEntryContains(ents, "hidden-skill"))
	check("S3 skill copy leaves out secrets and excluded dirs",
		!ents[SK+".credentials.json"] && !ents[SK+"link-key"] && !anyPrefix(ents, SK+"node_modules/"))

	fmt.Println("== v3.32 L1: layout drift ==")
	check("L1 GraphiteDawnCache and DawnGraphiteCache excluded",
		!anyPrefix(ents, C+"GraphiteDawnCache/") && !anyPrefix(ents, C+"DawnGraphiteCache/"))
	check("L1 top-level fcache FILE excluded, a nested fcache file kept", !ents[C+"fcache"] && ents[L+"rpm/plugin_x/fcache"])
	check("L1 Claude Extensions keeps its node_modules", ents[C+"Claude Extensions/ext1/node_modules/dep/index.js"])
	check("L1 node_modules still excluded everywhere else", !anyPrefix(ents, L+"rpm/plugin_x/node_modules/"))
	check("L1 a secret inside a kept node_modules is still excluded",
		!ents[C+"Claude Extensions/ext1/node_modules/dep/.credentials.json"])

	// ---- a package written by an OLDER Migrator, which still carried all of it ----
	poisoned := filepath.Join(out, "POISON332.zip")
	perr := zipWithExtra(pkg, poisoned, map[string]string{
		C + "config.json":                                   "{\"oauth:tokenCache\":\"FAKE-POISON-OAUTH\"}",
		C + "Preferences":                                   "FAKE-POISON-PREFS",
		C + "Local State":                                   "FAKE-POISON-LOCALSTATE",
		C + "Cookies":                                       "FAKE-POISON-COOKIES",
		C + "Cookies-journal":                               "FAKE-POISON-COOKIEJ",
		C + "Network Persistent State":                      "FAKE-POISON-NET",
		C + "Trust Tokens":                                  "FAKE-POISON-TRUST",
		C + "Trust Tokens-journal":                          "FAKE-POISON-TRUSTJ",
		C + "spaces-present/h1/h2/link-key":                 "FAKE-POISON-LINK",
		C + "ssh-remote-server-state.json":                  "FAKE-POISON-SSH",
		C + "remote-control-state.json":                     "FAKE-POISON-REMOTE",
		C + ".claude.json.backup.2":                         "FAKE-POISON-BACKUP2",
		L + "local_p/.claude/.claude.json":                  "{\"oauthAccount\":{\"emailAddress\":\"FAKE-POISON-EMAIL\"},\"userID\":\"FAKE-POISON-UID\",\"machineID\":\"FAKE-POISON-MID\",\"projects\":{\"/proj\":{\"POISON-NESTED-KEEP\":1}}}",
		L + "local_p/.claude/backups/.claude.json.backup.1": "FAKE-POISON-BACKUP",
		K + "sessions/9.k.key":                              "FAKE-POISON-SESSIONKEY",
		K + ".claude.json":                                  "{\"oauthAccount\":{\"emailAddress\":\"FAKE-POISON-CCEMAIL\"},\"machineID\":\"FAKE-POISON-CCMID\",\"projects\":{\"/q\":{\"CC-POISON-KEEP\":1}}}",
		K + ".claude.json.tmp.5.6":                          "FAKE-POISON-TMP",
		U + ".claude.json.backup":                           "FAKE-POISON-UF",
		U + "link-key":                                      "FAKE-POISON-UFLINK",
		"01_Claude_Core/claude_code_home/.claude.json":      "{\"oauthAccount\":{\"emailAddress\":\"FAKE-POISON-TOP\"},\"userID\":\"FAKE-POISON-TOPUID\",\"machineID\":\"FAKE-POISON-TOPMID\",\"projects\":{\"/proj\":{}}}",
	})
	check("S1/S2 poisoned test archive was actually built", perr == nil && isFile(poisoned))
	home := filepath.Join(work, "home")
	lamRel := filepath.Join("local-agent-mode-sessions", "acct", "org")
	for _, tc := range []struct {
		name  string
		merge bool
	}{{"merge", true}, {"replace", false}} {
		rP := filepath.Join(work, "rP_"+tc.name)
		importPkg(poisoned, "", curOS, home, rP, "", tc.merge, false, nil)
		cw := filepath.Join(rP, "cowork")
		check("S1/S2 positive control: ordinary + nested common-name files restored ("+tc.name+")",
			isFile(filepath.Join(cw, lamRel, "rpm", "plugin_x", "config.json")) && isFile(filepath.Join(cw, "sessions", "keep.json")) &&
				isFile(filepath.Join(rP, "user_files", "config.json")))
		check("S1 old-archive sign-in stores refused ("+tc.name+")",
			!exists(filepath.Join(cw, "config.json")) && !exists(filepath.Join(cw, "Preferences")) &&
				!exists(filepath.Join(cw, "Local State")) && !exists(filepath.Join(cw, "Cookies")) &&
				!exists(filepath.Join(cw, "Cookies-journal")) && !exists(filepath.Join(cw, "Trust Tokens")) &&
				!exists(filepath.Join(cw, "Trust Tokens-journal")) && !exists(filepath.Join(cw, "Network Persistent State")))
		check("S1 old-archive key material refused ("+tc.name+")",
			!exists(filepath.Join(cw, "spaces-present", "h1", "h2", "link-key")) &&
				!exists(filepath.Join(cw, "ssh-remote-server-state.json")) && !exists(filepath.Join(cw, "remote-control-state.json")) &&
				!exists(filepath.Join(rP, "claude_code", "sessions")) && !exists(filepath.Join(rP, "user_files", "link-key")))
		check("S2 old-archive .claude.json backup copies refused ("+tc.name+")",
			!exists(filepath.Join(cw, ".claude.json.backup.2")) &&
				!exists(filepath.Join(cw, lamRel, "local_p", ".claude", "backups", ".claude.json.backup.1")) &&
				!exists(filepath.Join(rP, "claude_code", ".claude.json.tmp.5.6")) &&
				!exists(filepath.Join(rP, "user_files", ".claude.json.backup")))
		nested := readRaw(filepath.Join(cw, lamRel, "local_p", ".claude", ".claude.json"))
		ccNested := readRaw(filepath.Join(rP, "claude_code", ".claude.json"))
		check("S2 old-archive nested .claude.json restored scrubbed ("+tc.name+")",
			strings.Contains(nested, "POISON-NESTED-KEEP") && !strings.Contains(nested, "oauthAccount") &&
				!strings.Contains(nested, "userID") && !strings.Contains(nested, "machineID") &&
				strings.Contains(ccNested, "CC-POISON-KEEP") && !strings.Contains(ccNested, "oauthAccount"))
		check("S2 top-level ~/.claude.json carries no old-archive sign-in field ("+tc.name+")",
			strings.Contains(readRaw(filepath.Join(rP, ".claude.json")), "/proj") &&
				!strings.Contains(readRaw(filepath.Join(rP, ".claude.json")), "FAKE-POISON"))
		check("S1/S2 no fake marker anywhere in the restored tree ("+tc.name+")", !treeContains(rP, "FAKE-"))
	}

	fmt.Println("== v3.32 B1: pre-restore safety copy (merge) ==")
	lamLive := func(root string) string { return filepath.Join(root, "cowork", lamRel) }
	liveUF := filepath.Join(work, "liveUF")
	os.MkdirAll(liveUF, 0755)
	setupLive := func(root string) {
		os.MkdirAll(lamLive(root), 0755)
		os.WriteFile(filepath.Join(lamLive(root), "spaces.json"), []byte("LIVE-SPACES-ORIGINAL"), 0644)
		os.WriteFile(filepath.Join(lamLive(root), "same.md"), []byte("identical bytes\n"), 0644)
		os.WriteFile(filepath.Join(lamLive(root), "samesize.md"), []byte("BBBB\n"), 0644)
		os.WriteFile(filepath.Join(root, "cowork", "config.json"), []byte("LIVE-CONFIG"), 0644)
		os.WriteFile(filepath.Join(root, "cowork", "claude_desktop_config.json"),
			[]byte("{\"coworkUserFilesPath\":\""+ns2j(liveUF)+"\",\"liveKey\":\"LIVE-CFG\"}"), 0644)
		os.WriteFile(filepath.Join(root, ".claude.json"), []byte("{\"oauthAccount\":{\"emailAddress\":\"live-account\"},\"projects\":{}}"), 0644)
		os.MkdirAll(filepath.Join(root, "claude_code"), 0755)
		os.WriteFile(filepath.Join(root, "claude_code", "settings.json"), []byte("{\"live\":\"LIVE-SETTINGS\"}"), 0644)
		os.MkdirAll(filepath.Join(root, "user_files"), 0755)
		os.WriteFile(filepath.Join(root, "user_files", "config.json"), []byte("LIVE-UF"), 0644)
	}
	rB := filepath.Join(work, "rB")
	setupLive(rB)
	bMsgs := []string{}
	berr := importPkg(poisoned, "", curOS, home, rB, "", true, false, func(m string) { bMsgs = append(bMsgs, m) })
	safe := filepath.Join(rB, "ClaudeMigratorPreRestore_T332")
	check("B1 merge succeeds and reports where the safety copy went",
		berr == nil && strings.Contains(strings.Join(bMsgs, "\n"), safe) && strings.Contains(strings.Join(bMsgs, "\n"), "IMPORT complete"))
	check("B1 merge: overwritten file's original bytes are in the safety copy",
		readRaw(filepath.Join(safe, "cowork", lamRel, "spaces.json")) == "LIVE-SPACES-ORIGINAL" &&
			readRaw(filepath.Join(lamLive(rB), "spaces.json")) == "{\"spaces\":[]}")
	check("B1 merge: a same-size file with different bytes is copied",
		readRaw(filepath.Join(safe, "cowork", lamRel, "samesize.md")) == "BBBB\n")
	check("B1 merge: a file identical to the incoming bytes is not copied",
		!exists(filepath.Join(safe, "cowork", lamRel, "same.md")))
	check("B1 merge: a file the import refuses is neither copied nor touched",
		!exists(filepath.Join(safe, "cowork", "config.json")) && readRaw(filepath.Join(rB, "cowork", "config.json")) == "LIVE-CONFIG")
	check("B1 merge: ~/.claude.json and claude_desktop_config.json originals copied",
		strings.Contains(readRaw(filepath.Join(safe, "claude_code_home", ".claude.json")), "live-account") &&
			strings.Contains(readRaw(filepath.Join(safe, "cowork", "claude_desktop_config.json")), "LIVE-CFG"))
	check("B1 merge: Claude Code root and user-files originals copied",
		strings.Contains(readRaw(filepath.Join(safe, "claude_code", "settings.json")), "LIVE-SETTINGS") &&
			readRaw(filepath.Join(safe, "user_files", "config.json")) == "LIVE-UF")
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(safe)
		check("B1 safety folder is private (0700)", err == nil && fi.Mode().Perm() == 0700)
	}
	rNo := filepath.Join(work, "rNo")
	noMsgs := []string{}
	importPkg(poisoned, "", curOS, home, rNo, "", true, false, func(m string) { noMsgs = append(noMsgs, m) })
	check("B1 merge into an empty destination makes no safety folder",
		!exists(filepath.Join(rNo, "ClaudeMigratorPreRestore_T332")) && strings.Contains(strings.Join(noMsgs, "\n"), "IMPORT complete"))

	// A package with no Desktop config at all: the only write to the live
	// claude_desktop_config.json is the user-files re-point, which must still be
	// safety-copied first.
	pkgC := filepath.Join(work, "pkgC")
	os.MkdirAll(filepath.Join(pkgC, CORE, "claude_user_files"), 0755)
	os.WriteFile(filepath.Join(pkgC, CORE, "claude_user_files", "a.txt"), []byte("uf"), 0644)
	os.WriteFile(filepath.Join(pkgC, CORE, "manifest.json"), []byte("{\"source_os\":\""+curOS+"\",\"source_home\":\""+
		ns2j(filepath.Join(work, "oldhome"))+"\",\"roots\":{\"user_files\":{\"present\":true,\"source_path\":\""+ns2j(uf)+"\"}}}"), 0644)
	rC := filepath.Join(work, "rC")
	os.MkdirAll(filepath.Join(rC, "cowork"), 0755)
	os.WriteFile(filepath.Join(rC, "cowork", "claude_desktop_config.json"),
		[]byte("{\"coworkUserFilesPath\":\""+ns2j(filepath.Join(work, "gone", "deeper", "Claude"))+"\"}"), 0644)
	cerr := importPkg(pkgC, "", curOS, home, rC, "", true, false, nil)
	check("B1 merge: the user-files re-point alone triggers a safety copy of the config",
		cerr == nil && strings.Contains(readRaw(filepath.Join(rC, "ClaudeMigratorPreRestore_T332", "cowork", "claude_desktop_config.json")), "gone") &&
			!strings.Contains(readRaw(filepath.Join(rC, "cowork", "claude_desktop_config.json")), "gone"))

	abortedCleanly := func(root string, err error, msgs []string) bool {
		j := strings.Join(msgs, "\n")
		return err != nil && strings.Contains(j, "ERROR") && !strings.Contains(j, "IMPORT complete")
	}
	untouched := func(root string) bool {
		return readRaw(filepath.Join(lamLive(root), "spaces.json")) == "LIVE-SPACES-ORIGINAL" &&
			!exists(filepath.Join(lamLive(root), "local_s1.json")) &&
			readRaw(filepath.Join(root, "user_files", "config.json")) == "LIVE-UF" &&
			strings.Contains(readRaw(filepath.Join(root, "cowork", "claude_desktop_config.json")), "LIVE-CFG")
	}
	// The safety folder cannot be created: a FILE sits where its parent must go.
	// (The pinned stamp carries a sub-folder so the collision is deterministic on
	// every OS -- makeSafetyCopies itself steps around an existing folder.)
	rF := filepath.Join(work, "rF")
	setupLive(rF)
	nowStamp = func() string { return "T332F" + string(os.PathSeparator) + "x" }
	os.WriteFile(filepath.Join(rF, "ClaudeMigratorPreRestore_T332F"), []byte("in the way"), 0644)
	fMsgs := []string{}
	ferr := importPkg(poisoned, "", curOS, home, rF, "", true, false, func(m string) { fMsgs = append(fMsgs, m) })
	nowStamp = func() string { return "T332" }
	check("B1 safety copy cannot be made -> import reports failure", abortedCleanly(rF, ferr, fMsgs))
	check("B1 safety copy cannot be made -> live files byte-identical, nothing restored", untouched(rF))
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		// a live file that cannot be read cannot be safety-copied
		rU := filepath.Join(work, "rU")
		setupLive(rU)
		sp := filepath.Join(lamLive(rU), "spaces.json")
		os.Chmod(sp, 0)
		uMsgs := []string{}
		uerr := importPkg(poisoned, "", curOS, home, rU, "", true, false, func(m string) { uMsgs = append(uMsgs, m) })
		os.Chmod(sp, 0644)
		check("B1 unreadable live file -> import aborts, nothing restored",
			abortedCleanly(rU, uerr, uMsgs) && untouched(rU))
		// same size as the incoming bytes, so the comparison itself must read it
		rU2 := filepath.Join(work, "rU2")
		setupLive(rU2)
		ss := filepath.Join(lamLive(rU2), "samesize.md")
		os.Chmod(ss, 0)
		u2Msgs := []string{}
		u2err := importPkg(poisoned, "", curOS, home, rU2, "", true, false, func(m string) { u2Msgs = append(u2Msgs, m) })
		os.Chmod(ss, 0644)
		check("B1 a live file that cannot be compared -> import aborts, nothing restored",
			abortedCleanly(rU2, u2err, u2Msgs) && untouched(rU2) &&
				strings.Contains(strings.Join(u2Msgs, "\n"), "could not check what this import would overwrite"))
	}

	fmt.Println("== v3.32 B1: replace mode aborts when the live root cannot be moved aside ==")
	setupReplace := func(root string) {
		os.MkdirAll(filepath.Join(root, "cowork"), 0755)
		os.WriteFile(filepath.Join(root, "cowork", "live-only.txt"), []byte("LIVE-COWORK"), 0644)
		os.MkdirAll(filepath.Join(root, "claude_code"), 0755)
		os.WriteFile(filepath.Join(root, "claude_code", "live-only.txt"), []byte("LIVE-CC"), 0644)
	}
	liveIntact := func(root string) bool {
		return readRaw(filepath.Join(root, "cowork", "live-only.txt")) == "LIVE-COWORK" &&
			readRaw(filepath.Join(root, "claude_code", "live-only.txt")) == "LIVE-CC" &&
			!exists(filepath.Join(root, "cowork", lamRel, "local_s1.json"))
	}
	rR := filepath.Join(work, "rR")
	setupReplace(rR)
	os.MkdirAll(filepath.Join(rR, "cowork__backup__T332"), 0755)
	os.WriteFile(filepath.Join(rR, "cowork__backup__T332", "blocker"), []byte("x"), 0644)
	rMsgs := []string{}
	rerr := importPkg(poisoned, "", curOS, home, rR, "", false, false, func(m string) { rMsgs = append(rMsgs, m) })
	check("B1 replace: backup location taken -> import reports failure", abortedCleanly(rR, rerr, rMsgs))
	check("B1 replace: backup location taken -> live root untouched", liveIntact(rR))
	rR2 := filepath.Join(work, "rR2")
	setupReplace(rR2)
	os.MkdirAll(filepath.Join(rR2, "claude_code__backup__T332"), 0755)
	os.WriteFile(filepath.Join(rR2, "claude_code__backup__T332", "blocker"), []byte("x"), 0644)
	r2Msgs := []string{}
	r2err := importPkg(poisoned, "", curOS, home, rR2, "", false, false, func(m string) { r2Msgs = append(r2Msgs, m) })
	check("B1 replace: a later move fails -> earlier moves are put back",
		abortedCleanly(rR2, r2err, r2Msgs) && liveIntact(rR2) && !exists(filepath.Join(rR2, "cowork__backup__T332")))
	rR3 := filepath.Join(work, "rR3")
	setupReplace(rR3)
	fsRename = func(a, b string) error { return errors.New("simulated rename failure") }
	r3Msgs := []string{}
	r3err := importPkg(poisoned, "", curOS, home, rR3, "", false, false, func(m string) { r3Msgs = append(r3Msgs, m) })
	fsRename = savedRename
	check("B1 replace: a failed rename aborts the import", abortedCleanly(rR3, r3err, r3Msgs) && liveIntact(rR3))
	rR4 := filepath.Join(work, "rR4")
	setupReplace(rR4)
	r4err := importPkg(poisoned, "", curOS, home, rR4, "", false, false, nil)
	check("B1 replace: positive control -- live root moved aside, archive restored",
		r4err == nil && readRaw(filepath.Join(rR4, "cowork__backup__T332", "live-only.txt")) == "LIVE-COWORK" &&
			isFile(filepath.Join(rR4, "cowork", lamRel, "local_s1.json")) && !exists(filepath.Join(rR4, "cowork", "live-only.txt")))

	fmt.Println("== v3.32 B2: never clobber ~/.claude.json ==")
	rJ := filepath.Join(work, "rJ")
	os.MkdirAll(rJ, 0755)
	brokenLive := "{\"oauthAccount\":{\"emailAddress\":\"live-account\""
	os.WriteFile(filepath.Join(rJ, ".claude.json"), []byte(brokenLive), 0644)
	jMsgs := []string{}
	jerr := importPkg(pkg, "", curOS, home, rJ, "", true, false, func(m string) { jMsgs = append(jMsgs, m) })
	check("B2 unparseable live .claude.json left byte-identical (warned, import still completes)",
		jerr == nil && readRaw(filepath.Join(rJ, ".claude.json")) == brokenLive &&
			strings.Contains(strings.Join(jMsgs, "\n"), "left exactly as it was"))
	badStaged := filepath.Join(out, "BADSTAGED332.zip")
	zipWithExtra(pkg, badStaged, map[string]string{"01_Claude_Core/claude_code_home/.claude.json": "not json {"})
	rJ2 := filepath.Join(work, "rJ2")
	os.MkdirAll(rJ2, 0755)
	goodLive := "{\"projects\":{\"/live\":{}}}"
	os.WriteFile(filepath.Join(rJ2, ".claude.json"), []byte(goodLive), 0644)
	importPkg(badStaged, "", curOS, home, rJ2, "", true, false, nil)
	check("B2 unparseable staged .claude.json leaves the live one byte-identical",
		readRaw(filepath.Join(rJ2, ".claude.json")) == goodLive)
	rJ3 := filepath.Join(work, "rJ3")
	importPkg(pkg, "", curOS, home, rJ3, "", true, false, nil)
	check("B2 a missing live .claude.json is created from the archive's projects",
		strings.Contains(readRaw(filepath.Join(rJ3, ".claude.json")), "/proj") &&
			!strings.Contains(readRaw(filepath.Join(rJ3, ".claude.json")), "FAKE-"))

	fmt.Println("== v3.32 P1: tokens match whole path segments only ==")
	tb := newToken("home", `C:\Users\Bob`, "windows", "/Users/bob")
	check("P1 text: a longer user name is not rewritten",
		tb.sub(`see C:\Users\Bobby\proj now`, false) == `see C:\Users\Bobby\proj now`)
	check("P1 text: the real user is rewritten (segment, end of path, end of text)",
		tb.sub(`see C:\Users\Bob\proj now`, false) == "see /Users/bob/proj now" &&
			tb.sub(`home=C:\Users\Bob`, false) == "home=/Users/bob" &&
			tb.sub(`(C:\Users\Bob).`, false) == "(/Users/bob).")
	check("P1 JSON-escaped: Bobby untouched, Bob rewritten",
		tb.sub(`{"a":"C:\\Users\\Bobby\\proj","b":"C:\\Users\\Bob\\proj","c":"C:\\Users\\Bob"}`, true) ==
			`{"a":"C:\\Users\\Bobby\\proj","b":"/Users/bob/proj","c":"/Users/bob"}`)
	check("P1 forward and mixed separators still rewritten",
		tb.sub("C:/Users/Bob/proj x", false) == "/Users/bob/proj x" && tb.sub(`C:/Users/Bob\proj x`, false) == "/Users/bob/proj x" &&
			tb.sub("C:/Users/Bobby/proj x", false) == "C:/Users/Bobby/proj x")
	mb, _ := rewriteBytes([]byte(`{"d":"C--Users-Bobby-proj","e":"C--Users-Bob-proj","f":"x-C--Users-Bob"}`), true, []*Token{tb})
	check("P1 munged form: only on a munged-name boundary",
		string(mb) == `{"d":"C--Users-Bobby-proj","e":"-Users-bob-proj","f":"x-C--Users-Bob"}`)
	pdir := filepath.Join(work, "mung", "projects")
	for _, d := range []string{"C--Users-Bobby-proj", "C--Users-Bob-proj", "C--Users-Bob"} {
		os.MkdirAll(filepath.Join(pdir, d), 0755)
	}
	renameMungedProjectDirs(filepath.Join(work, "mung"), []*Token{tb})
	check("P1 project-dir rename: Bobby kept, Bob renamed",
		isDir(filepath.Join(pdir, "C--Users-Bobby-proj")) && !isDir(filepath.Join(pdir, "-Users-bobby-proj")) &&
			isDir(filepath.Join(pdir, "-Users-bob-proj")) && isDir(filepath.Join(pdir, "-Users-bob")))

	fmt.Println("== v3.32 P2: Git-Bash and UNC spellings ==")
	check("P2 Git-Bash /c/Users/Bob rewritten (any drive-letter case, text + JSON)",
		tb.sub("cd /c/Users/Bob/proj && ls", false) == "cd /Users/bob/proj && ls" &&
			tb.sub(`{"r":"Bash(/C/Users/Bob/proj/**)"}`, true) == `{"r":"Bash(/Users/bob/proj/**)"}`)
	check("P2 Git-Bash form honours the segment boundary too", tb.sub("cd /c/Users/Bobby/proj", false) == "cd /c/Users/Bobby/proj")
	tu := newToken("home", `\\nas\share\Bob`, "windows", "/Users/bob")
	check("P2 UNC -> posix leaves no stray backslashes",
		tu.sub(`see \\nas\share\Bob\proj\a.txt end`, false) == "see /Users/bob/proj/a.txt end" &&
			tu.sub(`{"p":"\\\\nas\\share\\Bob\\proj"}`, true) == `{"p":"/Users/bob/proj"}` &&
			tu.sub("see //nas/share/Bob/x end", false) == "see /Users/bob/x end")
	tuu := newToken("home", `\\old\share\Bob`, "windows", `\\new\share\Bob`)
	tpu := newToken("home", "/Users/bob", "darwin", `\\nas\share\bob`)
	check("P2 UNC -> UNC and posix -> UNC render a UNC path",
		tuu.sub(`at \\old\share\Bob\x end`, false) == `at \\new\share\Bob\x end` &&
			tuu.sub(`{"p":"\\\\old\\share\\Bob\\x"}`, true) == `{"p":"\\\\new\\share\\Bob\\x"}` &&
			tpu.sub("at /Users/bob/x end", false) == `at \\nas\share\bob\x end`)
}

// zipPrefixStats counts the archive entries under prefix and their total size.
func zipPrefixStats(path, prefix string) (int, int64) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return 0, 0
	}
	defer zr.Close()
	n := 0
	var b int64
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, prefix) && !f.FileInfo().IsDir() {
			n++
			b += int64(f.UncompressedSize64)
		}
	}
	return n, b
}

func anyEntryContains(m map[string]bool, s string) bool {
	for k := range m {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// treeContains reports whether any file name or file under root contains marker.
func treeContains(root, marker string) bool {
	found := false
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || found {
			return nil
		}
		if strings.Contains(d.Name(), marker) {
			found = true
			return nil
		}
		if !d.IsDir() && strings.Contains(readRaw(p), marker) {
			found = true
		}
		return nil
	})
	return found
}
