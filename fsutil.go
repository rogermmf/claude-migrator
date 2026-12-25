package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const maxRewriteBytes = 25 * 1024 * 1024

func logln(cb func(string), f string, a ...interface{}) {
	s := fmt.Sprintf(f, a...)
	fmt.Println(s)
	if cb != nil {
		cb(s)
	}
}

// ----- fs helpers -----
func looksLikeText(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.Size() > maxRewriteBytes {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 65536)
	n, _ := f.Read(buf)
	return looksLikeTextBytes(buf[:n])
}

// looksLikeTextBytes is looksLikeText for bytes already in memory: the same
// size cap, and no NUL byte in the first 64 KiB.
func looksLikeTextBytes(b []byte) bool {
	if len(b) > maxRewriteBytes {
		return false
	}
	head := b
	if len(head) > 65536 {
		head = head[:65536]
	}
	for _, c := range head {
		if c == 0 {
			return false
		}
	}
	return true
}

// forEachKept is the single tree walk behind every copy, count and size pass:
// it calls fn for each file the rules keep. data is non-nil when the bytes to
// use differ from the file on disk (a scrubbed .claude.json); a .claude.json
// that cannot be scrubbed is withheld, so every pass sees the same file set.
func forEachKept(src string, r *Rules, fn func(p, rel string, data []byte)) {
	filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			if r.SkipDir(rel, d.Name()) {
				r.skipped(rel)
				return filepath.SkipDir
			}
			return nil
		}
		if r.SkipFile(rel, d.Name()) {
			r.skipped(rel)
			return nil
		}
		var data []byte
		if r != nil && r.ScrubClaudeJSON && d.Name() == ".claude.json" {
			b, _, err := scrubClaudeJSON(p)
			if err != nil {
				r.warn("    WARNING: left out %s -- it does not parse, so its sign-in fields cannot be removed (%v)", filepath.ToSlash(rel), err)
				return nil
			}
			data = b
		}
		fn(p, rel, data)
		return nil
	})
}

func matchGlob(name string, globs []string) bool {
	for _, g := range globs {
		if ok, _ := filepath.Match(g, name); ok {
			return true
		}
	}
	return false
}

func copyFile(s, d string) error {
	in, err := os.Open(s)
	if err != nil {
		return err
	}
	defer in.Close()
	os.MkdirAll(filepath.Dir(d), 0755)
	out, err := os.Create(d)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	out.Close()
	return err
}

func copyTree(src, dst string, r *Rules) (int, int64, int) {
	files, failed := 0, 0
	var total int64
	forEachKept(src, r, func(p, rel string, data []byte) {
		out := filepath.Join(dst, rel)
		var err error
		if data != nil {
			err = writeFileBytes(out, data)
		} else {
			err = copyFile(p, out)
		}
		if err != nil {
			failed++
			return
		}
		files++
		if data != nil {
			total += int64(len(data))
		} else if fi, e := os.Stat(p); e == nil {
			total += fi.Size()
		}
	})
	return files, total, failed
}

func writeFileBytes(d string, b []byte) error {
	os.MkdirAll(filepath.Dir(d), 0755)
	return os.WriteFile(d, b, 0644)
}

// incomingBytes returns the exact bytes an import will write for one staged
// file: the scrubbed bytes when given, path-rewritten when the file is text.
// It returns nil (and no error) for a file too big or too binary to rewrite --
// those are copied verbatim, so the staged file on disk IS the incoming bytes.
func incomingBytes(p string, data []byte, tokens []*Token) ([]byte, error) {
	b, _, _, err := incomingBytesN(p, data, tokens)
	return b, err
}

