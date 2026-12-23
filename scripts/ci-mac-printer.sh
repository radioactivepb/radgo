#!/usr/bin/env bash
# Adds a print queue named radgo_e2e to a throw-away macOS runner, for the
# widget/print tests: with no printer at all the system's print panel has
# its Print button off. The queue points at a port nobody listens on, and
# the tests send their jobs to files.
#
# Never run this on a person's Mac.
set -euo pipefail
if [ "${RUNNER_ENVIRONMENT:-}" != github-hosted ]; then
	echo "only for GitHub's own runners" >&2
	exit 1
fi
res=/System/Library/Frameworks/ApplicationServices.framework/Versions/A/Frameworks/PrintCore.framework/Versions/A/Resources
ppd=$res/Generic.ppd
[ -f "$ppd" ] || { ls "$res" >&2; exit 1; }
sudo lpadmin -p radgo_e2e -E -v ipp://127.0.0.1:9/none -P "$ppd"
sudo lpadmin -d radgo_e2e
lpstat -p -d
