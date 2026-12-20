#!/bin/sh
# usage: f8commit.sh <msgfile> ; commits all changes with trailer
cd /root/work/wt-f8 && gofmt -w $(git status --porcelain | awk "{print \$2}" | grep "\.go$") ; git add -A && { cat "$1"; printf '\nCo-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>\nClaude-Session: https://claude.ai/code/session_0128EypaMEJq7zPLyW9Qz1tt\n'; } | git commit -q -F - && git log --oneline -1 && echo "$(git log --format='%s -> %h' -1)" >> /root/work/F8-fix-notes.md
