const fs = require('fs');
const path = require('path');

// Check if we're in a git repository by looking for .git in parent directory
const parentDir = path.join('..', '.git');
const gitHooksDir = path.join('..', '.git', 'hooks');

if (!fs.existsSync(parentDir)) {
    console.log('⚠️  Git repository not found in parent directory.');
    process.exit(0);
}

// Ensure hooks directory exists
if (!fs.existsSync(gitHooksDir)) {
    fs.mkdirSync(gitHooksDir, { recursive: true });
}

// Create pre-push hook (POSIX sh; Git for Windows runs it with its bundled sh).
// The version is bumped only when the commits being pushed change something under
// gate-app/ — a push that only touches gate-remote/ or gate-client/ leaves it alone.
const prePushHook = `#!/bin/sh
# Auto-increment the gate-app version on push, only when gate-app/ changed.
# Git feeds one line per ref being pushed: <local ref> <local sha> <remote ref> <remote sha>
zero=0000000000000000000000000000000000000000
changed=
while read local_ref local_sha remote_ref remote_sha; do
    [ "$local_sha" = "$zero" ] && continue   # deleting a remote branch
    if [ "$remote_sha" = "$zero" ]; then
        # New branch: compare against where it forked from main.
        base=$(git merge-base "$local_sha" origin/main 2>/dev/null)
    else
        base=$remote_sha
    fi
    # If the base is unknown locally, err on the side of bumping.
    if [ -z "$base" ] || ! git cat-file -e "$base^{commit}" 2>/dev/null; then
        changed=1
    elif [ -n "$(git diff --name-only "$base" "$local_sha" -- gate-app/)" ]; then
        changed=1
    fi
done
if [ -z "$changed" ]; then
    echo "ℹ️  No gate-app changes in this push; skipping version bump"
    exit 0
fi
echo "🔄 Auto-incrementing version..."
cd gate-app
npm run version:patch
git add package.json app.json
git commit --amend --no-edit --no-verify
echo "✅ Version updated and committed"
`;

const prePushPath = path.join(gitHooksDir, 'pre-push');
fs.writeFileSync(prePushPath, prePushHook);

// Make the hook executable (important for Unix-like systems)
try {
    fs.chmodSync(prePushPath, '755');
} catch (error) {
    // chmod might not work on Windows, but that's okay
}

console.log('✅ Git pre-push hook installed successfully in parent directory!');
console.log('🚀 Now when you push from gate-project, the version will auto-increment');
console.log('');
console.log('Manual version commands (run from gate-app directory):');
console.log('  npm run version:patch  - 1.0.3 → 1.0.4');
console.log('  npm run version:minor  - 1.0.3 → 1.1.0');
console.log('  npm run version:major  - 1.0.3 → 2.0.0');