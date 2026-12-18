#!/bin/sh
# usage: f7commit.sh <msgfile> ; commits all changes with trailer
cd /root/work/wt-f7 && gofmt -l $(git status --porcelain | awk '{print $2}' | grep '\.go$') ; git add -A && { sed "1G" "$1"; printf '\nCo-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>\nClaude-Session: https://claude.ai/code/session_0128EypaMEJq7zPLyW9Qz1tt\n'; } | git commit -q -F - && git log --oneline -1 && echo "$(git log --format='%s -> %h' -1)" >> /root/work/F7-fix-notes.md
