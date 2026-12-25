#!/usr/bin/env bash
# One table of CI results for a radgo commit, from both sides:
#   forgejo  radon/radgo on git.radon.win (.forgejo/workflows/): the quick
#            Linux gates on every push, -race on dispatch;
#   github   radioactivepb/radgo, the push mirror (.github/workflows/
#            ci-desktop.yml): Linux, macOS and Windows tests on every branch.
# Every real bug the GitHub side finds gets a Forgejo issue (Josh, Dec 20).
#
# Usage: scripts/ci-status.sh [-r repo] [commit]
#   -r     repository name on both sides (default radgo): radon/<repo> on
#          Forgejo, $RADON_GH_OWNER/<repo> on GitHub
#   commit any revision this checkout knows (default: HEAD)
# Needs: RADON_GIT_TOKEN (Forgejo, read) and curl, jq, awk. GitHub is read
# with RADON_GH_TOKEN (fine-grained, Actions+Contents read on the mirror)
# when set, else with the gh CLI when it is signed in; with neither, the
# table shows Forgejo only and says so. RADON_GH_OWNER is the mirror's
# GitHub owner (default radioactivepb). Tokens are passed to curl on stdin,
# never on the command line, and never printed.
#
# GitHub is searched by the commit's own hash and, in the newest 100 runs,
# by the "Mirrored-from:" line of the cleaned mirror (its hashes differ).
# Only the mirror's own runs count: pull request runs and runs whose head is
# another repository are ignored.
#
# The mirror syncs a few seconds to minutes after a Forgejo push, so right
# after a push the GitHub side may show no runs yet.
#
# Prints one row per job, then the failed tests of each failed GitHub job
# (the FAILED-TEST lines its summary step writes to the job log). Exit
# status: 0 all green, 1 something failed, 2 something still running or
# missing. A run with no jobs listed, or not finished while its listed jobs
# are, gets a row of its own. All green needs a Forgejo "ci" run and a GitHub
# "ci-desktop" run (with -r another repository: a run of any workflow on each
# side), so a commit that CI skipped is 2: a docs-only change, or a branch
# Forgejo's ci.yml does not run on and that has no pull request.
set -euo pipefail

repo=radgo
if [ "${1:-}" = -r ]; then repo=$2; shift 2; fi
rev=${1:-HEAD}
sha=$(git rev-parse --verify -q "$rev^{commit}" || echo "$rev")
RADON_GH_OWNER=${RADON_GH_OWNER:-radioactivepb}
: "${RADON_GIT_TOKEN:?set RADON_GIT_TOKEN}"
RADON_GH_TOKEN=${RADON_GH_TOKEN:-}

# -H @- reads the header from stdin, so the token is not in the process list.
fj() { curl -fsS -H @- "https://git.radon.win/api/v1/repos/radon/$repo/$1" <<<"Authorization: token $RADON_GIT_TOKEN"; }
gh_via=
if [ -n "$RADON_GH_TOKEN" ]; then
	gh_via=token
	gh_() { curl -fsSL -H @- -H "Accept: application/vnd.github+json" "https://api.github.com/repos/$RADON_GH_OWNER/$repo/$1" <<<"Authorization: Bearer $RADON_GH_TOKEN"; }
elif command -v gh >/dev/null && gh auth status >/dev/null 2>&1; then
	gh_via=gh
	gh_() { gh api "repos/$RADON_GH_OWNER/$repo/$1"; }
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
rows=()   # "source<TAB>workflow/job<TAB>status<TAB>url"

# run_row source workflow state url jobs-listed jobs-not-green: adds a row for
# the run itself when its jobs do not tell its state (held for approval, or
# matrix jobs not created yet).
run_row() {
	if [ "$5" -eq 0 ] || { [ "$6" -eq 0 ] && [ "$3" != success ] && [ "$3" != skipped ]; }; then
		rows+=("$1	$2 (run)	$3	$4")
	fi
}

# Forgejo: the runs API has no commit filter, so scan the recent runs.
for page in 1 2 3; do
	fj "actions/runs?limit=50&page=$page" | jq -c --arg s "$sha" '.workflow_runs[] | select(.commit_sha==$s)'
done | jq -s -c 'unique_by(.id)[]' > "$tmp/fj-runs"
while read -r run; do
	id=$(jq -r .id <<<"$run")
	wf=$(jq -r '.workflow_id | sub("\\.ya?ml$";"")' <<<"$run")
	listed=0 not_green=0
	while IFS=$'\t' read -r name status url; do
		rows+=("forgejo	$wf/$name	$status	$url")
		listed=$((listed + 1))
		[[ $status == success || $status == skipped ]] || not_green=$((not_green + 1))
	done < <(fj "actions/runs/$id/jobs" | jq -r '.[] | [.name, .status, .html_url] | @tsv')
	run_row forgejo "$wf" "$(jq -r '.status // "unknown"' <<<"$run")" \
		"$(jq -r '.html_url // "-"' <<<"$run")" "$listed" "$not_green"
done < "$tmp/fj-runs"

