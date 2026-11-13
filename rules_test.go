package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Pure-function tests for the v3.32 rules. CI runs only `go test ./...`, so
// every rule the selftest exercises end-to-end is also pinned here.

func TestDepthOneRulesArePerRoot(t *testing.T) {
	desk, code := exportRules(rootDesktop), exportRules(rootCode)
	for _, name := range []string{"config.json", "Preferences", "Local State", "fcache"} {
		if !desk.SkipFile(name, name) {
			t.Errorf("Desktop root must exclude top-level %q", name)
		}
		if desk.SkipFile(filepath.Join("rpm", "plugin_x", name), name) {
			t.Errorf("Desktop root must keep a nested %q", name)
		}
		if code.SkipFile(name, name) {
			t.Errorf("a Desktop-only rule fired in the Claude Code root for %q", name)
		}
	}
	if !code.SkipDir("sessions", "sessions") {
		t.Error("Claude Code root must exclude top-level sessions/")
	}
	if code.SkipDir(filepath.Join("plugins", "sessions"), "sessions") {
		t.Error("Claude Code root must keep a nested sessions/")
	}
	if desk.SkipDir("sessions", "sessions") {
		t.Error("the Code-only sessions rule fired in the Desktop root")
	}
	for _, r := range []*Rules{userFilesRules(), skillRules(), dataRules()} {
		for _, name := range []string{"config.json", "Preferences", "Local State", "sessions"} {
			if r.SkipFile(name, name) || r.SkipDir(name, name) {
				t.Errorf("a root-only rule fired in a user/skill/data walk for %q", name)
			}
		}
	}
	for _, imp := range []*Rules{importRules(rootDesktop, true), importRules(rootDesktop, false)} {
		if !imp.SkipFile("config.json", "config.json") || imp.SkipFile(filepath.Join("a", "config.json"), "config.json") {
			t.Error("import must refuse top-level config.json only")
		}
	}
	if !importRules(rootCode, false).SkipDir("sessions", "sessions") {
		t.Error("replace import must refuse the Code root's sessions/")
	}
}

func TestCredentialStoresAndKeyMaterial(t *testing.T) {
	for _, r := range []*Rules{exportRules(rootDesktop), exportRules(rootCode), importRules(rootDesktop, true),
		importRules(rootDesktop, false), importRules(rootCode, true), importRules(rootCode, false), skillRules()} {
		for _, name := range []string{"Cookies", "Cookies-journal", "Trust Tokens", "Trust Tokens-journal",
			"Network Persistent State", "link-key", "ssh-remote-server-state.json", "remote-control-state.json",
			".claude.json.backup", ".claude.json.backup.1700000000", ".claude.json.tmp.1.2", "host-creds-x.json"} {
			deep := filepath.Join("a", "b", name)
			if !r.SkipFile(deep, name) {
				t.Errorf("%q must be refused at any depth", name)
			}
		}
		if r.SkipFile(".claude.json", ".claude.json") {
			t.Error(".claude.json itself travels (scrubbed), it must not be skipped")
		}
	}
	uf := userFilesRules()
	if uf.SkipFile("Cookies", "Cookies") {
		t.Error("a user's own file called Cookies must travel")
	}
	if !uf.SkipFile("link-key", "link-key") || !uf.SkipFile(".claude.json.backup", ".claude.json.backup") {
		t.Error("key material and .claude.json copies are refused in user files too")
	}
}

func TestLayoutDrift(t *testing.T) {
	desk := exportRules(rootDesktop)
	for _, d := range []string{"GraphiteDawnCache", "DawnGraphiteCache"} {
		if !desk.SkipDir(d, d) {
			t.Errorf("%s must be excluded", d)
		}
	}
	ext := filepath.Join("Claude Extensions", "ext1", "node_modules")
	if desk.SkipDir(ext, "node_modules") {
		t.Error("node_modules inside Claude Extensions must be kept")
	}
	if !desk.SkipDir(filepath.Join("rpm", "p", "node_modules"), "node_modules") {
		t.Error("node_modules elsewhere must stay excluded")
	}
	if !exportRules(rootCode).SkipDir(filepath.Join("Claude Extensions", "e", "node_modules"), "node_modules") {
		t.Error("the Claude Extensions exemption belongs to the Desktop root only")
	}
}