// incomingBytesN is incomingBytes that also reports how many path replacements
// the rewrite made and how many JSON files/lines the safety net left unchanged.
// The dry-run planner and the real restore both go through it.
func incomingBytesN(p string, data []byte, tokens []*Token) ([]byte, int, int, error) {
	b := data
	if b == nil {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, 0, 0, err
		}
		if fi.Size() > maxRewriteBytes {
			return nil, 0, 0, nil
		}
		if b, err = os.ReadFile(p); err != nil {
			return nil, 0, 0, err
		}
	}
	if !looksLikeTextBytes(b) {
		if data != nil {
			return b, 0, 0, nil
		}
		return nil, 0, 0, nil
	}
	out, n, kept := rewriteForFile(b, p, tokens)
	return out, n, kept, nil
}

// mergeTreeRewrite copies a staged tree into the live location, rewriting paths
// inside text files. The rules are enforced at EVERY depth: an archive written
// by an older Migrator can contain credential material nested deep in the tree,
// and a top-level-only filter would happily restore it. The walk always starts
// at the root it is given, so depth-1 rules mean "directly under that root".
// It returns how many JSON files/lines were left un-rewritten by the safety net.
func mergeTreeRewrite(staged, live string, tokens []*Token, r *Rules) int {
	fi, err := os.Stat(staged)
	if err != nil {
		return 0
	}
	kept := 0
	if !fi.IsDir() {
		name := filepath.Base(staged)
		if r.SkipFile(name, name) {
			return 0
		}
		if b, _, k, err := incomingBytesN(staged, nil, tokens); err == nil && b != nil {
			writeFileBytes(live, b)
			kept += k
		} else if err == nil {
			copyFile(staged, live)
		}
		return kept
	}
	forEachMergeWrite(staged, live, r, func(p, out string, data []byte) {
		b, _, k, err := incomingBytesN(p, data, tokens)
		if err != nil {
			return
		}
		kept += k
		if b != nil {
			writeFileBytes(out, b)
		} else {
			copyFile(p, out)
		}
	})
	return kept
}

// forEachMergeWrite enumerates exactly the (staged file -> live file) writes a
// merge of staged into live performs. mergeTreeRewrite and the pre-restore
// safety copy both use it, so the safety copy covers every file merge touches.
func forEachMergeWrite(staged, live string, r *Rules, fn func(p, out string, data []byte)) {
	forEachKept(staged, r, func(p, rel string, data []byte) {
		fn(p, filepath.Join(live, rel), data)
	})
}

// nowStamp is a variable so the selftest can pin it and stage a collision.
var nowStamp = func() string { return time.Now().Format("20060102-150405") }

// fsRename is os.Rename, as a variable so the selftest can make a rename fail.
var fsRename = os.Rename

// backupName is the user-facing zip name: ClaudeBackup_YY-MM-DD_HH-MM-SS
func backupName() string { return "ClaudeBackup_" + time.Now().Format("06-01-02_15-04-05") }

func safeName(s string) string {
	re := regexp.MustCompile("[^A-Za-z0-9._-]+")
	r := strings.Trim(re.ReplaceAllString(s, "_"), "_")
	if r == "" {
		return "item"
	}
	return r
}

