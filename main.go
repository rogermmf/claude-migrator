package main

import (
	"fmt"
	"os"
	"path/filepath"
)

const VERSION = "3.32.0"

const TOOL = "Finessed Claude Migrator"

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "conns" {
		cw, cj := "", ""
		for i := 1; i+1 < len(args); i += 2 {
			if args[i] == "--cowork" {
				cw = args[i+1]
			}
			if args[i] == "--ccjson" {
				cj = args[i+1]
			}
		}
		cmdConns(cw, cj)
		return
	}
	if len(args) > 0 && args[0] == "fixpaths" {
		// Repair saved folder paths that still point at another computer.
		// `fixpaths --dry-run` lists every change without writing anything.
		os.Exit(cmdFixPaths(args[1:]))
	}
	if len(args) > 0 && args[0] == "selftest" {
		os.Exit(selftest())
	}
	if len(args) > 0 && args[0] == "version" {
		fmt.Println(TOOL, VERSION)
		return
	}
	runUI()
}

func cmdConns(coworkRoot, ccjson string) {
	home, _ := os.UserHomeDir()
	defCowork, defCC, defCCJ := defaultRoots(osName(), home)
	if coworkRoot == "" {
		coworkRoot = defCowork
	}
	if ccjson == "" {
		ccjson = defCCJ
	}
	for _, g := range enumerateConnections(coworkRoot, "", ccjson, true) {
		fmt.Printf("[%s] %s\n", g.Scope, g.Name)
		for _, f := range g.Folders {
			fmt.Printf("    - %s (%s, exists=%v)\n", f.Path, mb(f.Bytes), f.Exists)
		}
	}
	warns := probeLayout(coworkRoot)
	hw, _ := healthWarnings(fixRoots{Cowork: coworkRoot, ClaudeCode: defCC, CCJSON: ccjson}, liveHost())
	for _, w := range append(warns, hw...) {
		fmt.Println("WARNING:", w)
	}
}

// cmdFixPaths parses `fixpaths [--dry-run] [--cowork DIR] [--claude-code DIR]
// [--ccjson FILE] [--home DIR]`. Without root flags it repairs this machine's
// own Claude data, and then refuses while Claude is running.
func cmdFixPaths(args []string) int {
	h := liveHost()
	defCowork, defCC, defCCJ := defaultRoots(osName(), h.Home)
	r := fixRoots{Cowork: defCowork, ClaudeCode: defCC, CCJSON: defCCJ}
	dry := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		val := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			fmt.Println("missing value for", a)
			os.Exit(2)
			return ""
		}
		switch a {
		case "--dry-run":
			dry = true
		case "--cowork":
			r.Cowork = val()
		case "--claude-code":
			r.ClaudeCode = val()
		case "--ccjson":
			r.CCJSON = val()
		case "--home":
			h.Home = val()
		default:
			fmt.Println("usage: ClaudeMigrator fixpaths [--dry-run] [--cowork DIR] [--claude-code DIR] [--ccjson FILE] [--home DIR]")
			return 2
		}
	}
	return fixPaths(r, h, touchesLiveRoots(r), dry, nil)
}

// touchesLiveRoots reports whether any root is this machine's own Claude data.
func touchesLiveRoots(r fixRoots) bool {
	home, _ := os.UserHomeDir()
	defCowork, defCC, defCCJ := defaultRoots(osName(), home)
	for _, p := range [][2]string{{r.Cowork, defCowork}, {r.ClaudeCode, defCC}, {r.CCJSON, defCCJ}} {
		if p[0] != "" && norm(p[0]) == norm(p[1]) {
			return true
		}
	}
	for _, m := range machineCoworkRoots {
		if r.Cowork != "" && norm(r.Cowork) == norm(m) {
			return true
		}
	}
	return false
}

func folderStats(path string) (int, int64, bool) {
	files := 0
	var total int64
	lim := 200000
	capped := false
	filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		files++
		if fi, e := os.Stat(p); e == nil {
			total += fi.Size()
		}
		if files >= lim {
			capped = true
			return filepath.SkipAll
		}
		return nil
	})
	return files, total, capped
}
