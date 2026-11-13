# Mutation record: v3.32 build pass 1

Every new behaviour in pass 1 (S1, S2, S3, B1, B2, P1, P2, L1) was mutation-tested: one change at a time was applied to a scratch copy of the source (never the repository tree). The copy was built and run with `selftest` and the unit tests (`go test -run 'Test[^S]'`), and we confirmed that the named check fails.

Result: **68 of 68 mutants killed, 0 survived.** Two mutants survived the first run and the tests were strengthened: B1-k (no check reached the planning-error path; added "a live file that cannot be compared") and B1-n (an occupied backup location was tested only as a non-empty folder, which the OS refuses anyway; added the case of a file over an existing backup file). Before the first run, three more checks were added specifically to kill mutants: the same-size differing file (B1-d), the config re-point-only safety copy (B1-f) and KeepIn never re-admitting a secret folder (L1-e).

| ID | Check name (the one that failed) | Mutant applied (file:function, what was changed) | Result |
|---|---|---|---|
| S1-a | S1 Desktop config.json / Preferences / Local State not exported | `layout.go:desktopTopOnly`: removed entry `"config.json": true` | KILLED |
| S1-b | S1 Desktop config.json / Preferences / Local State not exported | `layout.go:desktopTopOnly`: removed entry `"Preferences": true` | KILLED |
| S1-c | S1 Desktop config.json / Preferences / Local State not exported | `layout.go:desktopTopOnly`: removed entry `"Local State": true` | KILLED |
| S1-cs-Cookies | S1 Chromium Cookies / Trust Tokens / Network Persistent State not exported | `layout.go:browserCredentialStores`: removed entry `"Cookies"` | KILLED |
| S1-cs-Cookies-journal | S1 Chromium Cookies / Trust Tokens / Network Persistent State not exported | `layout.go:browserCredentialStores`: removed entry `"Cookies-journal"` | KILLED |
| S1-cs-Trust_Tokens | S1 Chromium Cookies / Trust Tokens / Network Persistent State not exported | `layout.go:browserCredentialStores`: removed entry `"Trust Tokens"` | KILLED |
| S1-cs-Trust_Tokens-journal | S1 Chromium Cookies / Trust Tokens / Network Persistent State not exported | `layout.go:browserCredentialStores`: removed entry `"Trust Tokens-journal"` | KILLED |
| S1-cs-Network_Persistent_State | S1 Chromium Cookies / Trust Tokens / Network Persistent State not exported | `layout.go:browserCredentialStores`: removed entry `"Network Persistent State"` | KILLED |
| S1-d | S1 link-key and remote pairing state not exported | `layout.go:secretGlobs`: removed entry `"link-key"` | KILLED |
| S1-e | S1 link-key and remote pairing state not exported | `layout.go:secretGlobs`: removed entry `"ssh-remote-server-state.json"` | KILLED |
| S1-f | S1 link-key and remote pairing state not exported | `layout.go:secretGlobs`: removed entry ` "remote-control-state.json"` | KILLED |
| S1-g | S1 Claude Code sessions/ (per-process keys) not exported | `layout.go:codeTopOnly`: removed entry `"sessions": true` | KILLED |
| S1-h | S1 Desktop config.json / Preferences / Local State not exported | `layout.go:Rules.SkipFile`: depth-1 rule dropped | KILLED |
| S1-i | S1 nested config.json / Preferences / Local State still travel | `layout.go:Rules.SkipFile`: depth-1 rule fires at any depth | KILLED |
| S1-j | S1 Code-only sessions rule does not fire in the Desktop root | `layout.go:topOnlyFor`: Code rules leak into Desktop root | KILLED |
| S1-k | S1 Desktop-only rules do not fire in the Claude Code root | `layout.go:topOnlyFor`: Desktop rules leak into Code root | KILLED |
| S1-l | S1 old-archive sign-in stores refused (merge) | `layout.go:importRules`: credential stores not refused | KILLED |
| S1-m | S1 old-archive sign-in stores refused (merge) | `layout.go:importRules`: depth-1 rules not applied | KILLED |
| S1-n | S1 user-files config.json / sessions / Cookies still travel | `layout.go:userFilesRules`: credential-store names applied to user files | KILLED |
| S1-o | S1 count + size passes agree with the archive (Desktop root) | `fsutil.go:dirSizeExcluding`: ignores scrubbed size | KILLED |
| S1-p | S1 count + size passes agree with the archive (Desktop root) | `fsutil.go:countTree`: walks without rules | KILLED |
| S2-a | S2 nested .claude.json travels scrubbed (account, userID, machineID gone; config kept) | `export.go:credentialJSONKeys`: machineID removed | KILLED |
| S2-b | S2 nested .claude.json travels scrubbed (account, userID, machineID gone; config kept) | `fsutil.go:forEachKept`: nested .claude.json not scrubbed | KILLED |
| S2-c | S2 a .claude.json with nothing to drop still travels intact | `export.go:scrubClaudeJSONBytes`: nil-bytes bug restored | KILLED |
| S2-d | S2 .claude.json backup / tmp copies not exported | `layout.go:secretGlobs`: .claude.json.* removed | KILLED |
| S2-e | S2 an unparseable nested .claude.json is withheld, with a warning | `fsutil.go:forEachKept`: unparseable copy shipped raw | KILLED |
| S2-f | S2 top-level ~/.claude.json carries no old-archive sign-in field (replace) | `import.go:importPkg`: replace restores top-level .claude.json unscrubbed | KILLED |
| S2-g | S2 old-archive nested .claude.json restored scrubbed (merge) | `layout.go:importRules`: no scrub on import | KILLED |
| S3-a | S3 a skill under an excluded folder is not backed up | `export.go:findSkills`: walk ignores exclusions | KILLED |
| S3-b | S3 skill copy leaves out secrets and excluded dirs | `export.go:export`: skill copy uses the light data filter | KILLED |
| L1-a | L1 GraphiteDawnCache and DawnGraphiteCache excluded | `layout.go:excludeDirs`: GraphiteDawnCache removed | KILLED |
| L1-b | L1 top-level fcache FILE excluded, a nested fcache file kept | `layout.go:desktopTopOnly`: fcache file removed | KILLED |
| L1-c | L1 Claude Extensions keeps its node_modules | `layout.go:exportRules`: KeepIn not set | KILLED |
| L1-d | L1 node_modules still excluded everywhere else | `layout.go:Rules.SkipDir`: KeepIn ignores the top-level folder | KILLED |
| L1-e | TestKeepInNeverReadmitsSecrets | `layout.go:Rules.SkipDir`: KeepIn may re-admit a secret dir | KILLED |
| B1-a | B1 merge succeeds and reports where the safety copy went | `import.go:importPkg`: no safety copy made | KILLED |
| B1-b | B1 safety copy cannot be made -> import reports failure | `import.go:importPkg`: safety-copy failure ignored | KILLED |
| B1-c | B1 merge: a file identical to the incoming bytes is not copied | `import.go:overwritesWithDifferent`: always differs | KILLED |
| B1-d | B1 merge: a same-size file with different bytes is copied | `import.go:overwritesWithDifferent`: size-only compare | KILLED |
| B1-e | B1 merge: a file the import refuses is neither copied nor touched | `import.go:importPkg`: planning ignores refusal rules | KILLED |
| B1-f | B1 merge: the user-files re-point alone triggers a safety copy of the config | `import.go:importPkg`: config re-point not planned | KILLED |
| B1-g | B1 merge: ~/.claude.json and claude_desktop_config.json originals copied | `import.go:importPkg`: ~/.claude.json not planned | KILLED |
| B1-h | B1 merge: Claude Code root and user-files originals copied | `import.go:importPkg`: Claude Code root not planned | KILLED |
| B1-i | B1 merge: Claude Code root and user-files originals copied | `import.go:importPkg`: user files not planned | KILLED |
| B1-j | B1 unreadable live file -> import aborts, nothing restored | `import.go:makeSafetyCopies`: copy error ignored | KILLED |
| B1-k | B1 a live file that cannot be compared -> import aborts, nothing restored | `import.go:importPkg`: planning error ignored | KILLED |
| B1-l | B1 safety copy cannot be made -> import reports failure | `import.go:importPkg`: failure not returned | KILLED |
| B1-m | B1 replace: a failed rename aborts the import | `fsutil.go:backup`: rename error ignored | KILLED |
| B1-n | TestBackupReportsFailure | `fsutil.go:backup`: occupied backup location not reported | KILLED |
| B1-o | B1 replace: backup location taken -> import reports failure | `import.go:importPkg`: backup error ignored by caller | KILLED |
| B1-p | B1 replace: a later move fails -> earlier moves are put back | `import.go:importPkg`: no rollback of earlier moves | KILLED |
| B1-q | B1 safety folder is private (0700) | `import.go:makeSafetyCopies`: folder not private | KILLED |
| B2-a | B2 unparseable live .claude.json left byte-identical (warned, import still completes) | `import.go:mergedClaudeJSON`: unparseable live treated as {} | KILLED |
| B2-b | B2 unparseable staged .claude.json leaves the live one byte-identical | `import.go:mergedClaudeJSON`: unparseable staged ignored | KILLED |
| B2-c | B2 a missing live .claude.json is created from the archive's projects | `import.go:mergedClaudeJSON`: missing live treated as an error | KILLED |
| P1-a | P1 text: a longer user name is not rewritten | `tokens.go:Token.subCount`: boundary check dropped | KILLED |
| P1-b | P1 text: a longer user name is not rewritten | `tokens.go:restText`: rest need not start with a separator | KILLED |
| P1-c | P1 JSON-escaped: Bobby untouched, Bob rewritten | `tokens.go:restJSON`: rest need not start with a separator | KILLED |
| P1-d | P1 munged form: only on a munged-name boundary | `tokens.go:replaceMunged`: no boundary | KILLED |
| P1-e | P1 munged form: only on a munged-name boundary | `tokens.go:mungedBoundary`: left boundary dropped | KILLED |
| P1-f | P1 munged form: only on a munged-name boundary | `tokens.go:mungedBoundary`: right boundary dropped | KILLED |
| P1-g | P1 project-dir rename: Bobby kept, Bob renamed | `tokens.go:mungedPrefixMatch`: raw prefix | KILLED |
| P1-h | TestTokenSegmentBoundaries | `tokens.go:segmentContinues`: dot always ends a segment | KILLED |
| P1-i | TestNonASCIIUserName | `tokens.go:segmentContinues`: only alnum continues a name | KILLED |
| P2-a | P2 Git-Bash /c/Users/Bob rewritten (any drive-letter case, text + JSON) | `tokens.go:tokenForms`: Git-Bash form removed | KILLED |
| P2-b | P2 UNC -> posix leaves no stray backslashes | `tokens.go:tokenForms`: UNC forms without the leading \\ | KILLED |
| P2-c | P2 UNC -> UNC and posix -> UNC render a UNC path | `tokens.go:renderPath`: UNC rendered without its leading \\ | KILLED |
| P2-d | P2 UNC -> posix leaves no stray backslashes | `tokens.go:segSplit`: UNC not recognised | KILLED |