func readJSON(p string) map[string]interface{} {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var m map[string]interface{}
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

func writeJSON(p string, v interface{}) {
	os.MkdirAll(filepath.Dir(p), 0755)
	data, _ := json.MarshalIndent(v, "", "  ")
	os.WriteFile(p, data, 0644)
}

func isDir(p string) bool { fi, e := os.Stat(p); return e == nil && fi.IsDir() }

func isFile(p string) bool { fi, e := os.Stat(p); return e == nil && !fi.IsDir() }

func exists(p string) bool { _, e := os.Stat(p); return e == nil }

func osName() string { return runtime.GOOS }

func readRaw(p string) string { b, _ := os.ReadFile(p); return string(b) }

// backup moves a live root out of the way before a replace-mode restore. It
// returns the new location ("" when there was nothing to move) and an error
// when the move failed -- the caller must then abort rather than restore over
// the live data.
func backup(p string, cb func(string)) (string, error) {
	if !exists(p) {
		return "", nil
	}
	b := strings.TrimRight(p, "/\\") + "__backup__" + nowStamp()
	if exists(b) {
		return "", fmt.Errorf("backup location %s already exists", b)
	}
	if err := fsRename(p, b); err != nil {
		return "", err
	}
	logln(cb, "  backup: %s -> %s", p, b)
	return b, nil
}

func zipAddFileBytes(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(filepath.ToSlash(name))
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func zipAddFile(zw *zip.Writer, name, src string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return zipAddFileBytes(zw, name, data)
}

var progN, progTot, progPct int

var progCb func(string)

func countTree(src string, r *Rules) int {
	if !isDir(src) {
		return 0
	}
	n := 0
	forEachKept(src, r, func(p, rel string, data []byte) { n++ })
	return n
}

func dirSizeExcluding(src string, r *Rules) int64 {
	if !isDir(src) {
		return 0
	}
	var t int64
	forEachKept(src, r, func(p, rel string, data []byte) {
		if data != nil {
			t += int64(len(data))
		} else if fi, e := os.Stat(p); e == nil {
			t += fi.Size()
		}
	})
	return t
}

func zipAddTree(zw *zip.Writer, src, prefix string, r *Rules) (int, int64) {
	files := 0
	var total int64
	forEachKept(src, r, func(p, rel string, data []byte) {
		name := prefix + "/" + filepath.ToSlash(rel)
		var err error
		if data != nil {
			err = zipAddFileBytes(zw, name, data)
		} else {
			err = zipAddFile(zw, name, p)
		}
		if err != nil {
			return
		}
		files++
		if progCb != nil && progTot > 0 {
			progN++
			if pc := progN * 95 / progTot; pc != progPct {
				progPct = pc
				progCb(fmt.Sprintf("@@P@@%d", pc))
			}
		}
		if data != nil {
			total += int64(len(data))
		} else if fi, e := os.Stat(p); e == nil {
			total += fi.Size()
		}
	})
	return files, total
}

func unzip(src, dst string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	cleanDst := filepath.Clean(dst)
	for _, f := range zr.File {
		target := filepath.Join(dst, filepath.FromSlash(f.Name))
		ct := filepath.Clean(target)
		if ct != cleanDst && !strings.HasPrefix(ct, cleanDst+string(os.PathSeparator)) {
			continue
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(target, 0755)
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0755)
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			return err
		}
		io.Copy(out, rc)
		out.Close()
		rc.Close()
		if progCb != nil && progTot > 0 {
			progN++
			if pc := progN * 60 / progTot; pc != progPct {
				progPct = pc
				progCb(fmt.Sprintf("@@P@@%d", pc))
			}
		}
	}
	return nil
}

func zipEntries(path string) map[string]bool {
	m := map[string]bool{}
	if zr, err := zip.OpenReader(path); err == nil {
		for _, f := range zr.File {
			m[f.Name] = true
		}
		zr.Close()
	}
	return m
}

func anyPrefix(m map[string]bool, pre string) bool {
	for k := range m {
		if strings.HasPrefix(k, pre) {
			return true
		}
	}
	return false
}

// zipContainsSecret reports whether any entry in the archive contains the given
// marker -- used by the selftest to prove credential material never ships.
func zipContainsSecret(path, marker string) bool {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.Contains(f.Name, marker) {
			return true
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
		rc.Close()
		if strings.Contains(string(b), marker) {
			return true
		}
	}
	return false
}

// zipWithExtra copies an archive and injects extra entries -- used by the
// selftest to simulate a package made by an OLDER Migrator that still contained
// credential material, and prove import refuses to restore it.
func zipWithExtra(src, dst string, extra map[string]string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		zipAddFileBytes(zw, f.Name, b)
	}
	for name, body := range extra {
		zipAddFileBytes(zw, name, []byte(body))
	}
	return zw.Close()
}

// zipEntryContains reports whether one named entry of an archive contains a
// marker -- used by the selftest to assert what a specific file did and did not
// carry, rather than only scanning the archive as a whole.
func zipEntryContains(path, entry, marker string) bool {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != entry {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return false
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 4<<20))
		rc.Close()
		return strings.Contains(string(b), marker)
	}
	return false
}