func TestScrubClaudeJSONBytes(t *testing.T) {
	raw := []byte(`{"projects":{"/p":{}}}`)
	out, n, err := scrubClaudeJSONBytes(raw)
	if err != nil || n != 0 || out == nil || !bytes.Equal(out, raw) {
		t.Fatalf("nothing to drop must return the original bytes, got %q n=%d err=%v", out, n, err)
	}
	out, n, err = scrubClaudeJSONBytes([]byte(`{"machineID":"m","oauthAccount":{},"userID":"u","projects":{}}`))
	if err != nil || n != 3 || strings.Contains(string(out), "machineID") || !strings.Contains(string(out), "projects") {
		t.Fatalf("scrub failed: %q n=%d err=%v", out, n, err)
	}
	if _, _, err := scrubClaudeJSONBytes([]byte(`{"oauthAccount":`)); err == nil {
		t.Fatal("an unparseable file must fail closed")
	}
}

func TestTokenSegmentBoundaries(t *testing.T) {
	tb := newToken("home", `C:\Users\Bob`, "windows", "/Users/bob")
	cases := []struct{ in, want string }{
		{`C:\Users\Bobby\proj x`, `C:\Users\Bobby\proj x`},
		{`C:\Users\Bob\proj x`, "/Users/bob/proj x"},
		{`C:\Users\Bob`, "/Users/bob"},
		{`C:\Users\Bob. Next`, "/Users/bob. Next"},
		{`C:\Users\Bob.old\x`, `C:\Users\Bob.old\x`},
		{"/c/Users/Bob/proj", "/Users/bob/proj"},
		{"/C/Users/Bob", "/Users/bob"},
		{"/c/Users/Bobby", "/c/Users/Bobby"},
	}
	for _, c := range cases {
		if got := tb.sub(c.in, false); got != c.want {
			t.Errorf("text %q: got %q want %q", c.in, got, c.want)
		}
	}
	if got := tb.sub(`["C:\\Users\\Bobby","C:\\Users\\Bob\\x","C:\\Users\\Bob"]`, true); got != `["C:\\Users\\Bobby","/Users/bob/x","/Users/bob"]` {
		t.Errorf("json: got %q", got)
	}
	tp := newToken("home", "/Users/bob", "darwin", `C:\Users\Bob`)
	if got := tp.sub("/Users/bobby/x and /Users/bob/x", false); got != `/Users/bobby/x and C:\Users\Bob\x` {
		t.Errorf("posix source: got %q", got)
	}
}

func TestMungedBoundaries(t *testing.T) {
	if !mungedPrefixMatch("C--Users-Bob-proj", "C--Users-Bob") || !mungedPrefixMatch("c--users-bob", "C--Users-Bob") {
		t.Error("munged prefix must match on '-' or end of name")
	}
	if mungedPrefixMatch("C--Users-Bobby-proj", "C--Users-Bob") {
		t.Error("munged prefix must not match a longer name")
	}
	out, n := replaceMunged("x -Users-bob-p -Users-bobby -Volumes-x-Users-bob-q", "-Users-bob", "-Users-alice")
	if out != "x -Users-alice-p -Users-bobby -Volumes-x-Users-bob-q" || n != 1 {
		t.Errorf("replaceMunged: got %q n=%d", out, n)
	}
}

func TestUNCForms(t *testing.T) {
	tu := newToken("home", `\\nas\share\Bob`, "windows", "/Users/bob")
	if got := tu.sub(`a \\nas\share\Bob\p b`, false); got != "a /Users/bob/p b" {
		t.Errorf("UNC->posix text: %q", got)
	}
	if got := tu.sub(`{"p":"\\\\nas\\share\\Bob\\p"}`, true); got != `{"p":"/Users/bob/p"}` {
		t.Errorf("UNC->posix json: %q", got)
	}
	tuu := newToken("home", `\\old\s\Bob`, "windows", `\\new\s\Bob`)
	if got := tuu.sub(`\\old\s\Bob\x`, false); got != `\\new\s\Bob\x` {
		t.Errorf("UNC->UNC: %q", got)
	}
	if got := joinDest(`\\nas\share`, "x"); got != `\\nas\share\x` {
		t.Errorf("joinDest UNC: %q", got)
	}
}

