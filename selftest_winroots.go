package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// selftestWinRoots covers the Windows data-folder resolution (Claude-Data,
// the classic folder, the MSIX redirect). It builds fake folders under a temp
// directory, so it runs the same on every OS.
func selftestWinRoots(check func(string, bool)) {
	fmt.Println("== Windows data folders (Claude-Data) ==")
	work, _ := os.MkdirTemp("", "cmwin")
	defer os.RemoveAll(work)
	ad := filepath.Join(work, "AppData", "Roaming")
	lad := filepath.Join(work, "AppData", "Local")
	classic := filepath.Join(ad, "Claude")
	cdata := filepath.Join(lad, "Claude-Data")
	family := filepath.Join(cdata, "claude_pzs8sxrjxfjjc")
	msix := filepath.Join(lad, "Packages", msixFamily, "LocalCache", "Roaming", "Claude")
	mk := func(root string, age time.Duration) {
		p := filepath.Join(root, "local-agent-mode-sessions")
		os.MkdirAll(p, 0755)
		t := time.Now().Add(-age)
		os.Chtimes(p, t, t)
	}
	pick := func() string { return pickLiveCoworkRoot(windowsCoworkCandidates(ad, lad)) }

	check("W1 nothing installed: no folder is picked", pick() == "")

	mk(classic, 48*time.Hour)
	check("W2 classic folder alone is picked", pick() == classic)

	mk(cdata, time.Hour)
	check("W3 Claude-Data wins when it is the newer copy", pick() == cdata)
	check("W3 the older classic copy is reported as another root",
		len(otherCoworkRoots(windowsCoworkCandidates(ad, lad), cdata)) == 1)

	// the app switched back: the classic folder is written to again
	mk(classic, time.Minute)
	check("W4 the folder written to last wins, even if it is the old one", pick() == classic)

	// a finished move leaves only a marker in the old place
	os.RemoveAll(classic)
	os.MkdirAll(classic, 0755)
	os.WriteFile(filepath.Join(classic, ".user-data-left.claude_pzs8sxrjxfjjc"), []byte("x"), 0644)
	check("W5 a folder holding only the left-behind marker is not Claude data",
		!looksLikeClaudeRoot(classic) && pick() == cdata)

	// data one level down, under a package family folder
	os.RemoveAll(cdata)
	mk(family, time.Minute)
	check("W6 a family subfolder of Claude-Data is discovered", pick() == family)

	os.RemoveAll(cdata)
	mk(msix, time.Minute)
	check("W7 the MSIX redirect is still found", pick() == msix)

	// isDefaultCoworkRoot treats every one of these as this machine's own data
	mk(family, time.Minute)
	saved := machineCoworkRoots
	machineCoworkRoots = nil
	check("W8 Claude-Data, its subfolder, classic and MSIX all count as the local install",
		isDefaultCoworkRoot(cdata, work) && isDefaultCoworkRoot(family, work) &&
			isDefaultCoworkRoot(classic, work) && isDefaultCoworkRoot(msix, work))
	check("W8 an unrelated folder does not", !isDefaultCoworkRoot(filepath.Join(work, "Elsewhere"), work))
	machineCoworkRoots = saved
}
