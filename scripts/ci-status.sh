#!/usr/bin/env bash
# One table of CI results for a commit: Linux from Forgejo (git.radon.win),
# macOS and Windows from the GitHub push mirror (.github/workflows/ci-desktop.yml).
#
# Usage: scripts/ci-status.sh [-r radlib-go|radui-go] [commit]
#   -r     repository (default: from the origin remote)
#   commit any revision this checkout knows (default: HEAD)
# Needs: RADON_GIT_TOKEN (Forgejo, read), RADON_GH_TOKEN (GitHub fine-grained,
# Actions+Contents read on the mirrors), RADON_GH_OWNER (GitHub owner of the
# mirrors); curl, jq, unzip, awk.
#
# Prints one row per job, then the failed tests of each failed GitHub job
# (from its go test -json artifact). Exit status: 0 all green, 1 something
# failed, 2 something still running or missing.
set -euo pipefail

repo=$(basename "$(git remote get-url origin 2>/dev/null || git rev-parse --show-toplevel)" .git)
if [ "${1:-}" = -r ]; then repo=$2; shift 2; fi
rev=${1:-HEAD}
sha=$(git rev-parse "$rev^{commit}" 2>/dev/null || echo "$rev")
: "${RADON_GIT_TOKEN:?set RADON_GIT_TOKEN}" "${RADON_GH_TOKEN:?set RADON_GH_TOKEN}" "${RADON_GH_OWNER:?set RADON_GH_OWNER}"

fj() { curl -fsS -H "Authorization: token $RADON_GIT_TOKEN" "https://git.radon.win/api/v1/repos/radon/$repo/$1"; }
gh_() { curl -fsSL -H "Authorization: Bearer $RADON_GH_TOKEN" -H "Accept: application/vnd.github+json" "https://api.github.com/repos/$RADON_GH_OWNER/$repo/$1"; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
rows=()   # "source<TAB>workflow/job<TAB>status<TAB>url"

# Forgejo: the runs API has no commit filter, so scan the recent runs.
for page in 1 2 3; do
	fj "actions/runs?limit=50&page=$page" | jq -c --arg s "$sha" '.workflow_runs[] | select(.commit_sha==$s)'
done | jq -s -c 'unique_by(.id)[]' > "$tmp/fj-runs"
while read -r run; do
	id=$(jq -r .id <<<"$run")
	wf=$(jq -r '.workflow_id | sub("\\.ya?ml$";"")' <<<"$run")
	while IFS=$'\t' read -r name status url; do
		rows+=("forgejo	$wf/$name	$status	$url")
	done < <(fj "actions/runs/$id/jobs" | jq -r '.[] | [.name, .status, .html_url] | @tsv')
done < "$tmp/fj-runs"

# GitHub: runs of this commit, newest first; keep the newest per workflow.
if gh_ "actions/runs?head_sha=$sha&per_page=100" > "$tmp/gh-list"; then
	jq -c '[.workflow_runs[]] | sort_by(.run_number) | reverse | unique_by(.name)[]' "$tmp/gh-list" > "$tmp/gh-runs"
else
	rows+=("github	(mirror $RADON_GH_OWNER/$repo not reachable: token or repository missing)	missing	-")
	: > "$tmp/gh-runs"
fi
failed_jobs=()
while read -r run; do
	id=$(jq -r .id <<<"$run")
	wf=$(jq -r .name <<<"$run")
	while IFS=$'\t' read -r name status conclusion url; do
		st=$conclusion; [ "$status" = completed ] || st=$status
		rows+=("github	$wf/$name	$st	$url")
		[ "$st" = failure ] && failed_jobs+=("$id	$name")
	done < <(gh_ "actions/runs/$id/jobs?per_page=100" | jq -r '.jobs[] | [.name, .status, (.conclusion // ""), .html_url] | @tsv')
done < "$tmp/gh-runs"

printf 'CI for %s %s\n\n' "$repo" "${sha:0:12}"
if [ ${#rows[@]} -eq 0 ]; then echo "no runs found on Forgejo or GitHub (mirror not synced yet, or a docs-only change)"; exit 2; fi
printf '%s\n' "${rows[@]}" | sort | awk -F'\t' '{printf "%-8s %-34s %-11s %s\n", $1, $2, $3, $4}'

# Failed tests from each failed GitHub job's go test -json artifact.
for fjob in "${failed_jobs[@]+"${failed_jobs[@]}"}"; do
	IFS=$'\t' read -r id name <<<"$fjob"
	art=$(gh_ "actions/runs/$id/artifacts?per_page=100" | jq -r --arg n "test-$name" '.artifacts[] | select(.name==$n) | .archive_download_url' | head -n 1)
	printf '\n== %s failed tests\n' "$name"
	if [ -z "$art" ]; then echo "(no test artifact: the build or setup failed; see the job log)"; continue; fi
	curl -fsSL -H "Authorization: Bearer $RADON_GH_TOKEN" -o "$tmp/a.zip" "$art"
	unzip -o -q "$tmp/a.zip" -d "$tmp/a"
	grep '^{' "$tmp/a/test.json" | jq -r 'select(.Action=="fail") | if .Test then "  \(.Package) \(.Test)" else "  \(.Package) (package)" end' | sort -u | head -n 60
	rm -rf "$tmp/a" "$tmp/a.zip"
done

statuses=$(printf '%s\n' "${rows[@]}" | cut -f3)
if grep -qxE 'failure|cancelled|timed_out|startup_failure' <<<"$statuses"; then exit 1; fi
if grep -qvxE 'success|skipped' <<<"$statuses"; then exit 2; fi
exit 0
