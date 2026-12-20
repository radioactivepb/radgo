# P4 LIBREST notes, worktree /root/work/p4-librest @b960936b
- LIBREST-1 ogg: Seek after reading to EOS -> EOF (rd.st entry deleted at EOS, pages dropped as stray). repro media/ogg/zz_p4_librest_test.go FAILS.
- ogg restart() loses MaxPacket (NewReader default) - low, maybe.
- intl/message fuzz 90s+60s: no crash (0/sec stall once, corpus replay all fast; likely minimization/CPU)
- DONE: outputs written, worktree removed