func TestRewriteBytesCountsAndIsPure(t *testing.T) {
	tb := newToken("home", "/Users/bob", "darwin", "/Users/alice")
	in := []byte(`{"cwd":"/Users/bob/proj","dir":"-Users-bob-proj","other":"/Users/bobby"}`)
	keep := append([]byte{}, in...)
	out, n := rewriteBytes(in, true, []*Token{tb})
	if !bytes.Equal(in, keep) {
		t.Fatal("rewriteBytes modified its input")
	}
	if n != 2 || string(out) != `{"cwd":"/Users/alice/proj","dir":"-Users-alice-proj","other":"/Users/bobby"}` {
		t.Errorf("got %q n=%d", out, n)
	}
}

func TestMergedClaudeJSON(t *testing.T) {
	dir := t.TempDir()
	staged := filepath.Join(dir, "staged.json")
	live := filepath.Join(dir, "live.json")
	os.WriteFile(staged, []byte(`{"oauthAccount":{"e":"x"},"projects":{"/p":{}}}`), 0644)
	os.WriteFile(live, []byte(`{"oauthAccount":`), 0644)
	if _, _, ok := mergedClaudeJSON(staged, live, nil); ok {
		t.Error("an unparseable live file must not be merged over")
	}
	os.WriteFile(live, []byte(`{"oauthAccount":{"e":"local"},"projects":{"/q":{}}}`), 0644)
	b, _, ok := mergedClaudeJSON(staged, live, nil)
	if !ok || !strings.Contains(string(b), `"local"`) || !strings.Contains(string(b), "/p") || !strings.Contains(string(b), "/q") {
		t.Errorf("merge must keep the local account and add projects: %s", b)
	}
	os.Remove(live)
	b, _, ok = mergedClaudeJSON(staged, live, nil)
	if !ok || strings.Contains(string(b), "oauthAccount") {
		t.Errorf("a missing live file is created from projects only: %s ok=%v", b, ok)
	}
	os.WriteFile(staged, []byte(`nope`), 0644)
	if _, _, ok := mergedClaudeJSON(staged, live, nil); ok {
		t.Error("an unparseable staged file must not be merged")
	}
}

func TestBackupReportsFailure(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "root")
	os.MkdirAll(p, 0755)
	saved, savedStamp := fsRename, nowStamp
	defer func() { fsRename, nowStamp = saved, savedStamp }()
	nowStamp = func() string { return "T" }
	fsRename = func(a, b string) error { return os.ErrPermission }
	if _, err := backup(p, nil); err == nil {
		t.Fatal("a failed rename must be reported")
	}
	fsRename = saved
	os.MkdirAll(p+"__backup__T"+string(os.PathSeparator)+"x", 0755)
	if _, err := backup(p, nil); err == nil || !isDir(p) {
		t.Fatal("an occupied backup location must be reported, and the root left in place")
	}
	// a FILE root (~/.claude.json) onto an existing earlier backup: the OS would
	// silently replace it, so the check must happen before the rename
	f := filepath.Join(dir, "cfg.json")
	os.WriteFile(f, []byte("live"), 0644)
	os.WriteFile(f+"__backup__T", []byte("earlier backup"), 0644)
	if _, err := backup(f, nil); err == nil || readRaw(f+"__backup__T") != "earlier backup" || readRaw(f) != "live" {
		t.Fatal("an existing backup file must never be overwritten")
	}
}

func TestKeepInNeverReadmitsSecrets(t *testing.T) {
	r := &Rules{
		Dirs:   map[string]bool{"node_modules": true, "ccd-session-secrets": true},
		KeepIn: map[string]map[string]bool{"Claude Extensions": {"node_modules": true, "ccd-session-secrets": true}},
	}
	if r.SkipDir(filepath.Join("Claude Extensions", "e", "node_modules"), "node_modules") {
		t.Error("KeepIn must keep node_modules")
	}
	if !r.SkipDir(filepath.Join("Claude Extensions", "e", "ccd-session-secrets"), "ccd-session-secrets") {
		t.Error("KeepIn must never re-admit a secret directory")
	}
}

func TestNonASCIIUserName(t *testing.T) {
	tj := newToken("home", "/Users/jos", "darwin", "/Users/alice")
	if got := tj.sub("/Users/josé/x and /Users/jos/x", false); got != "/Users/josé/x and /Users/alice/x" {
		t.Errorf("a non-ASCII letter continues a user name: got %q", got)
	}
}