# GitHub: runs of this commit, newest first; keep the newest per workflow.
# Anyone can open a pull request on the public mirror, and its run can name
# any commit in its message and its own workflow and job names, so only push,
# schedule and dispatch runs of the mirror itself count.
gh_read=
if [ -z "$gh_via" ]; then
	echo "GitHub not read: set RADON_GH_TOKEN or sign in with gh" >&2
	rows+=("github	(not read: no RADON_GH_TOKEN and gh not signed in)	missing	-")
	: > "$tmp/gh-runs"
elif gh_ "actions/runs?head_sha=$sha&per_page=100" > "$tmp/gh-exact" &&
	gh_ "actions/runs?per_page=100" > "$tmp/gh-recent"; then
	# The cleaned mirror has its own hashes; scripts/mirror-github.sh ends
	# each commit message with the Forgejo commit it came from.
	jq -s --arg s "$sha" '{workflow_runs: (.[0].workflow_runs + [.[1].workflow_runs[]
		| select((.head_commit.message // "") | contains("Mirrored-from: " + $s))] | unique_by(.id))}' \
		"$tmp/gh-exact" "$tmp/gh-recent" > "$tmp/gh-list"
	jq -c --arg full "$RADON_GH_OWNER/$repo" '[.workflow_runs[]
		| select(.event != "pull_request"
			and ((.head_repository.full_name // "") | ascii_downcase) == ($full | ascii_downcase))]
		| sort_by(.run_number) | reverse | unique_by(.name)[]' "$tmp/gh-list" > "$tmp/gh-runs"
	gh_read=1
else
	rows+=("github	(mirror $RADON_GH_OWNER/$repo not reachable: token or repository missing)	missing	-")
	: > "$tmp/gh-runs"
fi
failed_jobs=()
while read -r run; do
	id=$(jq -r .id <<<"$run")
	wf=$(jq -r .name <<<"$run")
	listed=0 not_green=0
	while IFS=$'\t' read -r jid name status conclusion url; do
		st=$conclusion; [ "$status" = completed ] || st=$status
		rows+=("github	$wf/$name	$st	$url")
		listed=$((listed + 1))
		[[ $st == success || $st == skipped ]] || not_green=$((not_green + 1))
		[ "$st" = failure ] && failed_jobs+=("$jid	$name")
	done < <(gh_ "actions/runs/$id/jobs?per_page=100" | jq -r '.jobs[] | [.id, .name, .status, (.conclusion // ""), .html_url] | @tsv')
	run_row github "$wf" "$(jq -r 'if .status == "completed" then .conclusion // "unknown" else .status // "unknown" end' <<<"$run")" \
		"$(jq -r '.html_url // "-"' <<<"$run")" "$listed" "$not_green"
done < "$tmp/gh-runs"

printf 'CI for %s %s\n\n' "$repo" "${sha:0:12}"
if [ ${#rows[@]} -eq 0 ]; then echo "no runs found on Forgejo or GitHub (mirror not synced yet, or a docs-only change)"; exit 2; fi

# The workflows that test radgo: without a run of each, nothing says the
# commit passed. Other repositories (-r) name theirs differently.
fj_want= gh_want=
if [ "$repo" = radgo ]; then fj_want=ci gh_want=ci-desktop; fi
absent=
if ! jq -es --arg w "$fj_want" 'any(.[]; $w == "" or (.workflow_id | sub("\\.ya?ml$";"")) == $w)' "$tmp/fj-runs" >/dev/null; then
	rows+=("forgejo	${fj_want:-any workflow} (no run)	missing	-")
	absent=1
fi
# An unread GitHub already has its "missing" row.
if [ -n "$gh_read" ] && ! jq -es --arg w "$gh_want" 'any(.[]; $w == "" or .name == $w)' "$tmp/gh-runs" >/dev/null; then
	rows+=("github	${gh_want:-any workflow} (no run)	missing	-")
	absent=1
fi
printf '%s\n' "${rows[@]}" | sort | awk -F'\t' '{printf "%-8s %-34s %-11s %s\n", $1, $2, $3, $4}'
if [ -n "$absent" ]; then
	printf '\nno run: mirror not synced yet, a docs-only change, or a branch CI does not run on\n'
fi

# Failed tests of each failed GitHub job, from the FAILED-TEST lines in its log.
for fjob in "${failed_jobs[@]+"${failed_jobs[@]}"}"; do
	IFS=$'\t' read -r jid name <<<"$fjob"
	printf '\n== %s failed tests\n' "$name"
	gh_ "actions/jobs/$jid/logs" > "$tmp/log" || { echo "(job log not readable)"; continue; }
	if ! grep -qE 'FAILED-TEST git\.radon\.win/' "$tmp/log"; then echo "(no FAILED-TEST lines: the build or setup failed; see the job log)"; continue; fi
	grep -oE 'FAILED-TEST git\.radon\.win/[^ ]+ [^ ]+' "$tmp/log" | tr -d '\r' | sed 's/^FAILED-TEST /  /' | sort -u | head -n 60
done

statuses=$(printf '%s\n' "${rows[@]}" | cut -f3)
if grep -qxE 'failure|cancelled|timed_out|startup_failure' <<<"$statuses"; then exit 1; fi
if grep -qvxE 'success|skipped' <<<"$statuses"; then exit 2; fi
exit 0
