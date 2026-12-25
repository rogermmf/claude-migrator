package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func selftest() int {
	fails := 0
	check := func(name string, cond bool) {
		if cond {
			fmt.Println("  PASS " + name)
		} else {
			fmt.Println("  FAIL " + name)
			fails++
		}
	}
	fmt.Println("== token rewriting ==")
	t := newToken("cowork", "C:\\Users\\Example\\AppData\\Roaming\\Claude", "windows", "/Users/macuser/Library/Application Support/Claude")
	check("win->mac text", t.sub("at C:\\Users\\Example\\AppData\\Roaming\\Claude\\local-agent-mode-sessions\\x end", false) == "at /Users/macuser/Library/Application Support/Claude/local-agent-mode-sessions/x end")
	check("win->mac json", t.sub("{\"p\": \"C:\\\\Users\\\\Example\\\\AppData\\\\Roaming\\\\Claude\\\\c.json\"}", true) == "{\"p\": \"/Users/macuser/Library/Application Support/Claude/c.json\"}")
	check("win(fwd)->mac", t.sub("see C:/Users/Example/AppData/Roaming/Claude/skills end", false) == "see /Users/macuser/Library/Application Support/Claude/skills end")
	tm := newToken("main", "C:\\Users\\Example\\Desktop\\Projects", "windows", "/Users/mac/Backup/Projects")
	check("win->mac json spaces", tm.sub("{\"f\":\"C:\\\\Users\\\\Example\\\\Desktop\\\\Projects\\\\My Files\\\\a.txt\"}", true) == "{\"f\":\"/Users/mac/Backup/Projects/My Files/a.txt\"}")
	t2 := newToken("cowork", "/Users/example/Library/Application Support/Claude", "darwin", "C:\\Users\\Bob\\AppData\\Roaming\\Claude")
	check("mac->win text", t2.sub("at /Users/example/Library/Application Support/Claude/s/a stop", false) == "at C:\\Users\\Bob\\AppData\\Roaming\\Claude\\s\\a stop")
	check("mac->win json", t2.sub("{\"p\":\"/Users/example/Library/Application Support/Claude/x\"}", true) == "{\"p\":\"C:\\\\Users\\\\Bob\\\\AppData\\\\Roaming\\\\Claude\\\\x\"}")
	check("munge win", mungeCC(`C:\Users\Example\AppData\Roaming\Claude`) == "C--Users-Example-AppData-Roaming-Claude")
	check("munge misc", mungeCC("/Users/mac user/dir_1") == "-Users-mac-user-dir-1")

	fmt.Println("== user-files location ==")
	// Claude moved this folder (~/Documents/Claude -> ~/Claude). A legacy source
	// must land where the CURRENT Claude on the destination will look for it,
	// not at the source's old path.
	blank, _ := os.MkdirTemp("", "cmhome")
	defer os.RemoveAll(blank)
	check("fresh destination gets ~/Claude", userFilesDest(blank, "") == filepath.Join(blank, "Claude"))
	os.MkdirAll(filepath.Join(blank, "Documents", "Claude"), 0755)
	check("legacy destination keeps ~/Documents/Claude", userFilesDest(blank, "") == filepath.Join(blank, "Documents", "Claude"))
	os.MkdirAll(filepath.Join(blank, "Claude"), 0755)
	check("current folder wins when both exist", userFilesDest(blank, "") == filepath.Join(blank, "Claude"))
	cfgRoot, _ := os.MkdirTemp("", "cmcfg")
	defer os.RemoveAll(cfgRoot)
	os.WriteFile(filepath.Join(cfgRoot, "claude_desktop_config.json"),
		[]byte("{\"coworkUserFilesPath\":\""+ns2j(filepath.Join(blank, "Custom"))+"\"}"), 0644)
	check("destination's own setting wins", userFilesDest(blank, cfgRoot) == filepath.Join(blank, "Custom"))
	foreign := filepath.Join(blank, "SomeOtherClaude")
	os.MkdirAll(foreign, 0755)
	check("another install's folder is not swept in from the local home",
		userFilesRoot(foreign, blank) == "")
	// ...but a normal install that simply is not on the default path (the Windows
	// non-C: drive sweep) must still find the user's files
	savedRoots := machineCoworkRoots
	registerMachineCoworkRoot(foreign)
	check("user files still found when Claude lives off the default path",
		userFilesRoot(foreign, blank) == filepath.Join(blank, "Claude"))
	machineCoworkRoots = savedRoots // this global must not leak into later checks

	fmt.Println("== exclusions + export/import (merge) ==")
	work, _ := os.MkdirTemp("", "cmtest")
	defer os.RemoveAll(work)
	cowork := filepath.Join(work, "src_cowork")
	os.MkdirAll(filepath.Join(cowork, "local-agent-mode-sessions", "spaces", "s1", "memory"), 0755)
	os.MkdirAll(filepath.Join(cowork, "Cache"), 0755)
	os.MkdirAll(filepath.Join(cowork, "vm_bundles"), 0755)
	os.MkdirAll(filepath.Join(cowork, "local-agent-mode-sessions", "rpm", "plugin_abc", "skills", "myskill"), 0755)
	os.MkdirAll(filepath.Join(cowork, "claude-code-sessions"), 0755)
	os.WriteFile(filepath.Join(cowork, "claude-code-sessions", "local_cc.json"), []byte("{}"), 0644)
	mainD := filepath.Join(work, "MainData")
	os.MkdirAll(filepath.Join(mainD, "Sub"), 0755)
	extra := filepath.Join(work, "ExtraData")
	os.MkdirAll(extra, 0755)
	os.WriteFile(filepath.Join(extra, "data.txt"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(cowork, "claude_desktop_config.json"), []byte("{\"connectedFolders\":[\""+mainD+"\",\""+extra+"\"],\"mcpServers\":{\"github\":{},\"gmail\":{}},\"coworkUserFilesPath\":\""+ns2j(filepath.Join(work, "UserFiles"))+"\"}"), 0644)
	os.MkdirAll(filepath.Join(cowork, "ChromeNativeHost"), 0755)
	os.WriteFile(filepath.Join(cowork, "ChromeNativeHost", "pair.json"), []byte("{\"host\":\"old-pc\"}"), 0644)
	os.WriteFile(filepath.Join(cowork, "buddy-tokens.json"), []byte("{\"tok\":\"x\"}"), 0644)
	os.WriteFile(filepath.Join(cowork, "local-agent-mode-sessions", "spaces", "s1", "memory", "MEMORY.md"), []byte("data in "+mainD+"\n"), 0644)
	os.WriteFile(filepath.Join(cowork, "Cache", "j.bin"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(cowork, "vm_bundles", "img.bin"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(cowork, ".credentials.json"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(cowork, "history.jsonl"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(cowork, ".audit-key"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(cowork, "local-agent-mode-sessions", "rpm", "plugin_abc", "skills", "myskill", "SKILL.md"), []byte("---\nname: My Skill\n---\n"), 0644)
	sessDir := filepath.Join(cowork, "local-agent-mode-sessions", "spaces", "s1", "local_ab")
	sessOut := filepath.Join(sessDir, "outputs")
	pd := filepath.Join(sessDir, ".claude", "projects", mungeCC(sessOut))
	os.MkdirAll(pd, 0755)
	os.WriteFile(filepath.Join(pd, "cli-sess-1.jsonl"), []byte("{\"cwd\":\""+sessOut+"\"}\n"), 0644)
	os.WriteFile(filepath.Join(sessDir, "ref.json"), []byte("{\"proj\":\""+mungeCC(sessOut)+"\"}"), 0644)
	os.WriteFile(sessDir+".json", []byte("{\"sessionId\":\"local_ab\",\"cliSessionId\":\"cli-sess-1\",\"cwd\":\""+sessOut+"\",\"title\":\"T\",\"spaceId\":\"sp1\",\"remoteMcpServersConfig\":[{\"uuid\":\"u1\",\"name\":\"Canva\"}]}"), 0644)
	lam := filepath.Join(cowork, "local-agent-mode-sessions", "spaces")
	os.WriteFile(filepath.Join(lam, "spaces.json"), []byte("{\"spaces\":[{\"id\":\"sp1\",\"name\":\"My Real Project\",\"folders\":[{\"path\":\""+ns2j(mainD)+"\"}]}]}"), 0644)
	ufd := filepath.Join(work, "UserFiles")
	os.MkdirAll(filepath.Join(ufd, "Scheduled", "mytask"), 0755)
	os.WriteFile(filepath.Join(ufd, "Scheduled", "mytask", "SKILL.md"), []byte("---\nname: My Task\n---\nrun daily\n"), 0644)
	os.WriteFile(filepath.Join(lam, "scheduled-tasks.json"), []byte("{\"scheduledTasks\":[{\"id\":\"t1\",\"filePath\":\""+ns2j(filepath.Join(ufd, "Scheduled", "mytask", "SKILL.md"))+"\"}]}"), 0644)
	os.WriteFile(filepath.Join(lam, "cowork-gb-cache.json"), []byte("{}"), 0644)
	os.MkdirAll(filepath.Join(cowork, "claude-code-vm"), 0755)
	os.WriteFile(filepath.Join(cowork, "claude-code-vm", "vm.img"), []byte("x"), 0644)
	os.MkdirAll(filepath.Join(cowork, "pending-uploads"), 0755)
	os.WriteFile(filepath.Join(cowork, "pending-uploads", "u.bin"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(cowork, "ant-device-registry.json"), []byte("{}"), 0644)
	os.WriteFile(filepath.Join(cowork, "ant-did"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(cowork, "window-state.json"), []byte("{}"), 0644)
	// --- credential material that must never enter an archive, at ANY depth ---
	os.WriteFile(filepath.Join(cowork, "host-creds-9fa2c1.json"), []byte("{\"token\":\"sk-SECRET\"}"), 0600)
	os.MkdirAll(filepath.Join(cowork, "ccd-session-secrets", "sess1"), 0700)
	os.WriteFile(filepath.Join(cowork, "ccd-session-secrets", "sess1", "adc.json"), []byte("{\"key\":\"SECRET\"}"), 0600)
	os.WriteFile(filepath.Join(lam, "host-creds-deep.json"), []byte("{\"token\":\"sk-SECRET\"}"), 0600)
	os.MkdirAll(filepath.Join(lam, "s1", "ccd-session-secrets"), 0700)
	os.WriteFile(filepath.Join(lam, "s1", "ccd-session-secrets", "aws"), []byte("SECRET"), 0600)
	os.MkdirAll(filepath.Join(lam, "s1", "ChromeNativeHost"), 0755)
	os.WriteFile(filepath.Join(lam, "s1", "ChromeNativeHost", "pair.json"), []byte("{\"host\":\"old-pc\"}"), 0644)
	// --- downloaded, arch-specific runtime (top level only) ---
	os.MkdirAll(filepath.Join(cowork, "claude-code"), 0755)
	os.WriteFile(filepath.Join(cowork, "claude-code", "claude"), []byte("ELFBINARY"), 0755)
	// ...while a PLUGIN that happens to be called claude-code must survive
	os.MkdirAll(filepath.Join(cowork, "cowork_plugins", "claude-code"), 0755)
	os.WriteFile(filepath.Join(cowork, "cowork_plugins", "claude-code", "plugin.json"), []byte("{\"name\":\"claude-code\"}"), 0644)
	// --- plugins + account settings + Cowork memory (must travel) ---
	os.MkdirAll(filepath.Join(cowork, "cowork_plugins", "my-plugin", "skills", "s"), 0755)
	os.WriteFile(filepath.Join(cowork, "cowork_plugins", "my-plugin", "plugin.json"), []byte("{\"name\":\"my-plugin\"}"), 0644)
	os.WriteFile(filepath.Join(lam, "cowork_account_settings.json"), []byte("{\"displayName\":\"Roger\",\"memoryEnabled\":true}"), 0644)
	os.MkdirAll(filepath.Join(cowork, "local-agent-mode-sessions", "spaces", "s1", "memory", "memory"), 0755)
	os.WriteFile(filepath.Join(cowork, "local-agent-mode-sessions", "spaces", "s1", "memory", "CLAUDE.md"), []byte("global instructions\n"), 0644)
	os.WriteFile(filepath.Join(cowork, "local-agent-mode-sessions", "spaces", "s1", "memory", "memory", "prefs.md"), []byte("---\nname: prefs\n---\nlikes HTML twins\n"), 0644)
	// --- user-files root: artifacts, scheduled tasks AND project folders travel ---
	os.MkdirAll(filepath.Join(ufd, "Artifacts"), 0755)
	os.WriteFile(filepath.Join(ufd, "Artifacts", "dash.html"), []byte("<html></html>"), 0644)
	os.MkdirAll(filepath.Join(ufd, "Projects", "BigProject"), 0755)
	os.WriteFile(filepath.Join(ufd, "Projects", "BigProject", "notes.md"), []byte("my work\n"), 0644)
	os.WriteFile(filepath.Join(ufd, "host-creds-uf.json"), []byte("{\"token\":\"sk-SECRET\"}"), 0600)

	ccjson := filepath.Join(work, ".claude.json")
	os.WriteFile(ccjson, []byte("{\"primaryApiKey\":\"sk-ant-SECRET\",\"oauthAccount\":{\"t\":\"SECRET\"},\"projects\":{\"/myproj\":{}},\"mcpServers\":{\"gh\":{}}}"), 0600)

	out := filepath.Join(work, "out")
	curOS := "darwin"
	if osName() == "windows" {
		curOS = "windows"
	}
	pkg := export(cowork, "", ccjson, mainD, "DATA", out, "PKG", curOS, true,
		[]string{mainD, filepath.Join(mainD, "Sub"), extra}, "", false, nil)
	check("export produced a .zip", strings.HasSuffix(pkg, ".zip") && isFile(pkg))
	ents := zipEntries(pkg)
	check("soul cowork present", ents["01_Claude_Core/cowork/claude_desktop_config.json"])
	check("connectors recorded in package", ents["01_Claude_Core/connectors.json"])
	check("user files exported (scheduled tasks travel)", ents["01_Claude_Core/claude_user_files/Scheduled/mytask/SKILL.md"])
	check("new host-locked/bloat excluded", !ents["01_Claude_Core/cowork/claude-code-vm/vm.img"] && !ents["01_Claude_Core/cowork/pending-uploads/u.bin"] && !ents["01_Claude_Core/cowork/ant-device-registry.json"] && !ents["01_Claude_Core/cowork/ant-did"] && !ents["01_Claude_Core/cowork/window-state.json"] && !ents["01_Claude_Core/cowork/local-agent-mode-sessions/spaces/cowork-gb-cache.json"])
	check("credentials never exported, top level or nested",
		!ents["01_Claude_Core/cowork/host-creds-9fa2c1.json"] &&
			!ents["01_Claude_Core/cowork/ccd-session-secrets/sess1/adc.json"] &&
			!ents["01_Claude_Core/cowork/local-agent-mode-sessions/spaces/host-creds-deep.json"] &&
			!ents["01_Claude_Core/cowork/local-agent-mode-sessions/spaces/s1/ccd-session-secrets/aws"] &&
			!ents["01_Claude_Core/cowork/local-agent-mode-sessions/spaces/s1/ChromeNativeHost/pair.json"])
	check("no secret bytes in Claude's own trees", !zipContainsSecret(pkg, "SECRET"))
	check("arch-specific claude-code runtime excluded", !ents["01_Claude_Core/cowork/claude-code/claude"])
	check("plugins travel", ents["01_Claude_Core/cowork/cowork_plugins/my-plugin/plugin.json"])
	check("account settings travel", ents["01_Claude_Core/cowork/local-agent-mode-sessions/spaces/cowork_account_settings.json"])
	check("Claude Code API key stripped from .claude.json", !zipEntryContains(pkg, "01_Claude_Core/claude_code_home/.claude.json", "sk-ant-SECRET"))
	check(".claude.json config still travels", zipEntryContains(pkg, "01_Claude_Core/claude_code_home/.claude.json", "myproj"))
	badcc := filepath.Join(work, ".claude.bad.json")
	os.WriteFile(badcc, []byte("\xef\xbb\xbf{\"primaryApiKey\":\"sk-ant-SECRET\"} truncated"), 0600)
	badPkg := export(cowork, "", badcc, mainD, "DATA", out, "BADCC", curOS, false, nil, "", false, nil)
	check("an unreadable .claude.json is left out, never shipped blind",
		!zipEntries(badPkg)["01_Claude_Core/claude_code_home/.claude.json"] && !zipContainsSecret(badPkg, "sk-ant-SECRET"))
	check("Cowork memory travels (global instructions + notes)",
		ents["01_Claude_Core/cowork/local-agent-mode-sessions/spaces/s1/memory/CLAUDE.md"] &&
			ents["01_Claude_Core/cowork/local-agent-mode-sessions/spaces/s1/memory/memory/prefs.md"])
	check("artifacts travel in core", ents["01_Claude_Core/claude_user_files/Artifacts/dash.html"])
	check("project folders under the user-files root travel too", ents["01_Claude_Core/claude_user_files/Projects/BigProject/notes.md"])
	check("credentials excluded from the user-files root as well", !ents["01_Claude_Core/claude_user_files/host-creds-uf.json"])
	check("a plugin named claude-code survives (exclusion is top-level only)", ents["01_Claude_Core/cowork/cowork_plugins/claude-code/plugin.json"])
	conns := enumerateConnections(cowork, "", "", false)
	gotName := false
	for _, c := range conns {
		if c.Name == "My Real Project" {
			gotName = true
		}
	}
	check("project labeled with real spaces.json name", gotName)
	gotCanva := false
	for _, c := range enumerateConnectors(cowork, "", "") {
		if c == "Canva" {
			gotCanva = true
		}
	}
	check("connector found in session remoteMcpServersConfig", gotCanva)
	check("chrome pairing excluded from export", !ents["01_Claude_Core/cowork/ChromeNativeHost/pair.json"] && !ents["01_Claude_Core/cowork/buddy-tokens.json"])
	check("Cache excluded", !anyPrefix(ents, "01_Claude_Core/cowork/Cache/"))
	check("vm_bundles excluded", !anyPrefix(ents, "01_Claude_Core/cowork/vm_bundles/"))
	check(".credentials.json excluded", !ents["01_Claude_Core/cowork/.credentials.json"])
	check(".audit-key excluded", !ents["01_Claude_Core/cowork/.audit-key"])
	check("history.jsonl excluded", !ents["01_Claude_Core/cowork/history.jsonl"])
	check("skill backed up", ents["02_Claude_Extra/skills_backup/plugin/My_Skill/SKILL.md"])
	check("vault copied non-main", anyPrefix(ents, "02_Claude_Extra/data_vault/ExtraData/"))
	check("vault skipped sub-of-main", !anyPrefix(ents, "02_Claude_Extra/data_vault/Sub/"))
	check("vault skipped main itself", !anyPrefix(ents, "02_Claude_Extra/data_vault/MainData/"))

	ns := func(s string) string { return sepRe.ReplaceAllString(s, "/") }
	newMain := "D:\\Backup\\MainData"
	rto := filepath.Join(work, "restored")
	impMsgs := []string{}
	importPkg(pkg, newMain, "windows", "C:\\Users\\Bob", rto, "", true, false, func(m string) { impMsgs = append(impMsgs, m) })
	cfg := readRaw(filepath.Join(rto, "cowork", "claude_desktop_config.json"))
	check("import re-pointed main", strings.Contains(ns(cfg), ns(newMain)))
	check("import reconnected connected folder (cross-OS)", strings.Contains(ns(cfg), "C:/Users/Bob") && strings.Contains(cfg, "ExtraData") && !strings.Contains(ns(cfg), ns(extra)))
	check("vault data pulled", isFile(filepath.Join(rto, "vault", "ExtraData", "data.txt")))
	foundMem := false
	filepath.WalkDir(filepath.Join(rto, "cowork", "local-agent-mode-sessions"), func(p string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() && d.Name() == "MEMORY.md" {
			foundMem = true
		}
		return nil
	})
	check("memory merged across", foundMem)
	check("code sessions restored (merge)", isFile(filepath.Join(rto, "cowork", "claude-code-sessions", "local_cc.json")))
	expMunged := mungeCC(`C:\Users\Bob\AppData\Roaming\Claude\local-agent-mode-sessions\spaces\s1\local_ab\outputs`)
	check("transcript dir re-munged (resume fix)", isFile(filepath.Join(rto, "cowork", "local-agent-mode-sessions", "spaces", "s1", "local_ab", ".claude", "projects", expMunged, "cli-sess-1.jsonl")))
	check("munged path rewritten inside files", strings.Contains(readRaw(filepath.Join(rto, "cowork", "local-agent-mode-sessions", "spaces", "s1", "local_ab", "ref.json")), expMunged))
	check("verify report: conversation resumable 1/1", strings.Contains(strings.Join(impMsgs, "\n"), "conversations resumable: 1/1"))
	check("connector reconnect popup emitted", strings.Contains(strings.Join(impMsgs, "\n"), "@@POP@@") && strings.Contains(strings.Join(impMsgs, "\n"), "github"))
	check("chrome pairing not restored", !exists(filepath.Join(rto, "cowork", "ChromeNativeHost")) && !exists(filepath.Join(rto, "cowork", "buddy-tokens.json")))
	check("user files restored", isFile(filepath.Join(rto, "user_files", "Scheduled", "mytask", "SKILL.md")))
	schedRaw := ns(readRaw(filepath.Join(rto, "cowork", "local-agent-mode-sessions", "spaces", "scheduled-tasks.json")))
	check("scheduled task path rewritten to new machine", strings.Contains(schedRaw, "C:/Users/Bob") && !strings.Contains(schedRaw, ns(filepath.Join(work, "UserFiles"))))
	spacesRaw := ns(readRaw(filepath.Join(rto, "cowork", "local-agent-mode-sessions", "spaces", "spaces.json")))
	check("spaces.json folder path rewritten", strings.Contains(spacesRaw, ns(newMain)) && !strings.Contains(spacesRaw, ns(mainD)))
	check("plugins restored", isFile(filepath.Join(rto, "cowork", "cowork_plugins", "my-plugin", "plugin.json")))
	check("a plugin named claude-code survives the RESTORE too (merge re-roots the walk)",
		isFile(filepath.Join(rto, "cowork", "cowork_plugins", "claude-code", "plugin.json")))
	check("Cowork memory restored", isFile(filepath.Join(rto, "cowork", "local-agent-mode-sessions", "spaces", "s1", "memory", "memory", "prefs.md")))
	// A package built by an OLDER Migrator can still contain credential material,
	// at any depth. Import must refuse it in BOTH modes -- so the fix is not
	// export-only -- while still restoring ordinary files (the positive control
	// keeps this test from passing vacuously on a broken archive).
	poisoned := filepath.Join(work, "out", "POISONED.zip")
	perr := zipWithExtra(pkg, poisoned, map[string]string{
		"01_Claude_Core/cowork/host-creds-old.json":                                            "{\"token\":\"sk-SECRET\"}",
		"01_Claude_Core/cowork/ccd-session-secrets/sess1/adc.json":                             "{\"key\":\"SECRET\"}",
		"01_Claude_Core/cowork/local-agent-mode-sessions/spaces/s1/host-creds-deep.json":       "{\"token\":\"sk-SECRET\"}",
		"01_Claude_Core/cowork/local-agent-mode-sessions/spaces/s1/ChromeNativeHost/pair.json": "{\"host\":\"old-pc\"}",
		"01_Claude_Core/cowork/.audit-key":                                                     "SECRET",
		"01_Claude_Core/cowork/ant-did":                                                        "SECRET",
		"01_Claude_Core/cowork/claude-code/claude":                                             "ELFBINARY",
		"01_Claude_Core/claude_code/.credentials.json":                                         "{\"oauth\":\"SECRET\"}",
		"01_Claude_Core/claude_code/ccd-session-secrets/a/adc":                                 "SECRET",
		"01_Claude_Core/claude_user_files/host-creds-uf2.json":                                 "{\"token\":\"sk-SECRET\"}",
		"01_Claude_Core/cowork/local-agent-mode-sessions/spaces/s1/keepme.txt":                 "ordinary file",
	})
	check("poisoned test archive was actually built", perr == nil && isFile(poisoned))
	for _, tc := range []struct {
		name  string
		merge bool
	}{{"merge", true}, {"replace", false}} {
		rtoP := filepath.Join(work, "restoredPoison_"+tc.name)
		importPkg(poisoned, newMain, "windows", "C:\\Users\\Bob", rtoP, "", tc.merge, false, nil)
		cw := filepath.Join(rtoP, "cowork")
		check("positive control: ordinary file restored ("+tc.name+")",
			isFile(filepath.Join(cw, "local-agent-mode-sessions", "spaces", "s1", "keepme.txt")))
		check("credentials refused from an older package, nested too ("+tc.name+")",
			!exists(filepath.Join(cw, "host-creds-old.json")) &&
				!exists(filepath.Join(cw, "ccd-session-secrets")) &&
				!exists(filepath.Join(cw, "local-agent-mode-sessions", "spaces", "s1", "host-creds-deep.json")) &&
				!exists(filepath.Join(cw, "local-agent-mode-sessions", "spaces", "s1", "ccd-session-secrets")) &&
				!exists(filepath.Join(cw, ".audit-key")) &&
				!exists(filepath.Join(cw, "ant-did")))
		check("nested browser pairing refused ("+tc.name+")",
			!exists(filepath.Join(cw, "local-agent-mode-sessions", "spaces", "s1", "ChromeNativeHost")))
		check("Claude Code + user-files restores are filtered too ("+tc.name+")",
			!exists(filepath.Join(rtoP, "claude_code", ".credentials.json")) &&
				!exists(filepath.Join(rtoP, "claude_code", "ccd-session-secrets")) &&
				!exists(filepath.Join(rtoP, "user_files", "host-creds-uf2.json")))
		check("stale arch-specific runtime never restored ("+tc.name+")",
			!exists(filepath.Join(cw, "claude-code", "claude")))
	}

	rtoDry := filepath.Join(work, "restoredDry")
	dryMsgs := []string{}
	importPkg(pkg, newMain, "windows", "C:\\Users\\Bob", rtoDry, "", true, true, func(m string) { dryMsgs = append(dryMsgs, m) })
	dj := strings.Join(dryMsgs, "\n")
	check("dry run writes nothing", !exists(filepath.Join(rtoDry, "cowork")))
	check("dry run reports the plan", strings.Contains(dj, "DRY RUN") && strings.Contains(dj, "Conversations in package"))

	rto2 := filepath.Join(work, "restored2")
	os.MkdirAll(filepath.Join(rto2, "cowork", "Local Storage", "leveldb"), 0755)
	os.WriteFile(filepath.Join(rto2, "cowork", "Local Storage", "leveldb", "LOG"), []byte("x"), 0644)
	// This machine already keeps its user files somewhere specific. Restoring the
	// old computer's config must not wipe that setting -- and whatever the config
	// ends up saying must match where the files were actually written.
	myFiles := filepath.Join(work, "MyClaudeFiles")
	os.MkdirAll(myFiles, 0755)
	os.WriteFile(filepath.Join(rto2, "cowork", "claude_desktop_config.json"),
		[]byte("{\"coworkUserFilesPath\":\""+ns2j(myFiles)+"\"}"), 0644)
	importPkg(pkg, newMain, "windows", "C:\\Users\\Bob", rto2, "", true, false, nil)
	check("merge keeps session/login state", isFile(filepath.Join(rto2, "cowork", "Local Storage", "leveldb", "LOG")))
	check("this machine's user-files setting survives the restore",
		strings.Contains(ns(readRaw(filepath.Join(rto2, "cowork", "claude_desktop_config.json"))), ns(myFiles)))
	check("user files restored under the honoured setting",
		isFile(filepath.Join(rto2, "user_files", "Artifacts", "dash.html")))

	// ...and when this machine's setting is STALE (unplugged drive, path from an
	// older machine), the config is re-pointed at where the files really went --
	// never left asserting a location nothing was written to.
	rtoStale := filepath.Join(work, "restoredStale")
	os.MkdirAll(filepath.Join(rtoStale, "cowork"), 0755)
	os.WriteFile(filepath.Join(rtoStale, "cowork", "claude_desktop_config.json"),
		[]byte("{\"coworkUserFilesPath\":\""+ns2j(filepath.Join(work, "GoneDrive", "Claude"))+"\"}"), 0644)
	importPkg(pkg, newMain, "windows", "C:\\Users\\Bob", rtoStale, "", true, false, nil)
	staleCfg := ns(readRaw(filepath.Join(rtoStale, "cowork", "claude_desktop_config.json")))
	check("a stale user-files setting is re-pointed at the restored files",
		!strings.Contains(staleCfg, "GoneDrive") && strings.Contains(staleCfg, "C:/Users/Bob/Claude"))
	hasBak := false
	if ents, _ := os.ReadDir(rto2); ents != nil {
		for _, e := range ents {
			if strings.Contains(e.Name(), "__backup__") {
				hasBak = true
			}
		}
	}
	check("merge made no cowork backup", !hasBak)

	rto3 := filepath.Join(work, "restored3")
	importPkg(pkg, "", "windows", "C:\\Users\\Bob", rto3, "", false, false, nil)
	check("replace mode writes cowork", isFile(filepath.Join(rto3, "cowork", "claude_desktop_config.json")))

	selftestV332(check)
	selftestWinRoots(check)

	if fails == 0 {
		fmt.Println("\nALL PASSED: 0 failed")
	} else {
		fmt.Printf("\nFAILURES: %d failed\n", fails)
	}
	if fails > 0 {
		return 1
	}
	return 0
}

// ns2j embeds a path in a JSON string literal (escapes backslashes).
func ns2j(p string) string { return strings.ReplaceAll(p, "\\", "\\\\") }
