# Changelog

## 3.32.0 (unreleased)

**Fixed**
- **Windows: current Cowork data could be missed.** Claude Desktop now keeps its
  data in `%LOCALAPPDATA%\Claude-Data` (announced in its Nov 10, 2026 release
  notes). The Migrator only looked in `%APPDATA%\Claude` and the MSIX redirect,
  so an export on a moved PC could read the old copy or nothing. It now checks
  `Claude-Data`, any data subfolder inside it, the classic folder and the MSIX
  redirect, and picks the one written to most recently -- the app moves by
  copying and can switch back, so "exists" is not "live". A folder that holds
  only the `.user-data-left.*` marker is ignored. Not yet confirmed on a real
  Windows PC.

## 3.31.0
Audited against Claude Desktop's current storage layout (July 2026).

**Security**
- **Credentials could end up inside a backup, and could be restored from one.**
  Claude writes live credential material into its data folder for helper
  processes: `host-creds-*.json` (the resolved inference bearer token / API key
  plus endpoint) and `ccd-session-secrets/` (Google Cloud ADC / AWS configuration
  for Code sessions). These were being swept into the export archive. They are now
  excluded from export **and refused on import at every depth, in both merge and
  replace mode** -- so an archive written by an older version cannot reintroduce
  them onto a new machine.
- **Claude Code's `~/.claude.json` no longer carries sign-in fields** into the
  archive (`primaryApiKey`, `oauthAccount` and friends are dropped; projects and
  MCP server config still travel). If the file cannot be parsed it is left out of
  the backup with a warning rather than shipped blind -- a credential control that
  fails open is worse than none.
- **The same fix closed an older hole.** Import previously filtered only the
  *top level* of a package, so `.audit-key`, `ant-did`, `.credentials.json` and
  browser pairing files (`ChromeNativeHost/`, `buddy-tokens.json`) nested deeper in
  the tree were restored anyway -- including onto the "connector isolation"
  guarantee added in 3.29. Exclusions are now enforced at every level of every
  restore path (Cowork, Claude Code and user files, merge and replace).

