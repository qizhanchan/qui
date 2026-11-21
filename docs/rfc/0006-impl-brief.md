# RFC 0006 implementation brief (shared by every implementation agent)

You are implementing one slice of RFC 0006 (rebuild htmlcss's CSS engine to spec, modeled on Blink).

**Read first:**

- `qui/docs/rfc/0006-css-engine-rebuild.zh.md`: the whole plan, the decisions in §8, and the phase you were given in §6.
- The merged audit report(s) named in your task: `qui/docs/audit/merged/NN-*.md`. Its section 2 is the gap table (IDs like H07, M12, G18, or row numbers), section 6 is the per-module redo order, and section 7 lists refuted findings that you must not "fix".

## Sources (local, pinned; read them, do not work from memory)

| Source | Location |
|---|---|
| CSSWG specs | `/opt/cpp_work/specs/csswg-drafts/<module>/Overview.bs` |
| HTML spec | `/opt/cpp_work/specs/whatwg-html/source` |
| Houdini specs | `/opt/cpp_work/specs/css-houdini-drafts/` |
| Chromium/Blink source | `/opt/cpp_work/chromium/src/third_party/blink/renderer/` |
| WPT tests | `/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/` |

## License rule (qui is MIT)

- **LGPL Blink files**: borrow design and behaviour only, never translate the code. Check the file header: "GNU Library General" or "GNU Lesser" means LGPL. Examples: `style_engine.cc`, `selector_checker.cc`, `css_selector.cc`, `layout_object.h`, `length.h`, `paint_layer.cc`, `hit_test_result.cc`.
- **BSD files** (header says "Chromium Authors ... BSD-style"): you may reference them, but write the code from the spec. Do not port them mechanically.
- In code comments, cite spec sections such as `css-cascade-5 §6.2`. A comment may also mention a Blink file as the model.

## Repos and git

- `qui` lives at `/opt/go_work/src/github.com/qizhanchan/qui`, a single Go module.
- `q-browser` lives at `/opt/go_work/src/github.com/qizhanchan/q-browser` and uses qui through go.work or a replace directive.
- If you were started in a git worktree, FIRST run `git merge --ff-only dev` (worktrees are created from `main`, which is far behind; all work is based on `dev`). Then work ONLY inside that worktree. Commit on its branch.
- **Never push. Never switch branches in the main checkout.**
- Commit in small, coherent commits. The message style is `htmlcss: …` or `docs: …`, a short body that names the gap IDs closed, and ends with the line:
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`
- Only touch the files your task owns. Other agents are working in parallel on other files. If you must touch a file outside your scope, keep the edit minimal and say so in your final report.

## Testing rules

- Before every commit run `go build ./... && go vet ./htmlcss && go test ./htmlcss`, plus the packages you touched. Everything must pass.
- **Never loosen** a tolerance and never add allowlist entries to hide a regression.
- The existing 131 layout goldens and the computed-style goldens must not regress.
- **Chrome differential harness:**
  - Fixtures are in `htmlcss/testdata/{layout,style,events}`.
  - To record goldens, run `node widgets/scripts/web/dom-layout.mjs <name>`; `dom-style.mjs` and `dom-events.mjs` work the same way. They use puppeteer-core and `/Applications/Google Chrome`.
  - In a worktree, `widgets/scripts/web/node_modules` is missing. Symlink it from the main checkout `/opt/go_work/src/github.com/qizhanchan/qui/widgets/scripts/web/node_modules` (it is gitignored) and never commit it.
  - Chrome may need to run outside the sandbox.
- Every behaviour fix needs a test. Prefer a Chrome-recorded golden fixture; otherwise use a Go unit test that cites the spec.
- Use binary names unique to you (`/tmp/qb-<yourtask>`) if you build executables, so `pkill` never hits another agent's process.

## Security policy (organisation rules, mandatory)

- Never read or touch `.env*` files, keys or credentials.
- Never install packages from unverified sources; use no new Go dependencies unless the task says so.

## Final message

At most 15 lines:

- the branch and commits (hash and title);
- the gap IDs closed;
- the test results, including new or changed WPT and golden counts;
- what is NOT done or not verified, and why.

Do not paste diffs.
