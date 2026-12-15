#!/usr/bin/env bash
# Exercise real Git diffs with no network and no changes to the checkout.
set -euo pipefail
plan="$PWD/scripts/ci-scope.sh"
repo=$(mktemp -d)
trap 'rm -rf -- "$repo"' EXIT
git init -q -b main "$repo"
cd "$repo"
git config user.name "CI fixture"
git config user.email "ci@example.invalid"
git config commit.gpgSign false
git config core.autocrlf false
export DEFAULT_BRANCH=main GITHUB_REF_NAME=main GITHUB_EVENT_NAME=push
export GITHUB_REPOSITORY=owner/project GITHUB_REPOSITORY_OWNER=owner
export BASE_SHA GITHUB_SHA
gh() {
    [[ "$*" == *"head=owner:feat/example"* ]] || return 1
    [[ "$OPEN" != error ]] || return 1
    echo "$OPEN"
}
export -f gh

expect() {
    local actual
    actual=$(bash "$plan")
    if [[ "$actual" != "suite=$1" ]]; then
        echo "Expected $1, got $actual ($GITHUB_EVENT_NAME $GITHUB_REF_NAME)" >&2
        exit 1
    fi
}

echo 'package main' > main.go
git add main.go
git commit -qm base
BASE_SHA=$(git rev-parse HEAD)
git update-ref refs/remotes/origin/main "$BASE_SHA"

echo docs > README.md
git add README.md
git commit -qm docs
GITHUB_SHA=$(git rev-parse HEAD)
expect docs
GITHUB_EVENT_NAME=pull_request expect docs
GITHUB_EVENT_NAME=workflow_dispatch expect full
BASE_SHA=0000000000000000000000000000000000000000 GITHUB_REF_NAME=feat/example OPEN=0 expect docs

mkdir -p skill/skills/example
echo embedded > skill/skills/example/SKILL.md
git add skill
git commit -qm embedded
GITHUB_SHA=$(git rev-parse HEAD)
expect full
GITHUB_EVENT_NAME=pull_request expect full
GITHUB_REF_NAME=feat/example OPEN=1 expect pr
GITHUB_REF_NAME=feat/example OPEN=0 expect full
GITHUB_REF_NAME=feat/example OPEN=error expect full

# Renaming code to a documentation path still removes a compiled file.
BASE_SHA=$GITHUB_SHA
git mv main.go README.en.md
git commit -qm rename
GITHUB_SHA=$(git rev-parse HEAD)
expect full
