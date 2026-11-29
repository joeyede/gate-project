// Installs the git pre-commit hook that bumps the gate-app version (runs on `npm install`).
//
// The hook runs before each commit is created: if the commit stages changes under gate-app/
// (other than package.json / app.json themselves), it bumps the patch version and stages
// package.json + app.json so the bump is part of that same commit. Commits that only touch
// gate-remote/ or gate-client/ are left alone; merges, rebases, cherry-picks and reverts
// are skipped.
//
// It replaces an older pre-push hook that amended HEAD during `git push`, which was
// unreliable (git has already chosen the commit to push; it amended whatever branch was
// checked out; it folded in staged changes; it ran for tag pushes). That hook is removed
// here, but only if it is recognisably ours.
const fs = require('fs');
const path = require('path');
const { execFileSync } = require('child_process');

const MARKER = 'gate-app-version-hook (installed by gate-app/scripts/setup-hooks.js)';

// Resolve the hooks directory via git (handles worktrees and core.hooksPath); fall back to
// the repo layout (gate-app/ is a direct child of the repo root).
function hooksDir() {
    try {
        const out = execFileSync('git', ['rev-parse', '--git-path', 'hooks'], {
            cwd: __dirname,
            encoding: 'utf8',
            stdio: ['ignore', 'pipe', 'ignore'],
        }).trim();
        if (out) return path.resolve(__dirname, out);
    } catch (e) {
        // not a git checkout, or git not installed
    }
    const fallback = path.join(__dirname, '..', '..', '.git');
    return fs.existsSync(fallback) ? path.join(fallback, 'hooks') : null;
}

// POSIX sh; Git for Windows runs it with its bundled sh. Git runs hooks from the top of the
// working tree, but nothing here depends on that.
const preCommitHook = `#!/bin/sh
# ${MARKER}
# Bumps the gate-app patch version when this commit stages changes under gate-app/
# (other than package.json / app.json), and stages the bump into the same commit.
# Skip once with: git commit --no-verify

top=$(git rev-parse --show-toplevel 2>/dev/null) || exit 0
gitdir=$(git rev-parse --absolute-git-dir 2>/dev/null) || exit 0
cd "$top" || exit 0

# Not during merges, rebases, cherry-picks or reverts: those replay existing commits.
for f in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD rebase-merge rebase-apply sequencer; do
    [ -e "$gitdir/$f" ] && exit 0
done

[ -d gate-app ] || exit 0

changed=$(git diff --cached --name-only -- gate-app/ |
    grep -v -x -e gate-app/package.json -e gate-app/app.json)
[ -n "$changed" ] || exit 0

# \`git commit <paths>\` commits from a temporary index: files staged here would land in
# the commit but not in the real index, so the next commit would undo the bump. Skip.
case "\${GIT_INDEX_FILE:-}" in
*next-index-*)
    echo "NOTE: not bumping the gate-app version for a 'git commit <paths>' commit;" >&2
    echo "      the next commit that touches gate-app/ will bump it." >&2
    exit 0
    ;;
esac

# Already bumped in this commit (e.g. npm run version:minor)? Leave it.
if git cat-file -e HEAD:gate-app/package.json 2>/dev/null; then
    head_v=$(git show HEAD:gate-app/package.json | grep -m1 '"version"')
    staged_v=$(git show :gate-app/package.json 2>/dev/null | grep -m1 '"version"')
    if [ "$head_v" != "$staged_v" ]; then
        echo "gate-app version already changed in this commit; not bumping"
        exit 0
    fi
fi

# Staging the bumped files would also stage any unrelated edits to them.
if ! git diff --quiet -- gate-app/package.json gate-app/app.json; then
    echo "WARNING: gate-app/package.json or app.json has unstaged changes; NOT bumping the version." >&2
    echo "         Stage or stash them and commit again to get the bump." >&2
    exit 0
fi

echo "Bumping gate-app version (commit changes gate-app/)"
(cd gate-app && node scripts/bump-version.js patch) || {
    echo "gate-app version bump failed; commit aborted (use --no-verify to skip)" >&2
    exit 1
}
git add gate-app/package.json gate-app/app.json || exit 1
`;

const dir = hooksDir();
if (!dir) {
    console.log('⚠️  Git repository not found; hooks not installed.');
    process.exit(0);
}
fs.mkdirSync(dir, { recursive: true });

// Remove the old pre-push hook, only if it is one this script installed.
const prePushPath = path.join(dir, 'pre-push');
if (fs.existsSync(prePushPath)) {
    const old = fs.readFileSync(prePushPath, 'utf8');
    const ours =
        old.includes(MARKER) ||
        (old.includes('npm run version:patch') &&
            old.includes('git commit --amend --no-edit --no-verify') &&
            /Auto-increment (the gate-app )?version on push/.test(old));
    if (ours) {
        fs.unlinkSync(prePushPath);
        console.log('🧹 Removed the old version-bumping pre-push hook');
    } else {
        console.log('ℹ️  Leaving existing pre-push hook alone (not installed by this script)');
    }
}

const preCommitPath = path.join(dir, 'pre-commit');
if (fs.existsSync(preCommitPath) && !fs.readFileSync(preCommitPath, 'utf8').includes(MARKER)) {
    console.log(`⚠️  ${preCommitPath} exists and was not installed by this script; not overwriting.`);
    console.log('    Remove it and re-run `node scripts/setup-hooks.js` to install the version hook.');
    process.exit(0);
}
fs.writeFileSync(preCommitPath, preCommitHook);
try {
    fs.chmodSync(preCommitPath, 0o755);
} catch (error) {
    // chmod might not work on Windows, but that's okay
}

console.log('✅ Git pre-commit hook installed');
console.log('🚀 Commits that change gate-app/ now bump the gate-app patch version in the same commit');
console.log('');
console.log('Manual version commands (run from gate-app directory):');
console.log('  npm run version:patch  - 1.0.3 → 1.0.4');
console.log('  npm run version:minor  - 1.0.3 → 1.1.0');
console.log('  npm run version:major  - 1.0.3 → 2.0.0');
