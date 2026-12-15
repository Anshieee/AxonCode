#!/usr/bin/env bash
# Keep a required status on documentation PRs. A missing diff or unavailable
# API must cost extra work, never turn an unknown change into a passing skip.
set -euo pipefail

select_suite() {
    echo "suite=$1"
    exit 0
}

case "$GITHUB_EVENT_NAME" in
    workflow_dispatch) select_suite full ;;
    push)
        if [[ "$GITHUB_REF_NAME" != "$DEFAULT_BRANCH" ]]; then
            if count=$(gh api --method GET "repos/$GITHUB_REPOSITORY/pulls" \
                -f state=open -f "head=$GITHUB_REPOSITORY_OWNER:$GITHUB_REF_NAME" \
                -f per_page=1 --jq length) && [[ "$count" == 1 ]]; then
                select_suite pr
            fi
            if [[ "$BASE_SHA" =~ ^0+$ ]]; then
                BASE_SHA=$(git merge-base "origin/$DEFAULT_BRANCH" "$GITHUB_SHA") || select_suite full
            fi
        fi
        ;;
    pull_request) ;; # Compare the tested merge commit against the PR base.
    *) select_suite full ;;
esac

[[ -n "${BASE_SHA:-}" ]] || select_suite full
# Never exclude all Markdown: skill/skills/**/SKILL.md is embedded in the binary.
if git diff --quiet --no-renames "$BASE_SHA" "$GITHUB_SHA" -- . \
    ':(exclude,top,glob)README*.md' ':(exclude,top)CONTRIBUTING.md' \
    ':(exclude,top,glob)docs/**/*.md' ':(exclude,top,glob).github/ISSUE_TEMPLATE/**'; then
    select_suite docs
fi
select_suite full
