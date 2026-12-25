package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Windows keeps Claude Desktop's data in more than one place, depending on the
// build and on whether a move finished:
//
//	%LOCALAPPDATA%\Claude-Data            current (Claude Desktop, Nov 2026 onward)
//	%LOCALAPPDATA%\Claude-Data\<family>   same, when the data sits one level down
//	%APPDATA%\Claude                      classic installer, and what a move leaves behind
//	%LOCALAPPDATA%\Packages\<family>\LocalCache\Roaming\Claude   MSIX redirect
//
// Several of these can exist at once: the app moves by copying, a move can stop
// part way, and the app can switch back. "The folder exists" therefore does not
// mean "the folder is live". The functions below list every candidate and pick
// the one that was written to most recently.

const msixFamily = "Claude_pzs8sxrjxfjjc"

// claudeRootMarkers are entries a real Claude data folder has. A folder that
// only holds a ".user-data-left.*" marker (what a completed move leaves in the
// old place) has none of them and is skipped.
var claudeRootMarkers = []string{
	"local-agent-mode-sessions",
	"claude_desktop_config.json",
	"claude-code-sessions",
	"config.json",
}

func winLocalAppData(home string) string {
	if lad := os.Getenv("LOCALAPPDATA"); lad != "" && osName() == "windows" {
		return lad
	}
	return filepath.Join(home, "AppData", "Local")
}

func winAppData(home string) string {
	if ad := os.Getenv("APPDATA"); ad != "" {
		return ad
	}
	return filepath.Join(home, "AppData", "Roaming")
}

// looksLikeClaudeRoot reports whether p holds Claude Desktop data.
func looksLikeClaudeRoot(p string) bool {
	if !isDir(p) {
		return false
	}
	for _, m := range claudeRootMarkers {
		if exists(filepath.Join(p, m)) {
			return true
		}
	}
	return false
}

// windowsCoworkCandidates lists every folder where Claude Desktop may keep its
// data on Windows, newest layout first. Folders are listed whether or not they
// exist; subfolders of Claude-Data are discovered rather than hardcoded.
func windowsCoworkCandidates(appData, localAppData string) []string {
	out := []string{}
	add := func(p string) {
		for _, e := range out {
			if norm(e) == norm(p) {
				return
			}
		}
		out = append(out, p)
	}
	cd := filepath.Join(localAppData, "Claude-Data")
	add(cd)
	if ents, err := os.ReadDir(cd); err == nil {
		for _, e := range ents {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				if sub := filepath.Join(cd, e.Name()); looksLikeClaudeRoot(sub) {
					add(sub)
				}
			}
		}
	}
	add(filepath.Join(appData, "Claude"))
	add(filepath.Join(localAppData, "Packages", msixFamily, "LocalCache", "Roaming", "Claude"))
	return out
}

// lastWritten returns the newest modification time among a Claude root's markers.
func lastWritten(root string) time.Time {
	var newest time.Time
	for _, m := range claudeRootMarkers {
		if fi, err := os.Stat(filepath.Join(root, m)); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest
}

// pickLiveCoworkRoot returns the candidate that holds Claude data and was
// written to most recently. On a tie the earlier candidate wins (newest layout
// first). Returns "" when no candidate holds Claude data.
func pickLiveCoworkRoot(cands []string) string {
	best, bestT := "", time.Time{}
	for _, c := range cands {
		if !looksLikeClaudeRoot(c) {
			continue
		}
		if t := lastWritten(c); best == "" || t.After(bestT) {
			best, bestT = c, t
		}
	}
	return best
}

// otherCoworkRoots returns the candidates that hold Claude data but were not
// picked, so the caller can tell the user that an older copy also exists.
func otherCoworkRoots(cands []string, picked string) []string {
	out := []string{}
	for _, c := range cands {
		if norm(c) != norm(picked) && looksLikeClaudeRoot(c) {
			out = append(out, c)
		}
	}
	return out
}