**Fixed**
- **Artifacts and scheduled tasks were missed on current installs.** Claude moved
  its user-files folder from `~/Documents/Claude` to `~/Claude`. The Migrator only
  found it through the `coworkUserFilesPath` setting; it now falls back to
  `~/Claude`, then `~/Documents/Claude`, and only for the machine's own install
  (exporting some other Claude folder no longer pulls in the local home's files).
- **User files now land where the destination will look for them.** The location
  is decided by the destination machine -- its own `coworkUserFilesPath`, then an
  existing `~/Claude`, then an existing `~/Documents/Claude` -- instead of
  translating the source path verbatim. A backup from a legacy machine used to
  restore into `~/Documents/Claude` on a current machine, where Claude never looks.
- **The core size shown in the scan was understated**: it never counted the
  user-files folder, which the core backup includes.
- **Connected folders inside the user-files root are no longer copied twice.**
  Claude now defaults new project folders to `~/Claude/Projects`, which the core
  backup already captures, so ticking "back up connected folders" duplicated them.
- **Excluded the downloaded `claude-code` runtime** -- an architecture-specific
  binary the app re-fetches. It bloated the archive and, cross-OS, restored a
  macOS binary onto Windows or the reverse. Excluded at the top level only, so a
  *plugin* named `claude-code` still travels.

**Guarded**
- Plugins (`cowork_plugins/`), Cowork memory (`memory/CLAUDE.md` global
  instructions and `memory/memory/*.md` notes) and `cowork_account_settings.json`
  now have explicit export **and** restore assertions, so a future exclusion rule
  cannot silently drop them.
- Scan warns when the space registry (`spaces.json`) is missing, when the
  user-files folder cannot be located, and when it reads as empty -- the failure
  modes that otherwise produce a quietly incomplete backup.
- Export screen and README now state that remote (cloud) Cowork sessions follow
  your Claude account across devices, so what this tool covers is unambiguous.

**Scope note**
- The credential rules cover *Claude's own sign-in material*. MCP server config
  (including API keys placed in a server's `env`) and the contents of data folders
  you choose to back up are archived as they are. The README now says this plainly
  instead of implying a blanket guarantee.

**Tests**
- 43 -> 79 checks, including a poisoned-archive test (an archive carrying nested
  credential material, with a positive control so it cannot pass vacuously),
  unit tests for the user-files location rules, and restore-side coverage for the
  plugin/runtime name collision. Each high-severity fix was mutation-tested: the
  guarding check was confirmed to fail when the fix is reverted.

## 3.29.3
- Corrected The Finessed Hub link (finessedhub.com).

## 3.29.2
- Added a "Report a bug" link in the app header and GitHub issue forms (bug report / feature request), so polishing is one click away.

## 3.29.1
- Fixed cross-OS import of connected folders that live outside your home folder: they are now placed under `<home>/ClaudeData/<name>` on the new machine (their original path doesn't exist there) and all project references are rewritten to match. Caught by the first public CI run.

## 3.29.0
- **Connector isolation (fixes cross-machine mixing):** browser/connector pairings (`ChromeNativeHost`, `buddy-tokens.json`) are machine-bound and are now excluded from export and never restored on import -- previously the new machine could keep driving the OLD computer's Chrome through stale pairings. The export records a `connectors.json` list instead, and after import (and in Preview) a popup shows exactly which connectors to reconnect on the new machine.
- Backup zips now have a human name: `ClaudeBackup_YY-MM-DD_HH-MM-SS.zip` (was `ClaudeMigration_<hostname>_<stamp>.zip`).
- Export screen now explains that claude.ai chats and **Claude Design** projects live in your Claude account (cloud) and don't need a local backup, and that connectors reset on import.
- Added `.github/FUNDING.yml` and a Support section in the README.
- Windows exe now embeds version metadata, an application manifest, and the mascot icon (`go-winres` .syso, build-time only) -- reduces antivirus false-positive heuristics and shows proper file properties.
- Added `PRIVACY.md` (local-only: no network, no telemetry; honest GDPR/HIPAA/SOC 2 positioning) and `SECURITY.md` (vulnerability reporting).

## 3.28.0
- **Fixed the macOS "zombie app"**: closing the browser tab used to leave a dead app icon that only Force Quit could remove. The app no longer shows a Dock icon at all (the browser tab is the UI), and the process now exits by itself ~15 seconds after the last tab closes (never during a running export/import). Same auto-exit on Windows.
- New **Quit button** in the header for an immediate, clean shutdown.
- The mascot is now the real app icon (`.icns` in the Mac bundle) and the browser-tab favicon.

## 3.27.0
- **Import now proves itself**: it ends with a verification report — how many conversations will actually resume (re-resolved exactly the way Claude looks them up) and how many connected folders exist on this machine.
- **New "Preview (dry run)" button** on Import: shows exactly what would be restored, merged, and skipped — without writing a single file.
- **Storage-format canary**: Scan and Export now warn if Claude's on-disk layout doesn't match what this version understands (e.g. after a Claude app update), instead of silently producing a questionable backup.
- Source split into focused files (`tokens.go`, `export.go`, `import.go`, `scan.go`, `server.go`, ...) — no behavior change, verified by the full self-test suite.
- Added `docs/RELEASING.md` (build, Windows signing, macOS notarization).

## 3.26.0
- **Fix: imported conversations couldn't be continued** ("No conversation found with session ID ...") and retrying wiped their history. Claude finds each conversation's transcript in a `projects/` folder whose *name* encodes a file path from the old machine; import now renames those path-encoded folders (Cowork sessions and Claude Code) to match the new machine and rewrites the encoded form inside files. Re-running Import over the same package repairs an already-affected machine.
- Export/Import progress bars now show a numeric percentage plus an honest finishing phase ("Verifying archive...", "Restoring files + rewriting paths...") instead of lingering at a full bar.

## 3.25.0
- Housekeeping for the public release: `gofmt`-clean source, no behavior changes.
- Optimized the embedded artwork (lossless, ~40 KB smaller binary).
- README: added a screenshot of the app.

## 3.24.0
- Fix: Code-tab sessions (`claude-code-sessions`) now restore on import. The merge import restores all Cowork data except login/volatile state (an earlier allowlist dropped it).
- Import now shows a live progress bar, matching export.

## 3.22.0 — Initial public release
- Export / Import a full Claude Desktop (Cowork) + Claude Code setup, **Windows ⇄ Mac**.
- Single self-contained binary per OS; embedded local web UI (no runtime, no install).
- **Scan-first** flow (read-only) with live total size and a progress bar during export.
- Connected-folder backup: **all** folders or **pick per project**.
- Merge-safe import with cross-OS path rewriting; never disturbs login or Projects.
- Excludes host-locked / bloat (vm_bundles, credentials, caches, node_modules).
- Projects are labelled by their connected folder name.
- 8-bit walking mascot; sticky header; version shown under the title.
